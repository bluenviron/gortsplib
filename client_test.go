package gortsplib_test //nolint:revive

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/internal/base64streamreader"
	"github.com/bluenviron/gortsplib/v5/internal/wsreadwriter"
	"github.com/bluenviron/gortsplib/v5/pkg/auth"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/conn"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/headers"
	"github.com/bluenviron/gortsplib/v5/pkg/mikey"
)

func mustParseURL(s string) *base.URL {
	u, err := base.ParseURL(s)
	if err != nil {
		panic(err)
	}
	return u
}

func mikeyGetPayload[T mikey.Payload](mikeyMsg *mikey.Message) (T, bool) {
	var zero T
	for _, wrapped := range mikeyMsg.Payloads {
		if val, ok := wrapped.(T); ok {
			return val, true
		}
	}
	return zero, false
}

func TestClientURLToAddress(t *testing.T) {
	for _, ca := range []struct {
		name string
		url  string
		addr string
	}{
		{
			"rtsp ipv6 with port",
			"rtsp://[::1]:8888/path",
			"[::1]:8888",
		},
		{
			"rtsp ipv6 without port",
			"rtsp://[::1]/path",
			"[::1]:554",
		},
		{
			"rtsps without port",
			"rtsps://2.2.2.2/path",
			"2.2.2.2:322",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			u := mustParseURL(ca.url)

			dialedAddr := make(chan string, 1)

			c := gortsplib.Client{
				Scheme: u.Scheme,
				Host:   u.Host,
				DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
					dialedAddr <- address
					return nil, errors.New("dial interrupted")
				},
			}

			err := c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, _, err = c.Describe(u)
			require.EqualError(t, err, "dial interrupted")
			require.Equal(t, ca.addr, <-dialedAddr)
		})
	}
}

func TestClientUDPWriteBufferSize(t *testing.T) {
	for _, readBufferSize := range []int{0, 10000} {
		t.Run(fmt.Sprintf("readBufferSize=%d", readBufferSize), func(t *testing.T) {
			address, _ := newUDPListenerTestServer(t, &testServerHandler{})
			u, err := base.ParseURL(address)
			require.NoError(t, err)
			var sockets []*udpListenerTestPacketConn
			c := &gortsplib.Client{
				Scheme:             u.Scheme,
				Host:               u.Host,
				Protocol:           new(gortsplib.ProtocolUDP),
				UDPReadBufferSize:  readBufferSize,
				UDPWriteBufferSize: 20000,
				ListenPacket: func(network, address2 string) (net.PacketConn, error) {
					pc, err2 := net.ListenPacket(network, address2)
					if err2 != nil {
						return nil, err2
					}
					wrapped := &udpListenerTestPacketConn{UDPConn: pc.(*net.UDPConn)}
					sockets = append(sockets, wrapped)
					return wrapped, nil
				},
			}
			require.NoError(t, c.Start())
			defer c.Close()
			_, err = c.Announce(u, &description.Session{Medias: []*description.Media{testH264Media}})
			require.NoError(t, err)
			_, err = c.Setup(u, testH264Media, 0, 0)
			require.NoError(t, err)

			require.Len(t, sockets, 2)
			calls := int32(1)
			if readBufferSize != 0 {
				calls++
			}
			for _, pc := range sockets {
				require.Equal(t, calls, pc.syscallConnCalls.Load())
			}
		})
	}
}

func TestClientUDPWriteBufferSizeError(t *testing.T) {
	address, _ := newUDPListenerTestServer(t, &testServerHandler{})
	u, err := base.ParseURL(address)
	require.NoError(t, err)
	var socket *udpListenerTestPacketConn
	c := &gortsplib.Client{
		Scheme:             u.Scheme,
		Host:               u.Host,
		Protocol:           new(gortsplib.ProtocolUDP),
		UDPWriteBufferSize: 20000,
		ListenPacket: func(network, address2 string) (net.PacketConn, error) {
			pc, err2 := net.ListenPacket(network, address2)
			if err2 != nil {
				return nil, err2
			}
			socket = &udpListenerTestPacketConn{
				UDPConn:        pc.(*net.UDPConn),
				syscallConnErr: errors.New("test syscall error"),
			}
			return socket, nil
		},
	}
	require.NoError(t, c.Start())
	defer c.Close()
	_, err = c.Announce(u, &description.Session{Medias: []*description.Media{testH264Media}})
	require.NoError(t, err)
	_, err = c.Setup(u, testH264Media, 30000, 30001)
	require.EqualError(t, err, "test syscall error")
	pc, err := net.ListenPacket("udp4", socket.LocalAddr().String())
	require.NoError(t, err)
	require.NoError(t, pc.Close())
}

func newUDPListenerTestClient(
	t *testing.T,
	address string,
) (*gortsplib.Client, []*udpListenerTestPacketConn) {
	t.Helper()

	u, err := base.ParseURL(address)
	require.NoError(t, err)
	var sockets []*udpListenerTestPacketConn
	c := &gortsplib.Client{
		Scheme:   u.Scheme,
		Host:     u.Host,
		Protocol: new(gortsplib.ProtocolUDP),
		ListenPacket: func(network, address2 string) (net.PacketConn, error) {
			pc, err2 := net.ListenPacket(network, address2)
			if err2 != nil {
				return nil, err2
			}
			wrapped := &udpListenerTestPacketConn{UDPConn: pc.(*net.UDPConn)}
			sockets = append(sockets, wrapped)
			return wrapped, nil
		},
	}
	require.NoError(t, c.Start())
	t.Cleanup(c.Close)

	medi := testH264Media
	_, err = c.Announce(u, &description.Session{Medias: []*description.Media{medi}})
	require.NoError(t, err)
	_, err = c.Setup(u, medi, 0, 0)
	require.NoError(t, err)
	return c, sockets
}

func TestClientUDPOversizedPacket(t *testing.T) {
	for _, source := range []string{"known", "unknown"} {
		t.Run(source, func(t *testing.T) {
			address, serverSockets := newUDPListenerTestServer(t, &testServerHandler{})
			c, clientSockets := newUDPListenerTestClient(t, address)
			received := make(chan struct{}, 1)
			c.OnPacketRTCPAny(func(_ *description.Media, _ rtcp.Packet) {
				received <- struct{}{}
			})
			_, err := c.Record()
			require.NoError(t, err)

			var sender net.PacketConn = serverSockets[1]
			if source == "unknown" {
				sender, err = net.ListenPacket("udp4", "127.0.0.1:0")
				require.NoError(t, err)
				defer sender.Close()
			}
			addr := clientSockets[1].LocalAddr().(*net.UDPAddr)
			addr = &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: addr.Port}
			_, err = sender.WriteTo(bytes.Repeat([]byte{0x01}, 4096), addr)
			require.NoError(t, err)
			payload, err := (&rtcp.ReceiverReport{SSRC: 123}).Marshal()
			require.NoError(t, err)
			_, err = serverSockets[1].WriteTo(payload, addr)
			require.NoError(t, err)

			select {
			case <-received:
			case <-time.After(3 * time.Second):
				t.Fatal("UDP listener stopped after an oversized packet")
			}
		})
	}
}

func TestClientUDPListenError(t *testing.T) {
	for _, state := range []string{"idle", "request"} {
		for _, listener := range []string{"rtp", "rtcp"} {
			t.Run(state+"/"+listener, func(t *testing.T) {
				requestReceived := make(chan struct{})
				releaseRequest := make(chan struct{})
				handler := &testServerHandler{}
				if state == "request" {
					handler.onRecord = func(_ *gortsplib.ServerHandlerOnRecordCtx) (*base.Response, error) {
						close(requestReceived)
						<-releaseRequest
						return &base.Response{StatusCode: base.StatusOK}, nil
					}
				}
				address, _ := newUDPListenerTestServer(t, handler)
				c, sockets := newUDPListenerTestClient(t, address)
				t.Cleanup(func() { close(releaseRequest) })

				recordDone := make(chan error, 1)
				if state == "request" {
					go func() {
						_, err := c.Record()
						recordDone <- err
					}()
					select {
					case <-requestReceived:
					case <-time.After(3 * time.Second):
						t.Fatal("RECORD request not received")
					}
				} else {
					_, err := c.Record()
					require.NoError(t, err)
				}

				index := 0
				if listener == "rtcp" {
					index = 1
				}
				sockets[index].fail.Store(true)
				require.NoError(t, sockets[index].SetReadDeadline(time.Now()))

				if state == "request" {
					select {
					case err := <-recordDone:
						require.EqualError(t, err, "UDP read failed")
					case <-time.After(3 * time.Second):
						t.Fatal("RECORD did not return the listener error")
					}
				}

				waitDone := make(chan error, 1)
				go func() { waitDone <- c.Wait() }()
				select {
				case err := <-waitDone:
					require.EqualError(t, err, "UDP read failed")
				case <-time.After(3 * time.Second):
					t.Fatal("Wait did not return the listener error")
				}
			})
		}
	}
}

func TestClientClose(t *testing.T) {
	u, err := base.ParseURL("rtsp://localhost:8554/teststream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	err = c.Start()
	require.NoError(t, err)

	c.Close()

	_, err = c.Options(u)
	require.EqualError(t, err, "terminated")

	_, _, err = c.Describe(u)
	require.EqualError(t, err, "terminated")

	_, err = c.Announce(u, nil)
	require.EqualError(t, err, "terminated")

	_, err = c.Setup(nil, nil, 0, 0)
	require.EqualError(t, err, "terminated")

	_, err = c.Play(nil)
	require.EqualError(t, err, "terminated")

	_, err = c.Record()
	require.EqualError(t, err, "terminated")

	_, err = c.Pause()
	require.EqualError(t, err, "terminated")
}

func TestClientCloseDuringRequest(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:8554")
	require.NoError(t, err)
	defer l.Close()

	requestReceived := make(chan struct{})
	releaseConn := make(chan struct{})

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		req, err2 := conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Options, req.Method)

		close(requestReceived)
		<-releaseConn
	}()

	u, err := base.ParseURL("rtsp://localhost:8554/teststream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	err = c.Start()
	require.NoError(t, err)

	optionsDone := make(chan struct{})
	go func() {
		defer close(optionsDone)
		_, err2 := c.Options(u)
		require.Error(t, err2)
	}()

	<-requestReceived
	c.Close()
	<-optionsDone
	close(releaseConn)
}

func TestClientSession(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:8554")
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		req, err2 := conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Options, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Public": base.HeaderValue{strings.Join([]string{
					string(base.Describe),
				}, ", ")},
				"Session": base.HeaderValue{"123456"},
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Describe, req.Method)
		require.Equal(t, base.HeaderValue{"123456"}, req.Header["Session"])

		medias := []*description.Media{testH264Media}

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Content-Type": base.HeaderValue{"application/sdp"},
				"Session":      base.HeaderValue{"123456"},
			},
			Body: mediasToSDP(medias),
		})
		require.NoError(t, err2)
	}()

	u, err := base.ParseURL("rtsp://localhost:8554/stream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	err = c.Start()
	require.NoError(t, err)
	defer c.Close()

	_, _, err = c.Describe(u)
	require.NoError(t, err)
}

func TestClientNetConn(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	defer l.Close()

	releaseServer := make(chan struct{})
	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		req, err2 := conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Options, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Public": base.HeaderValue{strings.Join([]string{
					string(base.Describe),
				}, ", ")},
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Describe, req.Method)

		medias := []*description.Media{testH264Media}

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Content-Type": base.HeaderValue{"application/sdp"},
			},
			Body: mediasToSDP(medias),
		})
		require.NoError(t, err2)

		<-releaseServer
	}()

	u, err := base.ParseURL("rtsp://" + l.Addr().String() + "/stream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	err = c.Start()
	require.NoError(t, err)

	// before any request, the control connection is not open
	require.Nil(t, c.NetConn())

	_, _, err = c.Describe(u)
	require.NoError(t, err)

	// after a request, NetConn returns the control connection
	nc := c.NetConn()
	require.NotNil(t, nc)

	remoteAddr := nc.RemoteAddr().(*net.TCPAddr)
	require.True(t, remoteAddr.IP.IsLoopback())
	require.Equal(t, l.Addr().(*net.TCPAddr).Port, remoteAddr.Port)

	localAddr := nc.LocalAddr().(*net.TCPAddr)
	require.True(t, localAddr.IP.IsLoopback())

	close(releaseServer)
	c.Close()

	// after Close, the control connection is gone
	require.Nil(t, c.NetConn())
}

func TestClientCloseReleasesUDPSourcePorts(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		req, err2 := conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Options, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Public": base.HeaderValue{strings.Join([]string{
					string(base.Describe),
					string(base.Setup),
					string(base.Teardown),
				}, ", ")},
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Describe, req.Method)

		medias := []*description.Media{testH264Media}

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Content-Type": base.HeaderValue{"application/sdp"},
				"Content-Base": base.HeaderValue{"rtsp://" + l.Addr().String() + "/teststream/"},
			},
			Body: mediasToSDP(medias),
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Setup, req.Method)

		var inTH headers.Transport
		err2 = inTH.Unmarshal(req.Header["Transport"])
		require.NoError(t, err2)
		require.Equal(t, [2]int{40000, 40001}, *inTH.ClientPorts)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Transport": headers.Transport{
					Protocol:    headers.TransportProtocolUDP,
					Delivery:    new(headers.TransportDeliveryUnicast),
					ClientPorts: inTH.ClientPorts,
					ServerPorts: &[2]int{34556, 34557},
				}.Marshal(),
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Teardown, req.Method)

		err2 = conn.WriteResponse(&base.Response{StatusCode: base.StatusOK})
		require.NoError(t, err2)
	}()

	u := mustParseURL("rtsp://" + l.Addr().String() + "/teststream")
	c := gortsplib.Client{
		Scheme:             u.Scheme,
		Host:               u.Host,
		Protocol:           new(gortsplib.ProtocolUDP),
		UDPSourcePortRange: [2]uint16{40000, 40001},
	}

	err = c.Start()
	require.NoError(t, err)

	sd, _, err := c.Describe(u)
	require.NoError(t, err)

	err = c.SetupAll(sd.BaseURL, sd.Medias)
	require.NoError(t, err)

	c.Close()

	for _, port := range [2]int{40000, 40001} {
		var l2 net.PacketConn
		l2, err = net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		require.NoError(t, err)
		l2.Close()
	}
}

func TestClientUDPSourcePorts(t *testing.T) {
	t.Run("range exhausted", func(t *testing.T) {
		for _, port := range []string{"40000", "40001"} {
			ln, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", port))
			require.NoError(t, err)
			defer ln.Close()
		}

		l, err := net.Listen("tcp", "localhost:8554")
		require.NoError(t, err)
		defer l.Close()

		serverDone := make(chan struct{})
		defer func() { <-serverDone }()

		go func() {
			defer close(serverDone)

			nconn, err2 := l.Accept()
			require.NoError(t, err2)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			req, err2 := conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Options, req.Method)

			err2 = conn.WriteResponse(&base.Response{
				StatusCode: base.StatusOK,
				Header: base.Header{
					"Public": base.HeaderValue{strings.Join([]string{
						string(base.Describe),
						string(base.Setup),
					}, ", ")},
				},
			})
			require.NoError(t, err2)

			req, err2 = conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Describe, req.Method)

			medias := []*description.Media{testH264Media}

			err2 = conn.WriteResponse(&base.Response{
				StatusCode: base.StatusOK,
				Header: base.Header{
					"Content-Type": base.HeaderValue{"application/sdp"},
					"Content-Base": base.HeaderValue{"rtsp://localhost:8554/teststream/"},
				},
				Body: mediasToSDP(medias),
			})
			require.NoError(t, err2)

			_, err2 = conn.ReadRequest()
			require.True(t, err2 == nil || errors.Is(err2, io.EOF), "server error: %v", err2)
		}()

		u := mustParseURL("rtsp://localhost:8554/teststream")
		c := gortsplib.Client{
			Scheme:             u.Scheme,
			Host:               u.Host,
			Protocol:           new(gortsplib.ProtocolUDP),
			UDPSourcePortRange: [2]uint16{40000, 40001},
		}

		err = c.Start()
		require.NoError(t, err)
		defer c.Close()

		sd, _, err := c.Describe(u)
		require.NoError(t, err)

		err = c.SetupAll(sd.BaseURL, sd.Medias)
		require.EqualError(t, err, "could not find two consecutive UDP ports in range 40000-40001")
	})

	t.Run("choose ports inside range", func(t *testing.T) { //nolint:dupl
		for _, port := range []string{"40000", "40001"} {
			ln, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", port))
			require.NoError(t, err)
			defer ln.Close()
		}

		l, err := net.Listen("tcp", "localhost:8554")
		require.NoError(t, err)
		defer l.Close()

		serverDone := make(chan struct{})
		defer func() { <-serverDone }()

		go func() {
			defer close(serverDone)

			nconn, err2 := l.Accept()
			require.NoError(t, err2)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			req, err2 := conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Options, req.Method)

			err2 = conn.WriteResponse(&base.Response{
				StatusCode: base.StatusOK,
				Header: base.Header{
					"Public": base.HeaderValue{strings.Join([]string{
						string(base.Describe),
						string(base.Setup),
						string(base.Teardown),
					}, ", ")},
				},
			})
			require.NoError(t, err2)

			req, err2 = conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Describe, req.Method)

			medias := []*description.Media{testH264Media}

			err2 = conn.WriteResponse(&base.Response{
				StatusCode: base.StatusOK,
				Header: base.Header{
					"Content-Type": base.HeaderValue{"application/sdp"},
					"Content-Base": base.HeaderValue{"rtsp://localhost:8554/teststream/"},
				},
				Body: mediasToSDP(medias),
			})
			require.NoError(t, err2)

			req, err2 = conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Setup, req.Method)

			var inTH headers.Transport
			err2 = inTH.Unmarshal(req.Header["Transport"])
			require.NoError(t, err2)
			require.Equal(t, [2]int{40002, 40003}, *inTH.ClientPorts)

			err2 = conn.WriteResponse(&base.Response{
				StatusCode: base.StatusOK,
				Header: base.Header{
					"Transport": headers.Transport{
						Protocol:    headers.TransportProtocolUDP,
						Delivery:    new(headers.TransportDeliveryUnicast),
						ClientPorts: inTH.ClientPorts,
						ServerPorts: &[2]int{34556, 34557},
					}.Marshal(),
				},
			})
			require.NoError(t, err2)

			req, err2 = conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Teardown, req.Method)

			err2 = conn.WriteResponse(&base.Response{StatusCode: base.StatusOK})
			require.NoError(t, err2)
		}()

		u := mustParseURL("rtsp://localhost:8554/teststream")
		c := gortsplib.Client{
			Scheme:             u.Scheme,
			Host:               u.Host,
			Protocol:           new(gortsplib.ProtocolUDP),
			UDPSourcePortRange: [2]uint16{40000, 40003},
		}

		err = c.Start()
		require.NoError(t, err)
		defer c.Close()

		sd, _, err := c.Describe(u)
		require.NoError(t, err)

		err = c.SetupAll(sd.BaseURL, sd.Medias)
		require.NoError(t, err)
	})

	t.Run("choose consecutive ports with odd range start", func(t *testing.T) { //nolint:dupl
		for _, port := range []string{"40002", "40003"} {
			ln, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", port))
			require.NoError(t, err)
			defer ln.Close()
		}

		l, err := net.Listen("tcp", "localhost:8554")
		require.NoError(t, err)
		defer l.Close()

		serverDone := make(chan struct{})
		defer func() { <-serverDone }()

		go func() {
			defer close(serverDone)

			nconn, err2 := l.Accept()
			require.NoError(t, err2)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			req, err2 := conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Options, req.Method)

			err2 = conn.WriteResponse(&base.Response{
				StatusCode: base.StatusOK,
				Header: base.Header{
					"Public": base.HeaderValue{strings.Join([]string{
						string(base.Describe),
						string(base.Setup),
						string(base.Teardown),
					}, ", ")},
				},
			})
			require.NoError(t, err2)

			req, err2 = conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Describe, req.Method)

			medias := []*description.Media{testH264Media}

			err2 = conn.WriteResponse(&base.Response{
				StatusCode: base.StatusOK,
				Header: base.Header{
					"Content-Type": base.HeaderValue{"application/sdp"},
					"Content-Base": base.HeaderValue{"rtsp://localhost:8554/teststream/"},
				},
				Body: mediasToSDP(medias),
			})
			require.NoError(t, err2)

			req, err2 = conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Setup, req.Method)

			var inTH headers.Transport
			err2 = inTH.Unmarshal(req.Header["Transport"])
			require.NoError(t, err2)
			require.Equal(t, [2]int{40004, 40005}, *inTH.ClientPorts)

			err2 = conn.WriteResponse(&base.Response{
				StatusCode: base.StatusOK,
				Header: base.Header{
					"Transport": headers.Transport{
						Protocol:    headers.TransportProtocolUDP,
						Delivery:    new(headers.TransportDeliveryUnicast),
						ClientPorts: inTH.ClientPorts,
						ServerPorts: &[2]int{34556, 34557},
					}.Marshal(),
				},
			})
			require.NoError(t, err2)

			req, err2 = conn.ReadRequest()
			require.NoError(t, err2)
			require.Equal(t, base.Teardown, req.Method)

			err2 = conn.WriteResponse(&base.Response{StatusCode: base.StatusOK})
			require.NoError(t, err2)
		}()

		u := mustParseURL("rtsp://localhost:8554/teststream")
		c := gortsplib.Client{
			Scheme:             u.Scheme,
			Host:               u.Host,
			Protocol:           new(gortsplib.ProtocolUDP),
			UDPSourcePortRange: [2]uint16{40001, 40005},
		}

		err = c.Start()
		require.NoError(t, err)
		defer c.Close()

		sd, _, err := c.Describe(u)
		require.NoError(t, err)

		err = c.SetupAll(sd.BaseURL, sd.Medias)
		require.NoError(t, err)
	})
}

func TestClientUDPSourcePortsRetry(t *testing.T) {
	for _, ca := range []struct {
		name string
		err  error
	}{
		{"windows address in use", syscall.Errno(10048)},
		{"permission denied", syscall.EACCES},
		{"other error", errors.New("bind failed")},
	} {
		for _, listener := range []string{"rtp", "rtcp"} {
			t.Run(ca.name+"/"+listener, func(t *testing.T) {
				address, _ := newUDPListenerTestServer(t, &testServerHandler{})
				u := mustParseURL(address)

				var attempts []string
				var sockets []net.PacketConn
				failAt := 1
				if listener == "rtcp" {
					failAt = 2
				}
				c := &gortsplib.Client{
					Scheme:             u.Scheme,
					Host:               u.Host,
					Protocol:           new(gortsplib.ProtocolUDP),
					UDPSourcePortRange: [2]uint16{1000, 1005},
					ListenPacket: func(network, address2 string) (net.PacketConn, error) {
						attempts = append(attempts, address2)
						if len(attempts) == failAt {
							return nil, &net.OpError{Op: "listen", Net: network, Err: ca.err}
						}
						pc, err := net.ListenPacket(network, "127.0.0.1:0")
						if err == nil {
							sockets = append(sockets, pc)
							t.Cleanup(func() { pc.Close() })
						}
						return pc, err
					},
				}
				require.NoError(t, c.Start())
				t.Cleanup(c.Close)
				_, err := c.Announce(u, &description.Session{Medias: []*description.Media{testH264Media}})
				require.NoError(t, err)
				_, err = c.Setup(u, testH264Media, 0, 0)
				require.NoError(t, err)
				require.Len(t, attempts, failAt+2)
				require.NotEqual(t, attempts[0], attempts[failAt])

				if listener == "rtcp" {
					_, err = sockets[0].WriteTo([]byte{0x01}, sockets[1].LocalAddr())
					require.ErrorIs(t, err, net.ErrClosed)
				}
			})
		}
	}
}

func TestClientAuth(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:8554")
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		req, err2 := conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Options, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Public": base.HeaderValue{strings.Join([]string{
					string(base.Describe),
				}, ", ")},
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Describe, req.Method)

		nonce, err2 := auth.GenerateNonce()
		require.NoError(t, err2)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusUnauthorized,
			Header: base.Header{
				"WWW-Authenticate": auth.GenerateWWWAuthenticate(nil, "IPCAM", nonce),
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Describe, req.Method)

		err2 = auth.Verify(req, "myuser", "mypass", nil, "IPCAM", nonce)
		require.NoError(t, err2)

		medias := []*description.Media{testH264Media}

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Content-Type": base.HeaderValue{"application/sdp"},
			},
			Body: mediasToSDP(medias),
		})
		require.NoError(t, err2)
	}()

	u, err := base.ParseURL("rtsp://myuser:mypass@localhost:8554/stream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	err = c.Start()
	require.NoError(t, err)
	defer c.Close()

	_, _, err = c.Describe(u)
	require.NoError(t, err)
}

func TestClientCSeq(t *testing.T) {
	for _, ca := range []string{
		"different cseq",
		"space at the end",
	} {
		t.Run(ca, func(t *testing.T) {
			l, err := net.Listen("tcp", "localhost:8554")
			require.NoError(t, err)
			defer l.Close()

			serverDone := make(chan struct{})
			defer func() { <-serverDone }()

			go func() {
				defer close(serverDone)

				nconn, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn.Close()
				conn := conn.NewConn(bufio.NewReader(nconn), nconn)

				req, err2 := conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Options, req.Method)

				switch ca {
				case "different cseq":
					err2 = conn.WriteResponse(&base.Response{
						StatusCode: base.StatusOK,
						Header: base.Header{
							"Public": base.HeaderValue{strings.Join([]string{
								string(base.Describe),
							}, ", ")},
							"CSeq": base.HeaderValue{"150"},
						},
					})
					require.NoError(t, err2)

					err2 = conn.WriteResponse(&base.Response{
						StatusCode: base.StatusOK,
						Header: base.Header{
							"Public": base.HeaderValue{strings.Join([]string{
								string(base.Describe),
							}, ", ")},
							"CSeq": req.Header["CSeq"],
						},
					})
					require.NoError(t, err2)

				case "space at the end":
					err2 = conn.WriteResponse(&base.Response{
						StatusCode: base.StatusOK,
						Header: base.Header{
							"Public": base.HeaderValue{strings.Join([]string{
								string(base.Describe),
							}, ", ")},
							"CSeq": base.HeaderValue{req.Header["CSeq"][0] + " "},
						},
					})
					require.NoError(t, err2)
				}
			}()

			u, err := base.ParseURL("rtsp://localhost:8554/teststream")
			require.NoError(t, err)

			c := gortsplib.Client{
				Scheme: u.Scheme,
				Host:   u.Host,
			}

			err = c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, err = c.Options(u)
			require.NoError(t, err)
		})
	}
}

func TestClientDescribeCharset(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:8554")
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		req, err2 := conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Options, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Public": base.HeaderValue{strings.Join([]string{
					string(base.Describe),
				}, ", ")},
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Describe, req.Method)
		require.Equal(t, mustParseURL("rtsp://localhost:8554/teststream"), req.URL)

		medias := []*description.Media{testH264Media}

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Content-Type": base.HeaderValue{"application/sdp; charset=utf-8"},
				"Content-Base": base.HeaderValue{"rtsp://localhost:8554/teststream/"},
			},
			Body: mediasToSDP(medias),
		})
		require.NoError(t, err2)
	}()

	u, err := base.ParseURL("rtsp://localhost:8554/teststream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	err = c.Start()
	require.NoError(t, err)
	defer c.Close()

	_, _, err = c.Describe(u)
	require.NoError(t, err)
}

func TestClientDescribeRedirectLimit(t *testing.T) {
	const maxRedirects = 10

	for _, redirectCount := range []int{maxRedirects, maxRedirects + 1} {
		t.Run(fmt.Sprintf("%d redirects", redirectCount), func(t *testing.T) {
			startServer := func(handler *testServerHandler) string {
				var addr string
				s := gortsplib.Server{
					RTSPAddress: "127.0.0.1:0",
					Listen: func(network, address string) (net.Listener, error) {
						l, err := net.Listen(network, address)
						if err == nil {
							addr = l.Addr().String()
						}
						return l, err
					},
					Handler: handler,
				}
				require.NoError(t, s.Start())
				t.Cleanup(s.Close)
				return addr
			}

			redirects := make(map[string]string, redirectCount-1)
			for i := 1; i < redirectCount; i++ {
				redirects["/"+strconv.Itoa(i)] = "/" + strconv.Itoa(i+1)
			}

			redirectAddr := startServer(&testServerHandler{
				onDescribe: func(ctx *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
					if next, ok := redirects[ctx.Request.URL.Path]; ok {
						u := ctx.Request.URL.Clone()
						u.Path = next
						return &base.Response{
							StatusCode: base.StatusMovedPermanently,
							Header:     base.Header{"Location": base.HeaderValue{u.String()}},
						}, nil, nil
					}

					if ctx.Request.URL.Path == "/0" {
						return &base.Response{StatusCode: base.StatusNotFound}, nil, nil
					}

					return &base.Response{
						StatusCode: base.StatusOK,
						Body:       mediasToSDP([]*description.Media{testH264Media}),
					}, nil, nil
				},
			})

			var serveOriginal atomic.Bool
			addr := startServer(&testServerHandler{
				onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
					if serveOriginal.Load() {
						return &base.Response{
							StatusCode: base.StatusOK,
							Body:       mediasToSDP([]*description.Media{testH264Media}),
						}, nil, nil
					}

					return &base.Response{
						StatusCode: base.StatusMovedPermanently,
						Header:     base.Header{"Location": base.HeaderValue{"rtsp://" + redirectAddr + "/1"}},
					}, nil, nil
				},
			})

			c := gortsplib.Client{Scheme: "rtsp", Host: addr}
			require.NoError(t, c.Start())
			defer c.Close()

			u := mustParseURL("rtsp://" + addr + "/0")
			desc, res, err := c.Describe(u)
			if redirectCount == maxRedirects {
				require.NoError(t, err)
				require.Equal(t, base.StatusOK, res.StatusCode)
				require.Equal(t, "/10/", desc.BaseURL.Path)
			} else {
				require.EqualError(t, err, "too many DESCRIBE redirects")
				require.Nil(t, desc)
				require.Equal(t, base.StatusMovedPermanently, res.StatusCode)
				require.Equal(t, base.HeaderValue{"rtsp://" + redirectAddr + "/11"}, res.Header["Location"])

				serveOriginal.Store(true)
				desc, res, err = c.Describe(u)
				require.NoError(t, err)
				require.Equal(t, base.StatusOK, res.StatusCode)
				require.Equal(t, "/0/", desc.BaseURL.Path)
			}
		})
	}
}

func TestClientReplyToServerRequest(t *testing.T) {
	for _, ca := range []string{"after response", "before response"} {
		t.Run(ca, func(t *testing.T) {
			l, err := net.Listen("tcp", "localhost:8554")
			require.NoError(t, err)
			defer l.Close()

			serverDone := make(chan struct{})

			go func() {
				defer close(serverDone)

				nconn, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn.Close()
				conn := conn.NewConn(bufio.NewReader(nconn), nconn)

				req, err2 := conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Options, req.Method)

				if ca == "after response" {
					err2 = conn.WriteResponse(&base.Response{
						StatusCode: base.StatusOK,
						Header: base.Header{
							"Public": base.HeaderValue{strings.Join([]string{
								string(base.Describe),
							}, ", ")},
						},
					})
					require.NoError(t, err2)

					err2 = conn.WriteRequest(&base.Request{
						Method: base.Options,
						URL:    nil,
						Header: base.Header{
							"CSeq": base.HeaderValue{"4"},
						},
					})
					require.NoError(t, err2)

					var res *base.Response
					res, err2 = conn.ReadResponse()
					require.NoError(t, err2)
					require.Equal(t, base.StatusOK, res.StatusCode)
					require.Equal(t, "4", res.Header["CSeq"][0])
				} else {
					err2 = conn.WriteRequest(&base.Request{
						Method: base.Options,
						URL:    nil,
						Header: base.Header{
							"CSeq": base.HeaderValue{"4"},
						},
					})
					require.NoError(t, err2)

					var res *base.Response
					res, err2 = conn.ReadResponse()
					require.NoError(t, err2)
					require.Equal(t, base.StatusOK, res.StatusCode)
					require.Equal(t, "4", res.Header["CSeq"][0])

					err2 = conn.WriteResponse(&base.Response{
						StatusCode: base.StatusOK,
						Header: base.Header{
							"Public": base.HeaderValue{strings.Join([]string{
								string(base.Describe),
							}, ", ")},
						},
					})
					require.NoError(t, err2)
				}
			}()

			u, err := base.ParseURL("rtsp://localhost:8554/stream")
			require.NoError(t, err)

			c := gortsplib.Client{
				Scheme: u.Scheme,
				Host:   u.Host,
			}

			err = c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, err = c.Options(u)
			require.NoError(t, err)

			<-serverDone
		})
	}
}

func TestClientRelativeContentBase(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:8554")
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		req, err2 := conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Options, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Public": base.HeaderValue{strings.Join([]string{
					string(base.Describe),
				}, ", ")},
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Describe, req.Method)
		require.Equal(t, mustParseURL("rtsp://localhost:8554/teststream"), req.URL)

		medias := []*description.Media{testH264Media}

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Content-Type": base.HeaderValue{"application/sdp; charset=utf-8"},
				"Content-Base": base.HeaderValue{"/relative-content-base"},
			},
			Body: mediasToSDP(medias),
		})
		require.NoError(t, err2)
	}()

	u, err := base.ParseURL("rtsp://localhost:8554/teststream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	err = c.Start()
	require.NoError(t, err)
	defer c.Close()

	desc, _, err := c.Describe(u)
	require.NoError(t, err)

	require.Equal(t, "rtsp://localhost:8554/relative-content-base", desc.BaseURL.String())
}

func TestClientRTSPS(t *testing.T) {
	cert, err := tls.X509KeyPair(serverCert, serverKey)
	require.NoError(t, err)

	l, err := tls.Listen("tcp", "localhost:8554", &tls.Config{
		Certificates: []tls.Certificate{cert},
		VerifyConnection: func(cs tls.ConnectionState) error {
			// check that SNI is correctly filled by client
			require.Equal(t, "localhost", cs.ServerName)
			return nil
		},
	})
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		req, err2 := conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Options, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Public": base.HeaderValue{strings.Join([]string{
					string(base.Describe),
				}, ", ")},
			},
		})
		require.NoError(t, err2)
	}()

	u, err := base.ParseURL("rtsps://localhost:8554/teststream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
		TLSConfig: &tls.Config{
			InsecureSkipVerify: true,
		},
	}

	err = c.Start()
	require.NoError(t, err)
	defer c.Close()

	res, err := c.Options(u)
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)
}

func TestClientTunnelHTTP(t *testing.T) {
	for _, ca := range []string{"http", "https"} {
		t.Run(ca, func(t *testing.T) {
			var l net.Listener
			var err error

			if ca == "http" {
				l, err = net.Listen("tcp", "localhost:8554")
				require.NoError(t, err)
				defer l.Close()
			} else {
				var cert tls.Certificate
				cert, err = tls.X509KeyPair(serverCert, serverKey)
				require.NoError(t, err)

				l, err = tls.Listen("tcp", "localhost:8554", &tls.Config{
					Certificates: []tls.Certificate{cert},
					VerifyConnection: func(cs tls.ConnectionState) error {
						// check that SNI is correctly filled by client
						require.Equal(t, "localhost", cs.ServerName)
						return nil
					},
				})
				require.NoError(t, err)
				defer l.Close()
			}

			var scheme string
			if ca == "http" {
				scheme = "rtsp"
			} else {
				scheme = "rtsps"
			}

			serverDone := make(chan struct{})
			defer func() { <-serverDone }()

			go func() {
				defer close(serverDone)

				nconn1, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn1.Close()

				buf1 := bufio.NewReader(nconn1)
				req1, err2 := http.ReadRequest(buf1)
				require.NoError(t, err2)

				require.Equal(t, &http.Request{
					Method:     http.MethodGet,
					Proto:      "HTTP/1.1",
					ProtoMajor: 1,
					ProtoMinor: 1,
					URL: &url.URL{
						Path: "/teststream",
					},
					Host:       "localhost:8554",
					RequestURI: "/teststream",
					Header: http.Header{
						"Accept":          []string{"application/x-rtsp-tunnelled"},
						"X-Sessioncookie": req1.Header["X-Sessioncookie"],
						"X-Custom":        []string{"custom-value"},
					},
					Body: req1.Body,
				}, req1)

				require.NotEmpty(t, req1.Header.Get("X-Sessioncookie"))

				h := http.Header{}
				h.Set("Cache-Control", "no-cache")
				h.Set("Connection", "close")
				h.Set("Content-Type", "application/x-rtsp-tunnelled")
				h.Set("Pragma", "no-cache")
				res := http.Response{
					StatusCode:    http.StatusOK,
					ProtoMajor:    1,
					ProtoMinor:    req1.ProtoMinor,
					Header:        h,
					ContentLength: -1,
				}
				var resBuf bytes.Buffer
				res.Write(&resBuf) //nolint:errcheck
				_, err = nconn1.Write(resBuf.Bytes())
				require.NoError(t, err)

				nconn2, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn2.Close()

				buf2 := bufio.NewReader(nconn2)
				req2, err2 := http.ReadRequest(buf2)
				require.NoError(t, err2)

				require.Equal(t, &http.Request{
					Method:     http.MethodPost,
					Proto:      "HTTP/1.1",
					ProtoMajor: 1,
					ProtoMinor: 1,
					URL: &url.URL{
						Path: "/teststream",
					},
					Host:       "localhost:8554",
					RequestURI: "/teststream",
					Header: http.Header{
						"Content-Type":    []string{"application/x-rtsp-tunnelled"},
						"Content-Length":  []string{"30000"},
						"X-Sessioncookie": req2.Header["X-Sessioncookie"],
						"X-Custom":        []string{"custom-value"},
					},
					ContentLength: 30000,
					Body:          req2.Body,
				}, req2)

				require.Equal(t, req1.Header.Get("X-Sessioncookie"), req2.Header.Get("X-Sessioncookie"))

				h = http.Header{}
				h.Set("Cache-Control", "no-cache")
				h.Set("Connection", "close")
				h.Set("Content-Type", "application/x-rtsp-tunnelled")
				h.Set("Pragma", "no-cache")
				res = http.Response{
					StatusCode:    http.StatusOK,
					ProtoMajor:    1,
					ProtoMinor:    req1.ProtoMinor,
					Header:        h,
					ContentLength: -1,
				}
				resBuf = bytes.Buffer{}
				res.Write(&resBuf) //nolint:errcheck
				_, err = nconn2.Write(resBuf.Bytes())
				require.NoError(t, err)

				conn := conn.NewConn(bufio.NewReader(base64streamreader.New(buf2)), nconn1)

				req, err2 := conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Options, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Public": base.HeaderValue{strings.Join([]string{
							string(base.Describe),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Describe, req.Method)
				require.Equal(t, mustParseURL(scheme+"://localhost:8554/teststream"), req.URL)

				medias := []*description.Media{testH264Media}

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Content-Type": base.HeaderValue{"application/sdp; charset=utf-8"},
						"Content-Base": base.HeaderValue{"/relative-content-base"},
					},
					Body: mediasToSDP(medias),
				})
				require.NoError(t, err2)
			}()

			u, err := base.ParseURL(scheme + "://localhost:8554/teststream")
			require.NoError(t, err)

			c := gortsplib.Client{
				Scheme: u.Scheme,
				Host:   u.Host,
				Tunnel: gortsplib.TunnelHTTP,
				OnHTTPRequest: func(req *http.Request) {
					req.Header.Set("X-Custom", "custom-value")
				},
				TLSConfig: &tls.Config{
					InsecureSkipVerify: true,
				},
			}

			err = c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, res, err := c.Describe(u)
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)
		})
	}
}

func TestClientTunnelHTTPPostResponseAfterRTSPRequest(t *testing.T) {
	for _, ca := range []string{"http", "https"} {
		t.Run(ca, func(t *testing.T) {
			var l net.Listener
			var err error

			if ca == "http" {
				l, err = net.Listen("tcp", "localhost:8554")
				require.NoError(t, err)
				defer l.Close()
			} else {
				var cert tls.Certificate
				cert, err = tls.X509KeyPair(serverCert, serverKey)
				require.NoError(t, err)

				l, err = tls.Listen("tcp", "localhost:8554", &tls.Config{
					Certificates: []tls.Certificate{cert},
					VerifyConnection: func(cs tls.ConnectionState) error {
						require.Equal(t, "localhost", cs.ServerName)
						return nil
					},
				})
				require.NoError(t, err)
				defer l.Close()
			}

			var scheme string
			if ca == "http" {
				scheme = "rtsp"
			} else {
				scheme = "rtsps"
			}

			serverDone := make(chan struct{})
			defer func() { <-serverDone }()

			go func() {
				defer close(serverDone)

				nconn1, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn1.Close()

				buf1 := bufio.NewReader(nconn1)
				req1, err2 := http.ReadRequest(buf1)
				require.NoError(t, err2)

				require.Equal(t, &http.Request{
					Method:     http.MethodGet,
					Proto:      "HTTP/1.1",
					ProtoMajor: 1,
					ProtoMinor: 1,
					URL: &url.URL{
						Path: "/teststream",
					},
					Host:       "localhost:8554",
					RequestURI: "/teststream",
					Header: http.Header{
						"Accept":          []string{"application/x-rtsp-tunnelled"},
						"X-Sessioncookie": req1.Header["X-Sessioncookie"],
					},
					Body: req1.Body,
				}, req1)

				require.NotEmpty(t, req1.Header.Get("X-Sessioncookie"))

				h := http.Header{}
				h.Set("Cache-Control", "no-cache")
				h.Set("Connection", "close")
				h.Set("Content-Type", "application/x-rtsp-tunnelled")
				h.Set("Pragma", "no-cache")
				res := http.Response{
					StatusCode:    http.StatusOK,
					ProtoMajor:    1,
					ProtoMinor:    req1.ProtoMinor,
					Header:        h,
					ContentLength: -1,
				}
				var resBuf bytes.Buffer
				res.Write(&resBuf) //nolint:errcheck
				_, err = nconn1.Write(resBuf.Bytes())
				require.NoError(t, err)

				nconn2, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn2.Close()

				buf2 := bufio.NewReader(nconn2)
				req2, err2 := http.ReadRequest(buf2)
				require.NoError(t, err2)

				require.Equal(t, &http.Request{
					Method:     http.MethodPost,
					Proto:      "HTTP/1.1",
					ProtoMajor: 1,
					ProtoMinor: 1,
					URL: &url.URL{
						Path: "/teststream",
					},
					Host:       "localhost:8554",
					RequestURI: "/teststream",
					Header: http.Header{
						"Content-Type":    []string{"application/x-rtsp-tunnelled"},
						"Content-Length":  []string{"30000"},
						"X-Sessioncookie": req2.Header["X-Sessioncookie"],
					},
					ContentLength: 30000,
					Body:          req2.Body,
				}, req2)

				require.Equal(t, req1.Header.Get("X-Sessioncookie"), req2.Header.Get("X-Sessioncookie"))

				conn := conn.NewConn(bufio.NewReader(base64streamreader.New(buf2)), nconn1)

				req, err2 := conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Options, req.Method)

				h = http.Header{}
				h.Set("Cache-Control", "no-cache")
				h.Set("Connection", "close")
				h.Set("Content-Type", "application/x-rtsp-tunnelled")
				h.Set("Pragma", "no-cache")
				res = http.Response{
					StatusCode:    http.StatusOK,
					ProtoMajor:    1,
					ProtoMinor:    req1.ProtoMinor,
					Header:        h,
					ContentLength: -1,
				}
				resBuf.Reset()
				res.Write(&resBuf) //nolint:errcheck
				_, err2 = nconn2.Write(resBuf.Bytes())
				require.NoError(t, err2)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Public": base.HeaderValue{strings.Join([]string{
							string(base.Describe),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Describe, req.Method)
				require.Equal(t, mustParseURL(scheme+"://localhost:8554/teststream"), req.URL)

				medias := []*description.Media{testH264Media}

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Content-Type": base.HeaderValue{"application/sdp; charset=utf-8"},
						"Content-Base": base.HeaderValue{"/relative-content-base"},
					},
					Body: mediasToSDP(medias),
				})
				require.NoError(t, err2)
			}()

			u, err := base.ParseURL(scheme + "://localhost:8554/teststream")
			require.NoError(t, err)

			c := gortsplib.Client{
				Scheme:      u.Scheme,
				Host:        u.Host,
				Tunnel:      gortsplib.TunnelHTTP,
				ReadTimeout: time.Second,
				TLSConfig: &tls.Config{
					InsecureSkipVerify: true,
				},
			}

			err = c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, res, err := c.Describe(u)
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)
		})
	}
}

func readClientTunnelHTTPHeader(t *testing.T, c net.Conn) string {
	t.Helper()

	var buf []byte
	b := make([]byte, 1)
	for !strings.HasSuffix(string(buf), "\r\n\r\n") {
		_, err := c.Read(b)
		require.NoError(t, err)
		buf = append(buf, b[0])
	}
	return string(buf)
}

func TestClientTunnelHTTPRequestURL(t *testing.T) {
	for _, ca := range []struct {
		name           string
		nilURL         bool
		path           string
		expectedTarget string
	}{
		{"nil url", true, "", "/"},
		{"empty path", false, "", "/"},
		{"path with query", false, "/teststream?param=value", "/teststream?param=value"},
		{"leading double slash", false, "//teststream", "//teststream"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			defer l.Close()

			serverDone := make(chan struct{})
			defer func() { <-serverDone }()

			go func() {
				defer close(serverDone)

				nconn, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn.Close()

				req, err2 := http.ReadRequest(bufio.NewReader(nconn))
				require.NoError(t, err2)
				require.Equal(t, ca.expectedTarget, req.RequestURI)
			}()

			var u *base.URL
			if !ca.nilURL {
				u = mustParseURL("rtsp://" + l.Addr().String() + ca.path)
			}

			c := gortsplib.Client{
				Scheme: "rtsp",
				Host:   l.Addr().String(),
				Tunnel: gortsplib.TunnelHTTP,
			}

			err = c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, err = c.Options(u)
			require.Error(t, err)
		})
	}
}

func TestClientTunnelHTTPSessionCookieLowercase(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn1, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn1.Close()

		// LIVE555 accepts the session cookie only in lowercase.
		require.Contains(t, readClientTunnelHTTPHeader(t, nconn1), "\r\nx-sessioncookie: ")

		_, err2 = nconn1.Write([]byte("HTTP/1.1 200 OK\r\n" +
			"Content-Type: application/x-rtsp-tunnelled\r\n\r\n"))
		require.NoError(t, err2)

		nconn2, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn2.Close()

		require.Contains(t, readClientTunnelHTTPHeader(t, nconn2), "\r\nx-sessioncookie: ")
	}()

	c := gortsplib.Client{
		Scheme: "rtsp",
		Host:   l.Addr().String(),
		Tunnel: gortsplib.TunnelHTTP,
	}

	err = c.Start()
	require.NoError(t, err)
	defer c.Close()

	_, err = c.Options(mustParseURL("rtsp://" + l.Addr().String() + "/teststream"))
	require.Error(t, err)
}

func TestClientTunnelHTTPPathQuery(t *testing.T) {
	for _, ca := range []string{"http", "https"} {
		t.Run(ca, func(t *testing.T) {
			var l net.Listener
			var err error

			if ca == "http" {
				l, err = net.Listen("tcp", "localhost:8554")
				require.NoError(t, err)
				defer l.Close()
			} else {
				var cert tls.Certificate
				cert, err = tls.X509KeyPair(serverCert, serverKey)
				require.NoError(t, err)

				l, err = tls.Listen("tcp", "localhost:8554", &tls.Config{Certificates: []tls.Certificate{cert}})
				require.NoError(t, err)
				defer l.Close()
			}

			var scheme string
			if ca == "http" {
				scheme = "rtsp"
			} else {
				scheme = "rtsps"
			}

			serverDone := make(chan struct{})
			defer func() { <-serverDone }()

			go func() {
				defer close(serverDone)

				nconn1, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn1.Close()

				buf1 := bufio.NewReader(nconn1)
				req1, err2 := http.ReadRequest(buf1)
				require.NoError(t, err2)

				require.Equal(t, &http.Request{
					Method:     http.MethodGet,
					Proto:      "HTTP/1.1",
					ProtoMajor: 1,
					ProtoMinor: 1,
					URL: &url.URL{
						Path:     "/teststream",
						RawQuery: "param=value",
					},
					Host:       "localhost:8554",
					RequestURI: "/teststream?param=value",
					Header: http.Header{
						"Accept":          []string{"application/x-rtsp-tunnelled"},
						"X-Sessioncookie": req1.Header["X-Sessioncookie"],
					},
					Body: req1.Body,
				}, req1)

				require.NotEmpty(t, req1.Header.Get("X-Sessioncookie"))

				h := http.Header{}
				h.Set("Cache-Control", "no-cache")
				h.Set("Connection", "close")
				h.Set("Content-Type", "application/x-rtsp-tunnelled")
				h.Set("Pragma", "no-cache")
				res := http.Response{
					StatusCode:    http.StatusOK,
					ProtoMajor:    1,
					ProtoMinor:    req1.ProtoMinor,
					Header:        h,
					ContentLength: -1,
				}
				var resBuf bytes.Buffer
				res.Write(&resBuf) //nolint:errcheck
				_, err = nconn1.Write(resBuf.Bytes())
				require.NoError(t, err)

				nconn2, err2 := l.Accept()
				require.NoError(t, err2)
				defer nconn2.Close()

				buf2 := bufio.NewReader(nconn2)
				req2, err2 := http.ReadRequest(buf2)
				require.NoError(t, err2)

				require.Equal(t, &http.Request{
					Method:     http.MethodPost,
					Proto:      "HTTP/1.1",
					ProtoMajor: 1,
					ProtoMinor: 1,
					URL: &url.URL{
						Path:     "/teststream",
						RawQuery: "param=value",
					},
					Host:       "localhost:8554",
					RequestURI: "/teststream?param=value",
					Header: http.Header{
						"Content-Type":    []string{"application/x-rtsp-tunnelled"},
						"Content-Length":  []string{"30000"},
						"X-Sessioncookie": req2.Header["X-Sessioncookie"],
					},
					ContentLength: 30000,
					Body:          req2.Body,
				}, req2)

				require.Equal(t, req1.Header.Get("X-Sessioncookie"), req2.Header.Get("X-Sessioncookie"))

				h = http.Header{}
				h.Set("Cache-Control", "no-cache")
				h.Set("Connection", "close")
				h.Set("Content-Type", "application/x-rtsp-tunnelled")
				h.Set("Pragma", "no-cache")
				res = http.Response{
					StatusCode:    http.StatusOK,
					ProtoMajor:    1,
					ProtoMinor:    req1.ProtoMinor,
					Header:        h,
					ContentLength: -1,
				}
				resBuf = bytes.Buffer{}
				res.Write(&resBuf) //nolint:errcheck
				_, err = nconn2.Write(resBuf.Bytes())
				require.NoError(t, err)

				conn := conn.NewConn(bufio.NewReader(base64streamreader.New(buf2)), nconn1)

				req, err2 := conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Options, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Public": base.HeaderValue{strings.Join([]string{
							string(base.Describe),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Describe, req.Method)
				require.Equal(t, mustParseURL(scheme+"://localhost:8554/teststream?param=value"), req.URL)

				medias := []*description.Media{testH264Media}

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Content-Type": base.HeaderValue{"application/sdp; charset=utf-8"},
						"Content-Base": base.HeaderValue{"/relative-content-base"},
					},
					Body: mediasToSDP(medias),
				})
				require.NoError(t, err2)
			}()

			u, err := base.ParseURL(scheme + "://localhost:8554/teststream?param=value")
			require.NoError(t, err)

			c := gortsplib.Client{
				Scheme: u.Scheme,
				Host:   u.Host,
				Tunnel: gortsplib.TunnelHTTP,
				TLSConfig: &tls.Config{
					InsecureSkipVerify: true,
				},
			}

			err = c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, res, err := c.Describe(u)
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)
		})
	}
}

type clientTestFailingConn struct {
	net.Conn
}

func (c *clientTestFailingConn) Write([]byte) (int, error) {
	return 0, fmt.Errorf("write failed")
}

func TestClientTunnelHTTPWriteError(t *testing.T) {
	for _, ca := range []string{"get", "post"} {
		t.Run(ca, func(t *testing.T) {
			dials := 0

			c := gortsplib.Client{
				Scheme: "rtsp",
				Host:   "localhost:8554",
				Tunnel: gortsplib.TunnelHTTP,
				DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
					dials++
					clientConn, serverConn := net.Pipe()

					if ca == "get" || dials == 2 {
						serverConn.Close()
						return &clientTestFailingConn{Conn: clientConn}, nil
					}

					go func() {
						defer serverConn.Close()
						_, err := http.ReadRequest(bufio.NewReader(serverConn))
						if err == nil {
							serverConn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")) //nolint:errcheck
						}
					}()

					return clientConn, nil
				},
			}

			err := c.Start()
			require.NoError(t, err)
			defer c.Close()

			u, err := base.ParseURL("rtsp://localhost:8554/teststream")
			require.NoError(t, err)

			_, err = c.Options(u)
			require.ErrorContains(t, err, "write failed")
		})
	}
}

var testWebSocketUpgrader = websocket.Upgrader{
	CheckOrigin: func(_ *http.Request) bool {
		return true
	},
}

func TestClientTunnelWebSocket(t *testing.T) {
	for _, ca := range []string{"ws", "wss"} {
		t.Run(ca, func(t *testing.T) {
			var scheme string
			if ca == "ws" {
				scheme = "rtsp"
			} else {
				scheme = "rtsps"
			}

			s := &http.Server{
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					require.Equal(t, r.Header.Get("Sec-WebSocket-Protocol"), "rtsp.onvif.org")
					require.Equal(t, "/teststream", r.URL.Path)
					require.Equal(t, "param=value", r.URL.RawQuery)
					require.Equal(t, "custom-value", r.Header.Get("X-Custom"))

					wconn, err := testWebSocketUpgrader.Upgrade(w, r, nil)
					require.NoError(t, err)
					defer wconn.Close() //nolint:errcheck

					rw := &wsreadwriter.ReadWriter{Conn: wconn}
					conn := conn.NewConn(bufio.NewReader(rw), rw)

					req, err2 := conn.ReadRequest()
					require.NoError(t, err2)
					require.Equal(t, base.Options, req.Method)

					err2 = conn.WriteResponse(&base.Response{
						StatusCode: base.StatusOK,
						Header: base.Header{
							"Public": base.HeaderValue{strings.Join([]string{
								string(base.Describe),
							}, ", ")},
						},
					})
					require.NoError(t, err2)

					req, err2 = conn.ReadRequest()
					require.NoError(t, err2)
					require.Equal(t, base.Describe, req.Method)
					require.Equal(t, mustParseURL(scheme+"://localhost:8554/teststream?param=value"), req.URL)

					medias := []*description.Media{testH264Media}

					err2 = conn.WriteResponse(&base.Response{
						StatusCode: base.StatusOK,
						Header: base.Header{
							"Content-Type": base.HeaderValue{"application/sdp; charset=utf-8"},
							"Content-Base": base.HeaderValue{"/relative-content-base"},
						},
						Body: mediasToSDP(medias),
					})
					require.NoError(t, err2)
				}),
			}

			var ln net.Listener

			if ca == "ws" {
				var err error
				ln, err = net.Listen("tcp", "localhost:8554")
				require.NoError(t, err)
			} else {
				cert, err := tls.X509KeyPair(serverCert, serverKey)
				require.NoError(t, err)

				ln, err = tls.Listen("tcp", "localhost:8554", &tls.Config{
					Certificates: []tls.Certificate{cert},
					VerifyConnection: func(cs tls.ConnectionState) error {
						// check that SNI is correctly filled by client
						require.Equal(t, "localhost", cs.ServerName)
						return nil
					},
				})
				require.NoError(t, err)
				defer ln.Close()
			}

			go s.Serve(ln)
			defer s.Shutdown(context.Background())

			u, err := base.ParseURL(scheme + "://localhost:8554/teststream?param=value")
			require.NoError(t, err)

			c := gortsplib.Client{
				Scheme: u.Scheme,
				Host:   u.Host,
				Tunnel: gortsplib.TunnelWebSocket,
				OnHTTPRequest: func(req *http.Request) {
					req.Header.Set("X-Custom", "custom-value")
				},
				TLSConfig: &tls.Config{
					InsecureSkipVerify: true,
				},
			}

			err = c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, res, err := c.Describe(u)
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)
		})
	}
}

type udpListenerTestPacketConn struct {
	*net.UDPConn
	fail             atomic.Bool
	syscallConnCalls atomic.Int32
	syscallConnErr   error
}

func (pc *udpListenerTestPacketConn) SyscallConn() (syscall.RawConn, error) {
	pc.syscallConnCalls.Add(1)
	if pc.syscallConnErr != nil {
		return nil, pc.syscallConnErr
	}
	return pc.UDPConn.SyscallConn()
}

func (pc *udpListenerTestPacketConn) ReadFrom(buf []byte) (int, net.Addr, error) {
	n, addr, err := pc.UDPConn.ReadFrom(buf)
	if err != nil && pc.fail.Load() {
		return n, addr, errors.New("UDP read failed")
	}
	return n, addr, err
}

func TestClientMissingHostname(t *testing.T) {
	for _, ca := range []struct {
		name string
		host string
	}{
		{"empty host", ""},
		{"port only", ":8554"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			u, err := base.ParseURL("rtsp://localhost:8554/stream")
			require.NoError(t, err)

			c := &gortsplib.Client{
				Scheme: u.Scheme,
				Host:   ca.host,
			}

			err = c.Start()
			require.NoError(t, err)
			defer c.Close()

			_, err = c.Options(u)
			require.EqualError(t, err, "missing hostname")
		})
	}
}
