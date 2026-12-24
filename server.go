package gortsplib

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/auth"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
)

const (
	serverHeader    = "gortsplib"
	serverAuthRealm = "ipcam"
)

var errHTTPUpgraded = errors.New("upgraded to HTTP conn")

func extractPort(address string) (int, error) {
	_, tmp, err := net.SplitHostPort(address)
	if err != nil {
		return 0, err
	}

	tmp2, err := strconv.ParseUint(tmp, 10, 16)
	if err != nil {
		return 0, err
	}

	return int(tmp2), nil
}

func validateMulticastPorts(rtpPort int, rtcpPort int) error {
	if (rtpPort % 2) != 0 {
		return fmt.Errorf("RTP port (%d) must be even", rtpPort)
	}

	if rtcpPort != (rtpPort + 1) {
		return fmt.Errorf("multicast RTP (%d) and RTCP (%d) ports must be consecutive", rtpPort, rtcpPort)
	}

	return nil
}

type serverFindOrCreateSessionRes struct {
	ss  *ServerSession
	err error
}

type serverFindOrCreateSessionReq struct {
	sc     *ServerConn
	id     string
	create bool
	res    chan serverFindOrCreateSessionRes
}

type serverAcquireMulticastIPRes struct {
	ip  net.IP
	err error
}

type serverAcquireMulticastIPReq struct {
	pair *ipPortPair
	res  chan serverAcquireMulticastIPRes
}

type ipPortPair struct {
	ip      netip.Addr
	rtpPort int
}

// Server is a RTSP server.
type Server struct {
	//
	// RTSP parameters (all optional except RTSPAddress)
	//
	// the RTSP address of the server, to accept connections and send and receive
	// packets with the TCP transport.
	RTSPAddress string
	// a port to send and receive RTP packets with the UDP transport.
	// If UDPRTPAddress and UDPRTCPAddress are filled, the server can support the UDP transport.
	UDPRTPAddress string
	// a port to send and receive RTCP packets with the UDP transport.
	// If UDPRTPAddress and UDPRTCPAddress are filled, the server can support the UDP transport.
	UDPRTCPAddress string
	// a range of multicast IPs to use with the UDP-multicast transport.
	// If MulticastIPRange, MulticastRTPPort, MulticastRTCPPort are filled, the server
	// can support the UDP-multicast transport.
	MulticastIPRange string
	// a port to send RTP packets with the UDP-multicast transport.
	// If MulticastIPRange, MulticastRTPPort, MulticastRTCPPort are filled, the server
	// can support the UDP-multicast transport.
	MulticastRTPPort int
	// a port to send RTCP packets with the UDP-multicast transport.
	// If MulticastIPRange, MulticastRTPPort, MulticastRTCPPort are filled, the server
	// can support the UDP-multicast transport.
	MulticastRTCPPort int
	// timeout of read operations.
	// It defaults to 10 seconds.
	ReadTimeout time.Duration
	// timeout of write operations.
	// It defaults to 10 seconds.
	WriteTimeout time.Duration
	// read timeout of idle connections and sessions.
	// It defaults to 60 seconds.
	IdleTimeout time.Duration
	// a TLS configuration to accept TLS (RTSPS) connections.
	TLSConfig *tls.Config
	// Size of the UDP read buffer.
	// This can be increased to reduce packet losses.
	// It defaults to the operating system default value.
	UDPReadBufferSize int
	// Size of the UDP write buffer.
	// This can be increased to reduce packet losses.
	// It defaults to the operating system default value.
	UDPWriteBufferSize int
	// Size of the queue of outbound packets.
	// It defaults to 256.
	WriteQueueSize int
	// maximum size of outbound RTP / RTCP packets.
	// This must be less than the IPv4/UDP MTU (1472 bytes).
	// It defaults to 1472.
	MaxPacketSize int
	// disable automatic RTCP sender reports.
	DisableRTCPSenderReports bool
	// authentication methods.
	// It defaults to plain and digest+MD5.
	AuthMethods []auth.Method
	// period of RTCP sender reports.
	// It defaults to 10 seconds.
	SenderReportPeriod time.Duration
	// period of RTCP receiver reports.
	// It defaults to 10 seconds.
	ReceiverReportPeriod time.Duration

	//
	// Handler (optional)
	//
	// an handler to handle server events.
	// It may implement one or more of the ServerHandler* interfaces.
	Handler ServerHandler

	//
	// System functions (all optional)
	//
	// function used to initialize the TCP listener.
	// It defaults to net.Listen.
	Listen func(network string, address string) (net.Listener, error)
	// function used to initialize UDP listeners.
	// It defaults to net.ListenPacket.
	ListenPacket func(network, address string) (net.PacketConn, error)
	// function used to initialize a TLS listener.
	// When nil, Listen and tls.NewListener are used in its place.
	// It defaults to nil.
	TLSListen func(network string, laddr string, config *tls.Config) (net.Listener, error)
	// function used to get the current time.
	// It defaults to time.Now.
	TimeNow func() time.Time

	//
	// private
	//

	checkStreamPeriod time.Duration

	ctx             context.Context
	ctxCancel       func()
	wg              sync.WaitGroup
	multicastNet    *net.IPNet
	multicastNextIP net.IP
	multicastInUse  map[ipPortPair]struct{}
	tcpListener     *serverTCPListener
	udpRTPListener  *serverUDPListener
	udpRTCPListener *serverUDPListener
	conns           map[*ServerConn]struct{}
	httpChannels    map[*ServerConn]struct{}
	sessions        map[string]*ServerSession
	closeError      error

	// in
	chNewConn             chan net.Conn
	chListenError         chan error
	chCloseConn           chan *ServerConn
	chHandleHTTPChannel   chan *ServerConn
	chFindOrCreateSession chan serverFindOrCreateSessionReq
	chCloseSession        chan *ServerSession
	chAcquireMulticastIP  chan serverAcquireMulticastIPReq
	chReleaseMulticastIP  chan ipPortPair
}

// Start starts the server.
func (s *Server) Start() error {
	// RTSP parameters
	if s.ReadTimeout == 0 {
		s.ReadTimeout = 10 * time.Second
	}
	if s.WriteTimeout == 0 {
		s.WriteTimeout = 10 * time.Second
	}
	if s.IdleTimeout == 0 {
		s.IdleTimeout = 60 * time.Second
	}
	if s.WriteQueueSize == 0 {
		s.WriteQueueSize = 256
	} else if (s.WriteQueueSize & (s.WriteQueueSize - 1)) != 0 {
		return fmt.Errorf("WriteQueueSize (%d) must be a power of two", s.WriteQueueSize)
	}
	if s.MaxPacketSize == 0 {
		s.MaxPacketSize = udpMaxPayloadSize
	} else if s.MaxPacketSize > udpMaxPayloadSize {
		return fmt.Errorf("MaxPacketSize (%d) must be less than %d", s.MaxPacketSize, udpMaxPayloadSize)
	}
	if len(s.AuthMethods) == 0 {
		// disable MethodDigestSHA256 unless explicitly set
		// since it prevents FFmpeg from authenticating
		s.AuthMethods = []auth.Method{auth.MethodBasic, auth.MethodDigestMD5}
	}
	if s.SenderReportPeriod == 0 {
		s.SenderReportPeriod = 10 * time.Second
	}
	if s.ReceiverReportPeriod == 0 {
		s.ReceiverReportPeriod = 10 * time.Second
	}

	// system functions
	if s.Listen == nil {
		s.Listen = net.Listen
	}
	if s.ListenPacket == nil {
		s.ListenPacket = net.ListenPacket
	}
	if s.TimeNow == nil {
		s.TimeNow = time.Now
	}

	// private
	if s.checkStreamPeriod == 0 {
		s.checkStreamPeriod = 1 * time.Second
	}

	if s.RTSPAddress == "" {
		return fmt.Errorf("RTSPAddress not provided")
	}

	if (s.UDPRTPAddress != "" && s.UDPRTCPAddress == "") ||
		(s.UDPRTPAddress == "" && s.UDPRTCPAddress != "") {
		return fmt.Errorf("UDPRTPAddress and UDPRTCPAddress must be used together")
	}

	s.ctx, s.ctxCancel = context.WithCancel(context.Background())
	s.chListenError = make(chan error)

	if s.UDPRTPAddress != "" {
		rtpPort, err := extractPort(s.UDPRTPAddress)
		if err != nil {
			s.ctxCancel()
			return err
		}

		var rtcpPort int
		rtcpPort, err = extractPort(s.UDPRTCPAddress)
		if err != nil {
			s.ctxCancel()
			return err
		}

		if (rtpPort % 2) != 0 {
			s.ctxCancel()
			return fmt.Errorf("RTP port (%d) must be even", rtpPort)
		}

		if rtcpPort != (rtpPort + 1) {
			s.ctxCancel()
			return fmt.Errorf("RTP (%d) and RTCP (%d) ports must be consecutive", rtpPort, rtcpPort)
		}

		s.udpRTPListener = &serverUDPListener{
			readBufferSize:  s.UDPReadBufferSize,
			writeBufferSize: s.UDPWriteBufferSize,
			listenPacket:    s.ListenPacket,
			writeTimeout:    s.WriteTimeout,
			multicastEnable: false,
			address:         s.UDPRTPAddress,
			onListenError:   s.listenError,
		}
		err = s.udpRTPListener.initialize()
		if err != nil {
			s.ctxCancel()
			return err
		}

		s.udpRTCPListener = &serverUDPListener{
			readBufferSize:  s.UDPReadBufferSize,
			writeBufferSize: s.UDPWriteBufferSize,
			listenPacket:    s.ListenPacket,
			writeTimeout:    s.WriteTimeout,
			multicastEnable: false,
			address:         s.UDPRTCPAddress,
			onListenError:   s.listenError,
		}
		err = s.udpRTCPListener.initialize()
		if err != nil {
			s.ctxCancel()
			s.udpRTPListener.close()
			return err
		}
	}

	if s.MulticastIPRange != "" && (s.MulticastRTPPort == 0 || s.MulticastRTCPPort == 0) ||
		(s.MulticastRTPPort != 0 && (s.MulticastRTCPPort == 0 || s.MulticastIPRange == "")) ||
		s.MulticastRTCPPort != 0 && (s.MulticastRTPPort == 0 || s.MulticastIPRange == "") {
		s.ctxCancel()
		if s.udpRTPListener != nil {
			s.udpRTPListener.close()
		}
		if s.udpRTCPListener != nil {
			s.udpRTCPListener.close()
		}
		return fmt.Errorf("MulticastIPRange, MulticastRTPPort and MulticastRTCPPort must be used together")
	}

	if s.MulticastIPRange != "" {
		err := validateMulticastPorts(s.MulticastRTPPort, s.MulticastRTCPPort)
		if err != nil {
			s.ctxCancel()
			if s.udpRTPListener != nil {
				s.udpRTPListener.close()
			}
			if s.udpRTCPListener != nil {
				s.udpRTCPListener.close()
			}
			return err
		}

		_, s.multicastNet, err = net.ParseCIDR(s.MulticastIPRange)
		if err != nil {
			s.ctxCancel()
			if s.udpRTPListener != nil {
				s.udpRTPListener.close()
			}
			if s.udpRTCPListener != nil {
				s.udpRTCPListener.close()
			}
			return err
		}

		s.multicastNextIP = s.multicastNet.IP
		s.multicastInUse = make(map[ipPortPair]struct{})
	}

	s.conns = make(map[*ServerConn]struct{})
	s.httpChannels = make(map[*ServerConn]struct{})
	s.sessions = make(map[string]*ServerSession)
	s.chNewConn = make(chan net.Conn)
	s.chCloseConn = make(chan *ServerConn)
	s.chHandleHTTPChannel = make(chan *ServerConn)
	s.chFindOrCreateSession = make(chan serverFindOrCreateSessionReq)
	s.chCloseSession = make(chan *ServerSession)
	s.chAcquireMulticastIP = make(chan serverAcquireMulticastIPReq)
	s.chReleaseMulticastIP = make(chan ipPortPair)

	s.tcpListener = &serverTCPListener{s: s}
	err := s.tcpListener.initialize()
	if err != nil {
		s.ctxCancel()
		if s.udpRTPListener != nil {
			s.udpRTPListener.close()
		}
		if s.udpRTCPListener != nil {
			s.udpRTCPListener.close()
		}
		return err
	}

	s.wg.Add(1)
	go s.run()

	return nil
}

// Close closes all the server resources and waits for them to exit.
func (s *Server) Close() {
	s.ctxCancel()
	s.wg.Wait()
}

// Wait waits until all server resources are closed.
// This can happen when a fatal error occurs or when Close() is called.
func (s *Server) Wait() error {
	s.wg.Wait()
	return s.closeError
}

// NetListener returns the underlying net.Listener
func (s *Server) NetListener() net.Listener {
	return s.tcpListener.ln
}

func (s *Server) run() {
	defer s.wg.Done()

	s.closeError = s.runInner()

	s.ctxCancel()

	s.tcpListener.close()

	if s.udpRTCPListener != nil {
		s.udpRTCPListener.close()
	}

	if s.udpRTPListener != nil {
		s.udpRTPListener.close()
	}
}

func (s *Server) runInner() error {
	for {
		select {
		case err := <-s.chListenError:
			return err

		case nconn := <-s.chNewConn:
			sc := &ServerConn{
				s:     s,
				nconn: nconn,
			}
			sc.initialize()
			s.conns[sc] = struct{}{}

		case sc := <-s.chCloseConn:
			if _, ok := s.conns[sc]; !ok {
				continue
			}
			delete(s.conns, sc)
			delete(s.httpChannels, sc)
			sc.Close()

		case httpSC := <-s.chHandleHTTPChannel:
			if _, ok := s.conns[httpSC]; !ok {
				continue
			}

			s.httpChannels[httpSC] = struct{}{}

			otherChannel := s.findOtherHTTPChannel(httpSC)

			if otherChannel != nil {
				delete(s.httpChannels, otherChannel)
				delete(s.httpChannels, httpSC)

				var postConn net.Conn
				var postConnBuf *bufio.Reader
				var getConn net.Conn

				if httpSC.httpIsPOST {
					postConn = httpSC.nconn
					postConnBuf = httpSC.httpBuf
					getConn = otherChannel.nconn
				} else {
					postConn = otherChannel.nconn
					postConnBuf = otherChannel.httpBuf
					getConn = httpSC.nconn
				}

				nconn := newServerHTTPTunnel(postConn, postConnBuf, getConn)
				sc := &ServerConn{
					s:      s,
					nconn:  nconn,
					tunnel: TunnelHTTP,
				}
				sc.initialize()
				s.conns[sc] = struct{}{}

				close(otherChannel.chHTTPOK)
				close(httpSC.chHTTPOK)
			}

		case req := <-s.chFindOrCreateSession:
			ss, ok := s.sessions[req.id]
			if ok {
				if !req.sc.ip().Equal(ss.author.ip()) ||
					req.sc.zone() != ss.author.zone() {
					req.res <- serverFindOrCreateSessionRes{
						err: liberrors.ErrServerCannotUseSessionCreatedByOtherIP{},
					}
					continue
				}
			} else {
				if !req.create {
					req.res <- serverFindOrCreateSessionRes{
						err: liberrors.ErrServerSessionNotFound{},
					}
					continue
				}

				ss = &ServerSession{
					s:      s,
					author: req.sc,
				}
				ss.initialize()
				s.sessions[ss.secretID] = ss
			}

			req.res <- serverFindOrCreateSessionRes{ss: ss}

		case ss := <-s.chCloseSession:
			if sss, ok := s.sessions[ss.secretID]; !ok || sss != ss {
				continue
			}
			delete(s.sessions, ss.secretID)
			ss.Close()

		case req := <-s.chAcquireMulticastIP:
			ip, err := s.doAcquireMulticastIP(req.pair)
			req.res <- serverAcquireMulticastIPRes{ip: ip, err: err}

		case reservation := <-s.chReleaseMulticastIP:
			delete(s.multicastInUse, reservation)

		case <-s.ctx.Done():
			return liberrors.ErrServerTerminated{}
		}
	}
}

// StartAndWait starts the server and waits until a fatal error.
func (s *Server) StartAndWait() error {
	err := s.Start()
	if err != nil {
		return err
	}
	defer s.Close()

	return s.Wait()
}

func (s *Server) findOtherHTTPChannel(sc *ServerConn) *ServerConn {
	for otherChannel := range s.httpChannels {
		if otherChannel != sc &&
			otherChannel.remoteAddr.IP.Equal(sc.remoteAddr.IP) &&
			otherChannel.httpTunnelID == sc.httpTunnelID &&
			otherChannel.httpIsPOST != sc.httpIsPOST {
			return otherChannel
		}
	}
	return nil
}

func (s *Server) doAcquireMulticastIP(pair *ipPortPair) (net.IP, error) {
	if pair != nil {
		if _, inUse := s.multicastInUse[*pair]; inUse {
			return nil, liberrors.ErrServerMulticastIPUnavailable("multicast IP and RTP port are already in use")
		}
		s.multicastInUse[*pair] = struct{}{}
		return pair.ip.AsSlice(), nil
	}

	start := binary.BigEndian.Uint32(s.multicastNextIP)
	mask := binary.BigEndian.Uint32(s.multicastNet.Mask)
	ip32 := start
	var candidate [net.IPv4len]byte

	for {
		ip32 = (ip32 & mask) | ((ip32 + 1) & ^mask)
		binary.BigEndian.PutUint32(candidate[:], ip32)

		candidatePair := ipPortPair{ip: netip.AddrFrom4(candidate), rtpPort: s.MulticastRTPPort}
		if _, inUse := s.multicastInUse[candidatePair]; !inUse {
			s.multicastNextIP = candidate[:]
			s.multicastInUse[candidatePair] = struct{}{}
			return s.multicastNextIP, nil
		}

		if ip32 == start {
			return nil, liberrors.ErrServerMulticastIPUnavailable("multicast IP range is exhausted")
		}
	}
}

func (s *Server) acquireMulticastIP(ip net.IP, rtpPort int) (net.IP, error) {
	var req serverAcquireMulticastIPReq
	if ip != nil {
		addr, ok := netip.AddrFromSlice(ip)
		if !ok {
			return nil, fmt.Errorf("invalid multicast IP: %v", ip)
		}
		req.pair = &ipPortPair{ip: addr.Unmap(), rtpPort: rtpPort}
	}

	req.res = make(chan serverAcquireMulticastIPRes)
	select {
	case s.chAcquireMulticastIP <- req:
		ret := <-req.res
		return ret.ip, ret.err

	case <-s.ctx.Done():
		return nil, liberrors.ErrServerTerminated{}
	}
}

func (s *Server) releaseMulticastIP(ip net.IP, rtpPort int) {
	addr, _ := netip.AddrFromSlice(ip)
	select {
	case s.chReleaseMulticastIP <- ipPortPair{ip: addr, rtpPort: rtpPort}:
	case <-s.ctx.Done():
	}
}

func (s *Server) newConn(nconn net.Conn) {
	select {
	case s.chNewConn <- nconn:
	case <-s.ctx.Done():
		nconn.Close()
	}
}

func (s *Server) listenError(ctx context.Context, err error) {
	select {
	case s.chListenError <- err:
	case <-ctx.Done():
	case <-s.ctx.Done():
	}
}

func (s *Server) closeConn(sc *ServerConn) {
	select {
	case s.chCloseConn <- sc:
	case <-s.ctx.Done():
	}
}

func (s *Server) closeSession(ss *ServerSession) {
	select {
	case s.chCloseSession <- ss:
	case <-s.ctx.Done():
	}
}

func (s *Server) handleHTTPChannel(sc *ServerConn) {
	select {
	case s.chHandleHTTPChannel <- sc:
	case <-s.ctx.Done():
	}
}

func (s *Server) findOrCreateSession(req serverFindOrCreateSessionReq) (*ServerSession, error) {
	req.res = make(chan serverFindOrCreateSessionRes)

	select {
	case s.chFindOrCreateSession <- req:
		res := <-req.res
		return res.ss, res.err

	case <-s.ctx.Done():
		return nil, liberrors.ErrServerTerminated{}
	}
}
