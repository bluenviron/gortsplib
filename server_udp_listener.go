package gortsplib

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/bluenviron/gortsplib/v5/internal/udpreaderr"
	"github.com/bluenviron/gortsplib/v5/pkg/multicast"
	"github.com/bluenviron/gortsplib/v5/pkg/udpbufsize"
)

type clientAddr struct {
	ip   [net.IPv6len]byte // use a fixed-size array to enable the equality operator
	port int
}

func (p *clientAddr) fill(ip net.IP, port int) {
	p.port = port

	if len(ip) == net.IPv4len {
		copy(p.ip[0:], []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff}) // v4InV6Prefix
		copy(p.ip[12:], ip)
	} else {
		copy(p.ip[:], ip)
	}
}

var errClientAddrInUse = errors.New("client address already registered")

func ignoreUDPPacket([]byte) bool {
	return false
}

func createUDPListenerMulticastPair(
	readBufferSize int,
	writeBufferSize int,
	listenPacket func(network, address string) (net.PacketConn, error),
	writeTimeout time.Duration,
	multicastRTPPort int,
	multicastRTCPPort int,
	ip net.IP,
	onListenError func(ctx context.Context, err error),
) (*serverUDPListener, *serverUDPListener, error) {
	rtpl := &serverUDPListener{
		readBufferSize:  readBufferSize,
		writeBufferSize: writeBufferSize,
		listenPacket:    listenPacket,
		writeTimeout:    writeTimeout,
		multicastEnable: true,
		address:         net.JoinHostPort(ip.String(), strconv.FormatInt(int64(multicastRTPPort), 10)),
		onListenError:   onListenError,
	}
	err := rtpl.initialize()
	if err != nil {
		return nil, nil, err
	}

	rtcpl := &serverUDPListener{
		readBufferSize:  readBufferSize,
		writeBufferSize: writeBufferSize,
		listenPacket:    listenPacket,
		writeTimeout:    writeTimeout,
		multicastEnable: true,
		address:         net.JoinHostPort(ip.String(), strconv.FormatInt(int64(multicastRTCPPort), 10)),
		onListenError:   onListenError,
	}
	err = rtcpl.initialize()
	if err != nil {
		rtpl.close()
		return nil, nil, err
	}

	return rtpl, rtcpl, nil
}

type serverUDPListener struct {
	readBufferSize  int
	writeBufferSize int
	listenPacket    func(network, address string) (net.PacketConn, error)
	writeTimeout    time.Duration
	multicastEnable bool
	address         string
	onListenError   func(ctx context.Context, err error)

	ctx           context.Context
	ctxCancel     context.CancelFunc
	pc            packetConn
	listenIP      net.IP
	clientsMutex  sync.RWMutex
	clients       map[clientAddr]readFunc
	sharedClients map[clientAddr]map[any]readFunc

	done chan struct{}
}

func (u *serverUDPListener) initialize() error {
	if u.multicastEnable {
		var err error
		u.pc, err = multicast.NewMultiConn(u.address, false, u.listenPacket)
		if err != nil {
			return err
		}

		host, _, err := net.SplitHostPort(u.address)
		if err != nil {
			return err
		}
		u.listenIP = net.ParseIP(host)
	} else {
		tmp, err := u.listenPacket(restrictNetwork("udp", u.address))
		if err != nil {
			return err
		}
		u.pc = tmp.(packetConn)
		u.listenIP = tmp.LocalAddr().(*net.UDPAddr).IP
	}

	if u.readBufferSize != 0 {
		err := udpbufsize.SetReadSize(u.pc, u.readBufferSize)
		if err != nil {
			u.pc.Close()
			return err
		}
	}

	if u.writeBufferSize != 0 {
		var err error
		if u.multicastEnable {
			err = u.pc.(multicast.Conn).SetWriteBuffer(u.writeBufferSize)
		} else {
			err = udpbufsize.SetWriteSize(u.pc, u.writeBufferSize)
		}
		if err != nil {
			u.pc.Close()
			return err
		}
	}

	u.ctx, u.ctxCancel = context.WithCancel(context.Background())
	u.clients = make(map[clientAddr]readFunc)
	u.sharedClients = make(map[clientAddr]map[any]readFunc)
	u.done = make(chan struct{})

	go u.run()

	return nil
}

func (u *serverUDPListener) close() {
	u.ctxCancel()
	u.pc.Close()
	<-u.done
}

func (u *serverUDPListener) port() int {
	return u.pc.LocalAddr().(*net.UDPAddr).Port
}

func (u *serverUDPListener) run() {
	defer close(u.done)

	var buf []byte

	createNewBuffer := func() {
		buf = make([]byte, udpMaxPayloadSize+1)
	}

	createNewBuffer()

	for {
		n, addr2, err := u.pc.ReadFrom(buf)
		if err != nil {
			if udpreaderr.IsPacketTooBig(err) {
				continue
			}
			if u.ctx.Err() == nil {
				u.onListenError(u.ctx, err)
			}
			break
		}
		addr := addr2.(*net.UDPAddr)

		func() {
			u.clientsMutex.RLock()
			defer u.clientsMutex.RUnlock()

			var ca clientAddr
			ca.fill(addr.IP, addr.Port)
			cb, ok := u.clients[ca]
			if ok {
				if cb(buf[:n]) {
					createNewBuffer()
				}
				return
			}

			for _, cb := range u.sharedClients[ca] {
				// callbacks can modify and retain the payload, give each one its own copy
				cb(append([]byte(nil), buf[:n]...))
			}
		}()
	}
}

func (u *serverUDPListener) write(buf []byte, addr *net.UDPAddr) error {
	// no mutex is needed here since Write() has an internal lock.
	// https://github.com/golang/go/issues/27203#issuecomment-534386117
	u.pc.SetWriteDeadline(time.Now().Add(u.writeTimeout))
	_, err := u.pc.WriteTo(buf, addr)
	return err
}

func (u *serverUDPListener) addClient(ip net.IP, port int) error {
	var addr clientAddr
	addr.fill(ip, port)

	u.clientsMutex.Lock()
	defer u.clientsMutex.Unlock()

	if _, ok := u.clients[addr]; ok {
		return errClientAddrInUse
	}

	u.clients[addr] = ignoreUDPPacket
	return nil
}

func (u *serverUDPListener) activateClient(ip net.IP, port int, cb readFunc) {
	u.setClientReadFunc(ip, port, cb)
}

func (u *serverUDPListener) deactivateClient(ip net.IP, port int) {
	u.setClientReadFunc(ip, port, ignoreUDPPacket)
}

func (u *serverUDPListener) setClientReadFunc(ip net.IP, port int, cb readFunc) {
	var addr clientAddr
	addr.fill(ip, port)

	u.clientsMutex.Lock()
	defer u.clientsMutex.Unlock()

	u.clients[addr] = cb
}

func (u *serverUDPListener) removeClient(ip net.IP, port int) {
	var addr clientAddr
	addr.fill(ip, port)

	u.clientsMutex.Lock()
	defer u.clientsMutex.Unlock()

	delete(u.clients, addr)
}

// activateSharedClient registers a callback for an address that can be used by several owners at once.
func (u *serverUDPListener) activateSharedClient(ip net.IP, port int, owner any, cb readFunc) {
	var addr clientAddr
	addr.fill(ip, port)

	u.clientsMutex.Lock()
	defer u.clientsMutex.Unlock()

	owners, ok := u.sharedClients[addr]
	if !ok {
		owners = make(map[any]readFunc)
		u.sharedClients[addr] = owners
	}
	owners[owner] = cb
}

func (u *serverUDPListener) removeSharedClient(ip net.IP, port int, owner any) {
	var addr clientAddr
	addr.fill(ip, port)

	u.clientsMutex.Lock()
	defer u.clientsMutex.Unlock()

	owners := u.sharedClients[addr]
	delete(owners, owner)
	if len(owners) == 0 {
		delete(u.sharedClients, addr)
	}
}
