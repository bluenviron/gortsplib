package gortsplib

import (
	"fmt"
	"log"
	"net"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"

	"github.com/bluenviron/gortsplib/v5/internal/srtpcontext"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
	"github.com/bluenviron/gortsplib/v5/pkg/rtcpunmarshaler"
)

type serverSessionMedia struct {
	ss               *ServerSession
	media            *description.Media
	localSSRCs       map[uint8]uint32
	srtpInCtx        *srtpcontext.Context
	srtpOutCtx       *srtpcontext.Context
	udpRTPReadPort   int
	udpRTPWriteAddr  *net.UDPAddr
	udpRTCPReadPort  int
	udpRTCPWriteAddr *net.UDPAddr
	tcpChannel       int
	onPacketRTCP     OnPacketRTCPFunc

	formats                map[uint8]*serverSessionFormat // record only
	writePacketRTCPInQueue func([]byte) error
	bytesReceived          atomic.Uint64
	bytesSent              atomic.Uint64
	rtpPacketsInError      atomic.Uint64
	rtcpPacketsReceived    atomic.Uint64
	rtcpPacketsSent        atomic.Uint64
	rtcpPacketsInError     atomic.Uint64
}

func (ssm *serverSessionMedia) initialize() {
	ssm.formats = make(map[uint8]*serverSessionFormat)

	for _, forma := range ssm.media.Formats {
		f := &serverSessionFormat{
			ssm:         ssm,
			format:      forma,
			localSSRC:   ssm.localSSRCs[forma.PayloadType()],
			onPacketRTP: func(*rtp.Packet) {},
		}
		f.initialize()
		ssm.formats[forma.PayloadType()] = f
	}

	switch ssm.ss.setuppedTransport.Protocol {
	case ProtocolUDP, ProtocolUDPMulticast:
		ssm.writePacketRTCPInQueue = ssm.writePacketRTCPInQueueUDP

	case ProtocolTCP:
		ssm.writePacketRTCPInQueue = ssm.writePacketRTCPInQueueTCP

		if ssm.ss.tcpCallbackByChannel == nil {
			ssm.ss.tcpCallbackByChannel = make(map[int]readFunc)
		}

		if ssm.ss.state == ServerSessionStateInitial || ssm.ss.state == ServerSessionStatePrePlay {
			ssm.ss.tcpCallbackByChannel[ssm.tcpChannel] = ssm.readPacketRTPTCPPlay
			ssm.ss.tcpCallbackByChannel[ssm.tcpChannel+1] = ssm.readPacketRTCPTCPPlay
		} else {
			ssm.ss.tcpCallbackByChannel[ssm.tcpChannel] = ssm.readPacketRTPTCPRecord
			ssm.ss.tcpCallbackByChannel[ssm.tcpChannel+1] = ssm.readPacketRTCPTCPRecord
		}
	}
}

func (ssm *serverSessionMedia) close() {
	ssm.stop()

	if ssm.ss.setuppedTransport.Protocol == ProtocolUDP {
		ssm.ss.s.udpRTPListener.removeClient(ssm.ss.author.ipAddr(), ssm.udpRTPReadPort)
		ssm.ss.s.udpRTCPListener.removeClient(ssm.ss.author.ipAddr(), ssm.udpRTCPReadPort)
	}

	for _, forma := range ssm.formats {
		forma.close()
	}
}

func (ssm *serverSessionMedia) start() error {
	switch ssm.ss.setuppedTransport.Protocol {
	case ProtocolUDP, ProtocolUDPMulticast:
		if ssm.ss.setuppedTransport.Protocol == ProtocolUDP {
			if ssm.ss.state == ServerSessionStatePlay {
				if ssm.media.IsBackChannel {
					ssm.ss.s.udpRTPListener.activateClient(ssm.ss.author.ipAddr(), ssm.udpRTPReadPort, ssm.readPacketRTPUDPPlay)
				}
				ssm.ss.s.udpRTCPListener.activateClient(ssm.ss.author.ipAddr(), ssm.udpRTCPReadPort, ssm.readPacketRTCPUDPPlay)
			} else {
				// open the firewall by sending empty packets to the remote part.
				buf, _ := (&rtp.Packet{Header: rtp.Header{Version: 2}}).Marshal()
				if ssm.srtpOutCtx != nil {
					encr := make([]byte, ssm.ss.s.MaxPacketSize)
					encr, err := ssm.srtpOutCtx.EncryptRTP(encr, buf, nil)
					if err != nil {
						return err
					}
					buf = encr
				}
				err := ssm.ss.s.udpRTPListener.write(buf, ssm.udpRTPWriteAddr)
				if err != nil {
					return err
				}

				buf, _ = (&rtcp.ReceiverReport{}).Marshal()
				if ssm.srtpOutCtx != nil {
					encr := make([]byte, ssm.ss.s.MaxPacketSize)
					encr, err = ssm.srtpOutCtx.EncryptRTCP(encr, buf, nil)
					if err != nil {
						return err
					}
					buf = encr
				}
				err = ssm.ss.s.udpRTCPListener.write(buf, ssm.udpRTCPWriteAddr)
				if err != nil {
					return err
				}

				ssm.ss.s.udpRTPListener.activateClient(ssm.ss.author.ipAddr(), ssm.udpRTPReadPort, ssm.readPacketRTPUDPRecord)
				ssm.ss.s.udpRTCPListener.activateClient(ssm.ss.author.ipAddr(), ssm.udpRTCPReadPort, ssm.readPacketRTCPUDPRecord)
			}
		}
	}

	return nil
}

func (ssm *serverSessionMedia) stop() {
	if ssm.ss.setuppedTransport.Protocol == ProtocolUDP {
		ssm.ss.s.udpRTPListener.deactivateClient(ssm.ss.author.ipAddr(), ssm.udpRTPReadPort)
		ssm.ss.s.udpRTCPListener.deactivateClient(ssm.ss.author.ipAddr(), ssm.udpRTCPReadPort)
	}
}

func (ssm *serverSessionMedia) stats() SessionStatsMedia { //nolint:dupl
	return SessionStatsMedia{
		InboundBytes:              ssm.bytesReceived.Load(),
		InboundRTPPacketsInError:  ssm.rtpPacketsInError.Load(),
		InboundRTCPPackets:        ssm.rtcpPacketsReceived.Load(),
		InboundRTCPPacketsInError: ssm.rtcpPacketsInError.Load(),
		OutboundBytes:             ssm.bytesSent.Load(),
		OutboundRTCPPackets:       ssm.rtcpPacketsSent.Load(),
		Formats: func() map[format.Format]SessionStatsFormat {
			ret := make(map[format.Format]SessionStatsFormat, len(ssm.formats))
			for _, ssf := range ssm.formats {
				ret[ssf.format] = ssf.stats()
			}
			return ret
		}(),
		// deprecated
		BytesReceived:       ssm.bytesReceived.Load(),
		BytesSent:           ssm.bytesSent.Load(),
		RTPPacketsInError:   ssm.rtpPacketsInError.Load(),
		RTCPPacketsReceived: ssm.rtcpPacketsReceived.Load(),
		RTCPPacketsSent:     ssm.rtcpPacketsSent.Load(),
		RTCPPacketsInError:  ssm.rtcpPacketsInError.Load(),
	}
}

func (ssm *serverSessionMedia) findFormatByRemoteSSRC(ssrc uint32) *serverSessionFormat {
	for _, sf := range ssm.formats {
		if v, ok := sf.remoteSSRC(); ok && v == ssrc {
			return sf
		}
	}
	return nil
}

func (ssm *serverSessionMedia) findFormatByLocalSSRC(ssrc uint32) *serverSessionFormat {
	for _, sf := range ssm.formats {
		if sf.localSSRC == ssrc {
			return sf
		}
	}
	return nil
}

func (ssm *serverSessionMedia) decodeRTP(payload []byte, header *rtp.Header, headerSize int) (*rtp.Packet, error) {
	if ssm.srtpInCtx != nil {
		var err error
		payload, err = ssm.srtpInCtx.DecryptRTP(payload, payload, header)
		if err != nil {
			return nil, err
		}
	}

	return fastRTPUnmarshal(payload, header, headerSize)
}

func (ssm *serverSessionMedia) decodeRTCP(payload []byte) ([]rtcp.Packet, error) {
	if ssm.srtpInCtx != nil {
		var err error
		payload, err = ssm.srtpInCtx.DecryptRTCP(payload, payload, nil)
		if err != nil {
			return nil, err
		}
	}

	pkts, err := rtcpunmarshaler.Unmarshal(payload)
	if err != nil {
		return nil, err
	}

	return pkts, nil
}

func (ssm *serverSessionMedia) readPacketRTP(payload []byte, now time.Time) bool {
	var header rtp.Header
	headerSize, err := header.Unmarshal(payload)
	if err != nil {
		ssm.onPacketRTPDecodeError(err)
		return false
	}

	forma, ok := ssm.formats[header.PayloadType]
	if !ok {
		ssm.onPacketRTPDecodeError(liberrors.ErrServerRTPPacketUnknownPayloadType{PayloadType: header.PayloadType})
		return false
	}

	return forma.readPacketRTP(payload, &header, headerSize, now)
}

func (ssm *serverSessionMedia) readPacketRTCPPlay(payload []byte) bool {
	packets, err := ssm.decodeRTCP(payload)
	if err != nil {
		ssm.onPacketRTCPDecodeError(err)
		return false
	}

	ssm.rtcpPacketsReceived.Add(uint64(len(packets)))

	for _, pkt := range packets {
		if rr, ok := pkt.(*rtcp.ReceiverReport); ok {
			for _, report := range rr.Reports {
				format := ssm.findFormatByLocalSSRC(report.SSRC)
				if format != nil {
					format.rtpSender.ProcessReceptionReport(&report)
				}
			}
		}

		ssm.onPacketRTCP(pkt)
	}

	return true
}

func (ssm *serverSessionMedia) readPacketRTCPRecord(payload []byte) bool {
	packets, err := ssm.decodeRTCP(payload)
	if err != nil {
		ssm.onPacketRTCPDecodeError(err)
		return false
	}

	now := ssm.ss.s.TimeNow()

	ssm.rtcpPacketsReceived.Add(uint64(len(packets)))

	for _, pkt := range packets {
		if sr, ok := pkt.(*rtcp.SenderReport); ok {
			format := ssm.findFormatByRemoteSSRC(sr.SSRC)
			if format != nil {
				format.rtpReceiver.ProcessSenderReport(sr, now)
			}
		}

		ssm.onPacketRTCP(pkt)
	}

	return true
}

func (ssm *serverSessionMedia) readPacketRTPUDPPlay(payload []byte) bool {
	ssm.bytesReceived.Add(uint64(len(payload)))

	now := ssm.ss.s.TimeNow()
	ssm.ss.udpLastPacketTime.Store(now.Unix())

	if len(payload) == (udpMaxPayloadSize + 1) {
		ssm.onPacketRTPDecodeError(liberrors.ErrServerRTPPacketTooBigUDP{})
		return false
	}

	return ssm.readPacketRTP(payload, ssm.ss.s.TimeNow())
}

func (ssm *serverSessionMedia) readPacketRTCPUDPPlay(payload []byte) bool {
	ssm.bytesReceived.Add(uint64(len(payload)))

	now := ssm.ss.s.TimeNow()
	ssm.ss.udpLastPacketTime.Store(now.Unix())

	if len(payload) == (udpMaxPayloadSize + 1) {
		ssm.onPacketRTCPDecodeError(liberrors.ErrServerRTCPPacketTooBigUDP{})
		return false
	}

	return ssm.readPacketRTCPPlay(payload)
}

func (ssm *serverSessionMedia) readPacketRTPUDPRecord(payload []byte) bool {
	ssm.bytesReceived.Add(uint64(len(payload)))

	now := ssm.ss.s.TimeNow()
	ssm.ss.udpLastPacketTime.Store(now.Unix())

	if len(payload) == (udpMaxPayloadSize + 1) {
		ssm.onPacketRTPDecodeError(liberrors.ErrServerRTPPacketTooBigUDP{})
		return false
	}

	return ssm.readPacketRTP(payload, ssm.ss.s.TimeNow())
}

func (ssm *serverSessionMedia) readPacketRTCPUDPRecord(payload []byte) bool {
	ssm.bytesReceived.Add(uint64(len(payload)))

	now := ssm.ss.s.TimeNow()
	ssm.ss.udpLastPacketTime.Store(now.Unix())

	if len(payload) == (udpMaxPayloadSize + 1) {
		ssm.onPacketRTCPDecodeError(liberrors.ErrServerRTCPPacketTooBigUDP{})
		return false
	}

	return ssm.readPacketRTCPRecord(payload)
}

func (ssm *serverSessionMedia) readPacketRTPTCPPlay(payload []byte) bool {
	if !ssm.media.IsBackChannel {
		return false
	}

	ssm.bytesReceived.Add(uint64(len(payload)))

	return ssm.readPacketRTP(payload, ssm.ss.s.TimeNow())
}

func (ssm *serverSessionMedia) readPacketRTCPTCPPlay(payload []byte) bool {
	ssm.bytesReceived.Add(uint64(len(payload)))

	if len(payload) > udpMaxPayloadSize {
		ssm.onPacketRTCPDecodeError(liberrors.ErrServerRTCPPacketTooBig{L: len(payload), Max: udpMaxPayloadSize})
		return false
	}

	return ssm.readPacketRTCPPlay(payload)
}

func (ssm *serverSessionMedia) readPacketRTPTCPRecord(payload []byte) bool {
	ssm.bytesReceived.Add(uint64(len(payload)))

	return ssm.readPacketRTP(payload, ssm.ss.s.TimeNow())
}

func (ssm *serverSessionMedia) readPacketRTCPTCPRecord(payload []byte) bool {
	ssm.bytesReceived.Add(uint64(len(payload)))

	if len(payload) > udpMaxPayloadSize {
		ssm.onPacketRTCPDecodeError(liberrors.ErrServerRTCPPacketTooBig{L: len(payload), Max: udpMaxPayloadSize})
		return false
	}

	return ssm.readPacketRTCPRecord(payload)
}

func (ssm *serverSessionMedia) onPacketRTPDecodeError(err error) {
	ssm.rtpPacketsInError.Add(1)

	if h, ok := ssm.ss.s.Handler.(ServerHandlerOnDecodeError); ok {
		h.OnDecodeError(&ServerHandlerOnDecodeErrorCtx{
			Session: ssm.ss,
			Error:   err,
		})
	} else {
		log.Println(err.Error())
	}
}

func (ssm *serverSessionMedia) onPacketRTCPDecodeError(err error) {
	ssm.rtcpPacketsInError.Add(1)

	if h, ok := ssm.ss.s.Handler.(ServerHandlerOnDecodeError); ok {
		h.OnDecodeError(&ServerHandlerOnDecodeErrorCtx{
			Session: ssm.ss,
			Error:   err,
		})
	} else {
		log.Println(err.Error())
	}
}

func (ssm *serverSessionMedia) writePacketRTCP(pkt rtcp.Packet) error {
	plain, err := pkt.Marshal()
	if err != nil {
		return err
	}

	maxPlainPacketSize := ssm.ss.s.MaxPacketSize
	if ssm.srtpOutCtx != nil {
		maxPlainPacketSize -= srtcpOverhead
	}

	if len(plain) > maxPlainPacketSize {
		return fmt.Errorf("packet is too big")
	}

	var encr []byte
	if ssm.srtpOutCtx != nil {
		encr = make([]byte, ssm.ss.s.MaxPacketSize)
		encr, err = ssm.srtpOutCtx.EncryptRTCP(encr, plain, nil)
		if err != nil {
			return err
		}
	}

	if ssm.srtpOutCtx != nil {
		return ssm.writePacketRTCPEncoded(encr)
	}
	return ssm.writePacketRTCPEncoded(plain)
}

func (ssm *serverSessionMedia) writePacketRTCPEncoded(payload []byte) error {
	ssm.ss.writerMutex.RLock()
	defer ssm.ss.writerMutex.RUnlock()

	if ssm.ss.writer == nil {
		return nil
	}

	ok := ssm.ss.writer.Push(func() error {
		return ssm.writePacketRTCPInQueue(payload)
	})
	if !ok {
		return liberrors.ErrServerWriteQueueFull{}
	}

	return nil
}

func (ssm *serverSessionMedia) writePacketRTCPInQueueUDP(payload []byte) error {
	err := ssm.ss.s.udpRTCPListener.write(payload, ssm.udpRTCPWriteAddr)
	if err != nil {
		return err
	}

	ssm.bytesSent.Add(uint64(len(payload)))
	ssm.rtcpPacketsSent.Add(1)
	return nil
}

func (ssm *serverSessionMedia) writePacketRTCPInQueueTCP(payload []byte) error {
	ssm.ss.tcpFrame.Channel = ssm.tcpChannel + 1
	ssm.ss.tcpFrame.Payload = payload
	ssm.ss.tcpConn.nconn.SetWriteDeadline(time.Now().Add(ssm.ss.s.WriteTimeout))
	err := ssm.ss.tcpConn.conn.WriteInterleavedFrame(ssm.ss.tcpFrame, ssm.ss.tcpBuffer)
	if err != nil {
		return err
	}

	ssm.bytesSent.Add(uint64(len(payload)))
	ssm.rtcpPacketsSent.Add(1)
	return nil
}
