package gortsplib

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"

	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/headers"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
	"github.com/bluenviron/gortsplib/v5/pkg/mikey"
)

func serverStreamExtractExistingSSRCs(medias map[*description.Media]*serverStreamMedia) []uint32 {
	n := 0
	for _, media := range medias {
		for range media.formats {
			n++
		}
	}

	if n == 0 {
		return nil
	}

	ret := make([]uint32, n)
	n = 0

	for _, media := range medias {
		for _, forma := range media.formats {
			ret[n] = forma.localSSRC
			n++
		}
	}

	return ret
}

// StreamMediaMulticastParams specifies the multicast configuration for a media.
type StreamMediaMulticastParams struct {
	IP       net.IP
	RTPPort  int
	RTCPPort int
}

// ServerStream represents a media stream.
// This is in charge of
// - storing stream description and statistics
// - distributing the stream to each reader
// - allocating multicast listeners
type ServerStream struct {
	// Parent server.
	Server *Server

	// Stream description.
	Desc *description.Session

	// (optional) Stream-specific multicast settings.
	MulticastParams map[*description.Media]StreamMediaMulticastParams

	descMutex            sync.RWMutex
	mutex                sync.RWMutex
	readers              map[*ServerSession]struct{}
	multicastReaderCount int
	activeUnicastReaders map[*ServerSession]struct{}
	medias               map[*description.Media]*serverStreamMedia
	closed               bool
}

// Initialize initializes a ServerStream.
func (st *ServerStream) Initialize() error {
	if st.Server == nil || st.Server.sessions == nil {
		return fmt.Errorf("server not present or not initialized")
	}

	st.readers = make(map[*ServerSession]struct{})
	st.activeUnicastReaders = make(map[*ServerSession]struct{})

	st.medias = make(map[*description.Media]*serverStreamMedia, len(st.Desc.Medias))

	for i, medi := range st.Desc.Medias {
		if params, ok := st.MulticastParams[medi]; ok {
			if params.IP == nil || params.RTPPort == 0 || params.RTCPPort == 0 {
				return fmt.Errorf("multicast parameters require an IP and non-zero RTP and RTCP ports")
			}

			err := validateMulticastPorts(params.RTPPort, params.RTCPPort)
			if err != nil {
				return err
			}

			ip, _ := netip.AddrFromSlice(params.IP)
			ip = ip.Unmap()

			if !ip.IsMulticast() {
				return fmt.Errorf("invalid multicast IP: %v", params.IP)
			}

			if ip.Is6() && !ipv6MulticastRange.Contains(ip) {
				return fmt.Errorf("IPv6 multicast IP must be within %s: %v", ipv6MulticastRange, ip)
			}
		}

		localSSRCs, err := generateLocalSSRCs(
			serverStreamExtractExistingSSRCs(st.medias),
			medi.Formats,
		)
		if err != nil {
			return err
		}

		sm := &serverStreamMedia{
			st:         st,
			media:      medi,
			trackID:    i,
			localSSRCs: localSSRCs,
			tlsConfig:  st.Server.TLSConfig,
		}
		err = sm.initialize()
		if err != nil {
			return err
		}

		st.medias[medi] = sm
	}

	return nil
}

// Close closes a ServerStream.
func (st *ServerStream) Close() {
	st.mutex.Lock()

	st.closed = true

	for ss := range st.readers {
		st.readerSetInactiveUnsafe(ss)
		st.readerRemoveUnsafe(ss)
		ss.Close()
	}

	st.mutex.Unlock()
}

// WritePacketRTP writes a RTP packet to all the readers of the stream.
func (st *ServerStream) WritePacketRTP(medi *description.Media, pkt *rtp.Packet) error {
	return st.WritePacketRTPWithNTP(medi, pkt, st.Server.TimeNow())
}

// WritePacketRTPWithNTP writes a RTP packet to all the readers of the stream.
// ntp is the absolute timestamp of the packet, and is sent with periodic RTCP sender reports.
func (st *ServerStream) WritePacketRTPWithNTP(medi *description.Media, pkt *rtp.Packet, ntp time.Time) error {
	st.mutex.RLock()
	defer st.mutex.RUnlock()

	if st.closed {
		return liberrors.ErrServerStreamClosed{}
	}

	sm := st.medias[medi]
	sf := sm.formats[pkt.PayloadType]
	return sf.writePacketRTP(pkt, ntp)
}

// WritePacketRTCP writes a RTCP packet to all the readers of the stream.
func (st *ServerStream) WritePacketRTCP(medi *description.Media, pkt rtcp.Packet) error {
	st.mutex.RLock()
	defer st.mutex.RUnlock()

	if st.closed {
		return liberrors.ErrServerStreamClosed{}
	}

	sm := st.medias[medi]
	return sm.writePacketRTCP(pkt)
}

// ReloadDesc reloads the stream description.
// The updated description is sent to clients in DESCRIBE responses.
// Currently, only the following parameters can be safely changed and reloaded:
// - SPS and PPS of H264 formats
// - VPS, SPS and PPS of H265 formats
// - Config of MPEG4Video formats
func (st *ServerStream) ReloadDesc() {
	st.descMutex.Lock()
	defer st.descMutex.Unlock()

	for _, sm := range st.medias {
		for _, sf := range sm.formats {
			sf.formatForDesc = cloneFormatShallow(sf.format)
		}
	}
}

// Stats returns stream statistics.
func (st *ServerStream) Stats() *ServerStreamStats {
	mediaStats := func() map[*description.Media]ServerStreamStatsMedia {
		ret := make(map[*description.Media]ServerStreamStatsMedia, len(st.medias))
		for med, sm := range st.medias {
			ret[med] = sm.stats()
		}
		return ret
	}()

	return &ServerStreamStats{
		OutboundBytes: func() uint64 {
			v := uint64(0)
			for _, ms := range mediaStats {
				v += ms.OutboundBytes
			}
			return v
		}(),
		OutboundRTPPackets: func() uint64 {
			v := uint64(0)
			for _, ms := range mediaStats {
				for _, f := range ms.Formats {
					v += f.OutboundRTPPackets
				}
			}
			return v
		}(),
		OutboundRTCPPackets: func() uint64 {
			v := uint64(0)
			for _, ms := range mediaStats {
				v += ms.OutboundRTCPPackets
			}
			return v
		}(),
		Medias: mediaStats,
		// deprecated
		BytesSent: func() uint64 {
			v := uint64(0)
			for _, ms := range mediaStats {
				v += ms.OutboundBytes
			}
			return v
		}(),
		RTPPacketsSent: func() uint64 {
			v := uint64(0)
			for _, ms := range mediaStats {
				for _, f := range ms.Formats {
					v += f.OutboundRTPPackets
				}
			}
			return v
		}(),
		RTCPPacketsSent: func() uint64 {
			v := uint64(0)
			for _, ms := range mediaStats {
				v += ms.OutboundRTCPPackets
			}
			return v
		}(),
	}
}

func (st *ServerStream) readerAdd(ss *ServerSession) error {
	st.mutex.Lock()
	defer st.mutex.Unlock()

	if st.closed {
		return liberrors.ErrServerStreamClosed{}
	}

	// allocate multicast writers of every track during the first SETUP.
	if ss.setuppedTransport.Protocol == ProtocolUDPMulticast {
		if st.multicastReaderCount == 0 {
			for i, medi := range st.Desc.Medias {
				ssm := st.medias[medi]

				params, hasMulticastParams := st.MulticastParams[ssm.media]
				if !hasMulticastParams {
					params.RTPPort = st.Server.MulticastRTPPort
					params.RTCPPort = st.Server.MulticastRTCPPort
				}

				ip, err := st.Server.acquireMulticastIP(params.IP, params.RTPPort)
				if err != nil {
					for _, prev := range st.Desc.Medias[:i] {
						st.closeMulticastWriter(st.medias[prev])
					}
					return err
				}

				smm := &serverMulticastWriterMedia{
					media:              ssm.media,
					maxPacketSize:      st.Server.MaxPacketSize,
					udpReadBufferSize:  st.Server.UDPReadBufferSize,
					udpWriteBufferSize: st.Server.UDPWriteBufferSize,
					listenPacket:       st.Server.ListenPacket,
					writeQueueSize:     st.Server.WriteQueueSize,
					writeTimeout:       st.Server.WriteTimeout,
					ip:                 ip,
					rtpPort:            params.RTPPort,
					rtcpPort:           params.RTCPPort,
					srtpOutCtx:         ssm.srtpOutCtx,
					onListenError:      st.Server.listenError,
				}
				err = smm.initialize()
				if err != nil {
					st.Server.releaseMulticastIP(ip, params.RTPPort)

					for _, prev := range st.Desc.Medias[:i] {
						st.closeMulticastWriter(st.medias[prev])
					}
					return err
				}

				ssm.multicastWriter = smm

				for _, ssf := range ssm.formats {
					smf := &serverMulticastWriterFormat{
						senderReportPeriod:       st.Server.SenderReportPeriod,
						timeNow:                  st.Server.TimeNow,
						disableRTCPSenderReports: st.Server.DisableRTCPSenderReports,
						smm:                      smm,
						format:                   ssf.format,
					}
					smf.initialize()
					smm.formats[ssf.format.PayloadType()] = smf
					ssf.multicastWriter = smf
				}
			}
		}
		st.multicastReaderCount++
	}

	st.readers[ss] = struct{}{}

	return nil
}

func (st *ServerStream) closeMulticastWriter(media *serverStreamMedia) {
	media.multicastWriter.close()
	st.Server.releaseMulticastIP(media.multicastWriter.ip, media.multicastWriter.rtpPort)
	media.multicastWriter = nil
}

func (st *ServerStream) readerRemove(ss *ServerSession) {
	st.mutex.Lock()
	defer st.mutex.Unlock()

	if st.closed {
		return
	}

	st.readerRemoveUnsafe(ss)
}

func (st *ServerStream) readerRemoveUnsafe(ss *ServerSession) {
	delete(st.readers, ss)

	if ss.setuppedTransport.Protocol == ProtocolUDPMulticast {
		st.multicastReaderCount--
		if st.multicastReaderCount == 0 {
			for _, media := range st.medias {
				st.closeMulticastWriter(media)
			}
		}
	}
}

func (st *ServerStream) readerSetActive(ss *ServerSession) {
	st.mutex.Lock()
	defer st.mutex.Unlock()

	if st.closed {
		return
	}

	if ss.setuppedTransport.Protocol == ProtocolUDPMulticast {
		for medi, sm := range ss.setuppedMedias {
			rtcpListener := st.medias[medi].multicastWriter.rtcpl
			rtcpListener.activateSharedClient(ss.author.ipAddr(), ss, sm.readPacketRTCPUDPPlay)
		}
	} else {
		st.activeUnicastReaders[ss] = struct{}{}
	}
}

func (st *ServerStream) readerSetInactive(ss *ServerSession) {
	st.mutex.Lock()
	defer st.mutex.Unlock()

	if st.closed {
		return
	}

	st.readerSetInactiveUnsafe(ss)
}

func (st *ServerStream) readerSetInactiveUnsafe(ss *ServerSession) {
	if ss.setuppedTransport.Protocol == ProtocolUDPMulticast {
		for medi := range ss.setuppedMedias {
			st.medias[medi].multicastWriter.rtcpl.removeSharedClient(ss.author.ipAddr(), ss)
		}
	} else {
		delete(st.activeUnicastReaders, ss)
	}
}

func (st *ServerStream) descForDescribe(
	multicastIP netip.Addr,
	backChannels bool,
) (*description.Session, error) {
	out := &description.Session{
		Title:       st.Desc.Title,
		MulticastIP: multicastIP,
		FECGroups:   st.Desc.FECGroups,
	}

	st.descMutex.RLock()
	defer st.descMutex.RUnlock()

	for i, medi := range st.Desc.Medias {
		if !medi.IsBackChannel || backChannels {
			sm := st.medias[medi]

			var keyMgmtMikey *mikey.Message
			if st.Server.TLSConfig != nil {
				var err error
				keyMgmtMikey, err = sm.srtpOutCtx.ToMIKEY()
				if err != nil {
					return nil, err
				}
			}

			var profile headers.TransportProfile
			if st.Server.TLSConfig != nil {
				profile = headers.TransportProfileSAVP
			} else {
				profile = headers.TransportProfileAVP
			}

			formatsForDesc := make([]format.Format, len(medi.Formats))

			for i, forma := range medi.Formats {
				formatsForDesc[i] = cloneFormatShallow(sm.formats[forma.PayloadType()].formatForDesc)
			}

			out.Medias = append(out.Medias, &description.Media{
				Type:          medi.Type,
				ID:            medi.ID,
				Language:      medi.Language,
				IsBackChannel: medi.IsBackChannel,
				// we have to use trackID=number in order to support clients
				// like the Grandstream GXV3500.
				Control:          "trackID=" + strconv.FormatInt(int64(i), 10),
				Profile:          profile,
				KeyMgmtMikey:     keyMgmtMikey,
				HeaderExtensions: medi.HeaderExtensions,
				Formats:          formatsForDesc,
			})
		}
	}

	return out, nil
}
