package gortsplib_test //nolint:revive

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/internal/wsreadwriter"
	"github.com/bluenviron/gortsplib/v5/pkg/auth"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/conn"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/headers"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
	"github.com/bluenviron/gortsplib/v5/pkg/sdpunmarshaler"
)

var serverCert = []byte(`-----BEGIN CERTIFICATE-----
MIIDkzCCAnugAwIBAgIUHFnymlrkEnz3ThpFvSrqybBepn4wDQYJKoZIhvcNAQEL
BQAwWTELMAkGA1UEBhMCQVUxEzARBgNVBAgMClNvbWUtU3RhdGUxITAfBgNVBAoM
GEludGVybmV0IFdpZGdpdHMgUHR5IEx0ZDESMBAGA1UEAwwJbG9jYWxob3N0MB4X
DTIxMTIwMzIxNDg0MFoXDTMxMTIwMTIxNDg0MFowWTELMAkGA1UEBhMCQVUxEzAR
BgNVBAgMClNvbWUtU3RhdGUxITAfBgNVBAoMGEludGVybmV0IFdpZGdpdHMgUHR5
IEx0ZDESMBAGA1UEAwwJbG9jYWxob3N0MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8A
MIIBCgKCAQEAv8h21YDIAYNzewrfQqQTlODJjuUZKxMCO7z1wIapem5I+1I8n+vD
v8qvuyZk1m9CKQPfXxhJz0TT5kECoUY0KaDtykSzfaUK34F9J1d5snDkaOtN48W+
8l39Wtcvc5JW17jNwabppAkHHYAMQryO8urKLWKbZmLhYCJdYgNqb8ciWPsnYNA0
zcnKML9zQphh7dxPq1wCsy/c/XZUzxTLAe8hsCKuqpESEX3MMJA9gOLmiOF0JgpT
9h6eqvJU8IK0QMIv3tekJWSBvTLyz4ghENs10sMKKNqR6NWt2SsOloeBkOhIDLOk
byLaPEvugrQsga99uhANRpXp+CHnVeAH8QIDAQABo1MwUTAdBgNVHQ4EFgQUwyEH
cMynEoy1/TnbIhgpEAs038gwHwYDVR0jBBgwFoAUwyEHcMynEoy1/TnbIhgpEAs0
38gwDwYDVR0TAQH/BAUwAwEB/zANBgkqhkiG9w0BAQsFAAOCAQEAiV56KhDoUVzW
qV1X0QbfLaifimsN3Na3lUgmjcgyUe8rHj09pXuAD/AcQw/zwKzZ6dPtizBeNLN8
jV1dbJmR7DE3MDlndgMKTOKFsqzHjG9UTXkBGFUEM1shn2GE8XcvDF0AzKU82YjP
B0KswA1NoYTNP2PW4IhZRzv2M+fnmkvc8DSEZ+dxEMg3aJfe/WLPvYjDpFXLvuxl
YnerRQ04hFysh5eogPFpB4KyyPs6jGnQFmZCbFyk9pjKRbDPJc6FkDglkzTB6j3Q
TSfgNJswOiap13vQQKf5Vu7LTuyO4Wjfjr74QNqMLLNIgcC7n2jfQj1g5Xa0bnF5
G4tLrCLUUw==
-----END CERTIFICATE-----
`)

var serverKey = []byte(`-----BEGIN PRIVATE KEY-----
MIIEvwIBADANBgkqhkiG9w0BAQEFAASCBKkwggSlAgEAAoIBAQC/yHbVgMgBg3N7
Ct9CpBOU4MmO5RkrEwI7vPXAhql6bkj7Ujyf68O/yq+7JmTWb0IpA99fGEnPRNPm
QQKhRjQpoO3KRLN9pQrfgX0nV3mycORo603jxb7yXf1a1y9zklbXuM3BpumkCQcd
gAxCvI7y6sotYptmYuFgIl1iA2pvxyJY+ydg0DTNycowv3NCmGHt3E+rXAKzL9z9
dlTPFMsB7yGwIq6qkRIRfcwwkD2A4uaI4XQmClP2Hp6q8lTwgrRAwi/e16QlZIG9
MvLPiCEQ2zXSwwoo2pHo1a3ZKw6Wh4GQ6EgMs6RvIto8S+6CtCyBr326EA1Glen4
IedV4AfxAgMBAAECggEAOqcJSNSA1o2oJKo3i374iiCRJAWGw/ilRzXMBtxoOow9
/7av2czV6fMH+XmNf1M5bafEiaW49Q28rH+XWVFKJK0V7DVEm5l9EMveRcjn7B3A
jSHhiVZxxlfeYwjKd1L7AjB/pMjyTXuBVJFTrplSMpKB0I2GrzJwcOExpAcdZx98
K0s5pauJH9bE0kI3p585SGQaIjrz0LvAmf6cQ5HhKfahJdWNnKZ/S4Kdqe+JCgyd
NawREHhf3tU01Cd3DOgXn4+5V/Ts6XtqY1RuSvonNv3nyeiOpX8C4cHKD5u2sNOC
3J4xWrrs0W3e8IATgAys56teKbEufHTUx52wNhAbzQKBgQD56W0tPCuaKrsjxsvE
dNHdm/9aQrN1jCJxUcGaxCIioXSyDvpSKcgxQbEqHXRTtJt5/Kadz9omq4vFTVtl
5Gf+3Lrf3ZT82SvYHtlIMdBZLlKwk6MolEa0KGAuJBNJVRIOkm5YjV/3bJebeTIb
WrLEyNCOXFAh3KVzBPU8nJ1aTwKBgQDEdISg3UsSOLBa0BfoJ5FlqGepZSufYgqh
xAJn8EbopnlzfmHBZAhE2+Igh0xcHhQqHThc3OuLtAkWu6fUSLiSA+XjU9TWPpA1
C/325rhT23fxzYIlYFegR9BToxYhv14ufkcTXRfHRAhffk7K5A2nlJfldDZRmUh2
5KIjXQ0pvwKBgQCa7S6VgFu3cw4Ym8DuxUzlCTRADGGcWYdwoLJY84YF2fmx+L8N
+ID2qDbgWOooiipocUwJQTWIC4jWg6JJhFNEGCpxZbhbF3aqwFULAHadEq6IcL4R
Bfre7LjTYeHi8C4FgpmNo/b+N/+0jmmVs6BnheZkmq3CkDqxFz3AmYai2QKBgQC1
kzAmcoJ5U/YD6YO/Khsjx3QQSBb6mCZVf5HtuVIApCVqzuvRUACojEbDY+n61j4y
8pDum64FkKA557Xl6lTVeE7ZPtlgL7EfpnbT5kmGEDobPqPEofg7h0SQmRLSnEqT
VFmjFw7sOQA4Ksjuk7vfIOMHy9KMts0YPpdxcgbBhwKBgQCP8MeRPuhZ26/oIESr
I8ArLEaPebYmLXCT2ZTudGztoyYFxinRGHA4PdamSOKfB1li52wAaqgRA3cSqkUi
kabimVOvrOAWlnvznqXEHPNx6mbbKs08jh+uRRmrOmMrxAobpTqarL2Sdxb6afID
NkxNic7oHgsZpIkZ8HK+QjAAWA==
-----END PRIVATE KEY-----
`)

func readResponseIgnoreFrames(c *conn.Conn) (*base.Response, error) {
	for {
		what, err := c.Read()
		if err != nil {
			return nil, err
		}
		if res, ok := what.(*base.Response); ok {
			return res, nil
		}
	}
}

func writeReqReadRes(
	conn *conn.Conn,
	req base.Request,
) (*base.Response, error) {
	err := conn.WriteRequest(&req)
	if err != nil {
		return nil, err
	}

	return readResponseIgnoreFrames(conn)
}

func doDescribe(t *testing.T, conn *conn.Conn, backChannels bool) *description.Session {
	t.Helper()

	header := base.Header{
		"CSeq": base.HeaderValue{"1"},
	}

	if backChannels {
		header["Require"] = base.HeaderValue{"www.onvif.org/ver20/backchannel"}
	}

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Describe,
		URL:    mustParseURL("rtsp://localhost:8554/teststream?param=value"),
		Header: header,
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	desc, err := sdpunmarshaler.Unmarshal(res.Body)
	require.NoError(t, err)

	var desc2 description.Session
	err = desc2.Unmarshal2(desc)
	require.NoError(t, err)

	desc2.BaseURL = mustParseURL(res.Header["Content-Base"][0])

	return &desc2
}

func newUDPListenerTestServer(
	t *testing.T,
	handler *testServerHandler,
) (string, []*net.UDPConn) {
	t.Helper()

	handler.onAnnounce = func(_ *gortsplib.ServerHandlerOnAnnounceCtx) (*base.Response, error) {
		return &base.Response{StatusCode: base.StatusOK}, nil
	}
	handler.onSetup = func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
		return &base.Response{StatusCode: base.StatusOK}, nil, nil
	}
	if handler.onRecord == nil {
		handler.onRecord = func(_ *gortsplib.ServerHandlerOnRecordCtx) (*base.Response, error) {
			return &base.Response{StatusCode: base.StatusOK}, nil
		}
	}

	var address string
	var sockets []*net.UDPConn
	s := &gortsplib.Server{
		RTSPAddress:    "127.0.0.1:0",
		UDPRTPAddress:  "127.0.0.1:8000",
		UDPRTCPAddress: "127.0.0.1:8001",
		Handler:        handler,
		Listen: func(network, address2 string) (net.Listener, error) {
			ln, err := net.Listen(network, address2)
			if err == nil {
				address = ln.Addr().String()
			}
			return ln, err
		},
		ListenPacket: func(network, _ string) (net.PacketConn, error) {
			pc, err := net.ListenPacket(network, "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			sockets = append(sockets, pc.(*net.UDPConn))
			return pc, nil
		},
	}
	require.NoError(t, s.Start())
	t.Cleanup(s.Close)
	return "rtsp://" + address + "/teststream", sockets
}

func TestServerUDPWriteBufferSize(t *testing.T) {
	for _, readBufferSize := range []int{0, 10000} {
		t.Run(fmt.Sprintf("readBufferSize=%d", readBufferSize), func(t *testing.T) {
			var sockets []*udpListenerTestPacketConn
			s := &gortsplib.Server{
				RTSPAddress:        "127.0.0.1:0",
				UDPRTPAddress:      "127.0.0.1:8000",
				UDPRTCPAddress:     "127.0.0.1:8001",
				UDPReadBufferSize:  readBufferSize,
				UDPWriteBufferSize: 20000,
				ListenPacket: func(network, _ string) (net.PacketConn, error) {
					pc, err := net.ListenPacket(network, "127.0.0.1:0")
					if err != nil {
						return nil, err
					}
					wrapped := &udpListenerTestPacketConn{UDPConn: pc.(*net.UDPConn)}
					sockets = append(sockets, wrapped)
					return wrapped, nil
				},
			}
			require.NoError(t, s.Start())
			defer s.Close()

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

func TestServerUDPWriteBufferSizeError(t *testing.T) {
	var socket *udpListenerTestPacketConn
	s := &gortsplib.Server{
		RTSPAddress:        "127.0.0.1:0",
		UDPRTPAddress:      "127.0.0.1:8000",
		UDPRTCPAddress:     "127.0.0.1:8001",
		UDPWriteBufferSize: 20000,
		ListenPacket: func(network, _ string) (net.PacketConn, error) {
			pc, err := net.ListenPacket(network, "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			socket = &udpListenerTestPacketConn{
				UDPConn:        pc.(*net.UDPConn),
				syscallConnErr: fmt.Errorf("test syscall error"),
			}
			return socket, nil
		},
	}
	err := s.Start()
	require.EqualError(t, err, "test syscall error")
	pc, err := net.ListenPacket("udp4", socket.LocalAddr().String())
	require.NoError(t, err)
	require.NoError(t, pc.Close())
}

func TestServerUDPOversizedPacket(t *testing.T) {
	for _, source := range []string{"known", "unknown"} {
		for _, listener := range []string{"rtp", "rtcp"} {
			t.Run(source+"/"+listener, func(t *testing.T) {
				received := make(chan struct{}, 1)
				handler := &testServerHandler{
					onRecord: func(ctx *gortsplib.ServerHandlerOnRecordCtx) (*base.Response, error) {
						ctx.Session.OnPacketRTPAny(func(_ *description.Media, _ format.Format, _ *rtp.Packet) {
							received <- struct{}{}
						})
						ctx.Session.OnPacketRTCPAny(func(_ *description.Media, _ rtcp.Packet) {
							received <- struct{}{}
						})
						return &base.Response{StatusCode: base.StatusOK}, nil
					},
				}
				address, serverSockets := newUDPListenerTestServer(t, handler)
				c, clientSockets := newUDPListenerTestClient(t, address)
				_, err := c.Record()
				require.NoError(t, err)

				index := 0
				if listener == "rtcp" {
					index = 1
				}
				var sender net.PacketConn = clientSockets[index]
				if source == "unknown" {
					sender, err = net.ListenPacket("udp4", "127.0.0.1:0")
					require.NoError(t, err)
					defer sender.Close()
				}
				_, err = sender.WriteTo(bytes.Repeat([]byte{0x01}, 4096), serverSockets[index].LocalAddr())
				require.NoError(t, err)

				var payload []byte
				if listener == "rtp" {
					payload, err = (&rtp.Packet{
						Header:  rtp.Header{Version: 2, PayloadType: 96, SequenceNumber: 1, SSRC: 123},
						Payload: []byte{0x05, 0x01},
					}).Marshal()
				} else {
					payload, err = (&rtcp.ReceiverReport{SSRC: 123}).Marshal()
				}
				require.NoError(t, err)
				_, err = clientSockets[index].WriteTo(payload, serverSockets[index].LocalAddr())
				require.NoError(t, err)

				select {
				case <-received:
				case <-time.After(3 * time.Second):
					t.Fatal("UDP listener stopped after an oversized packet")
				}
			})
		}
	}
}

type testServerHandler struct {
	onConnOpen     func(*gortsplib.ServerHandlerOnConnOpenCtx)
	onConnClose    func(*gortsplib.ServerHandlerOnConnCloseCtx)
	onSessionOpen  func(*gortsplib.ServerHandlerOnSessionOpenCtx)
	onSessionClose func(*gortsplib.ServerHandlerOnSessionCloseCtx)
	onDescribe     func(*gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error)
	onAnnounce     func(*gortsplib.ServerHandlerOnAnnounceCtx) (*base.Response, error)
	onSetup        func(*gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error)
	onPlay         func(*gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error)
	onRecord       func(*gortsplib.ServerHandlerOnRecordCtx) (*base.Response, error)
	onPause        func(*gortsplib.ServerHandlerOnPauseCtx) (*base.Response, error)
	onSetParameter func(*gortsplib.ServerHandlerOnSetParameterCtx) (*base.Response, error)
	onGetParameter func(*gortsplib.ServerHandlerOnGetParameterCtx) (*base.Response, error)
	onPacketsLost  func(*gortsplib.ServerHandlerOnPacketsLostCtx)
	onDecodeError  func(*gortsplib.ServerHandlerOnDecodeErrorCtx)
}

func (sh *testServerHandler) OnConnOpen(ctx *gortsplib.ServerHandlerOnConnOpenCtx) {
	if sh.onConnOpen != nil {
		sh.onConnOpen(ctx)
	}
}

func (sh *testServerHandler) OnConnClose(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
	if sh.onConnClose != nil {
		sh.onConnClose(ctx)
	}
}

func (sh *testServerHandler) OnSessionOpen(ctx *gortsplib.ServerHandlerOnSessionOpenCtx) {
	if sh.onSessionOpen != nil {
		sh.onSessionOpen(ctx)
	}
}

func (sh *testServerHandler) OnSessionClose(ctx *gortsplib.ServerHandlerOnSessionCloseCtx) {
	if sh.onSessionClose != nil {
		sh.onSessionClose(ctx)
	}
}

func (sh *testServerHandler) OnDescribe(
	ctx *gortsplib.ServerHandlerOnDescribeCtx,
) (*base.Response, *gortsplib.ServerStream, error) {
	if sh.onDescribe != nil {
		return sh.onDescribe(ctx)
	}
	return nil, nil, fmt.Errorf("unimplemented")
}

func (sh *testServerHandler) OnAnnounce(ctx *gortsplib.ServerHandlerOnAnnounceCtx) (*base.Response, error) {
	if sh.onAnnounce != nil {
		return sh.onAnnounce(ctx)
	}
	return nil, fmt.Errorf("unimplemented")
}

func (sh *testServerHandler) OnSetup(
	ctx *gortsplib.ServerHandlerOnSetupCtx,
) (*base.Response, *gortsplib.ServerStream, error) {
	if sh.onSetup != nil {
		return sh.onSetup(ctx)
	}
	return nil, nil, fmt.Errorf("unimplemented")
}

func (sh *testServerHandler) OnPlay(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	if sh.onPlay != nil {
		return sh.onPlay(ctx)
	}
	return nil, fmt.Errorf("unimplemented")
}

func (sh *testServerHandler) OnRecord(ctx *gortsplib.ServerHandlerOnRecordCtx) (*base.Response, error) {
	if sh.onRecord != nil {
		return sh.onRecord(ctx)
	}
	return nil, fmt.Errorf("unimplemented")
}

func (sh *testServerHandler) OnPause(ctx *gortsplib.ServerHandlerOnPauseCtx) (*base.Response, error) {
	if sh.onPause != nil {
		return sh.onPause(ctx)
	}
	return nil, fmt.Errorf("unimplemented")
}

func (sh *testServerHandler) OnSetParameter(ctx *gortsplib.ServerHandlerOnSetParameterCtx) (*base.Response, error) {
	if sh.onSetParameter != nil {
		return sh.onSetParameter(ctx)
	}
	return nil, fmt.Errorf("unimplemented")
}

func (sh *testServerHandler) OnGetParameter(ctx *gortsplib.ServerHandlerOnGetParameterCtx) (*base.Response, error) {
	if sh.onGetParameter != nil {
		return sh.onGetParameter(ctx)
	}
	return nil, fmt.Errorf("unimplemented")
}

func (sh *testServerHandler) OnPacketsLost(ctx *gortsplib.ServerHandlerOnPacketsLostCtx) {
	if sh.onPacketsLost != nil {
		sh.onPacketsLost(ctx)
	}
}

func (sh *testServerHandler) OnDecodeError(ctx *gortsplib.ServerHandlerOnDecodeErrorCtx) {
	if sh.onDecodeError != nil {
		sh.onDecodeError(ctx)
	}
}

func TestServerClose(t *testing.T) {
	s := &gortsplib.Server{
		Handler:     &testServerHandler{},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	s.Close()
	s.Close()
}

func TestServerNetListener(t *testing.T) {
	s := &gortsplib.Server{
		Handler:     &testServerHandler{},
		RTSPAddress: "127.0.0.1:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	ln := s.NetListener()
	require.Equal(t, "127.0.0.1:8554", ln.Addr().String())
}

func TestServerErrorInvalidUDPPorts(t *testing.T) {
	t.Run("non consecutive", func(t *testing.T) {
		s := &gortsplib.Server{
			UDPRTPAddress:  "127.0.0.1:8006",
			UDPRTCPAddress: "127.0.0.1:8009",
			RTSPAddress:    "localhost:8554",
		}
		err := s.Start()
		require.Error(t, err)
	})

	t.Run("non even", func(t *testing.T) {
		s := &gortsplib.Server{
			UDPRTPAddress:  "127.0.0.1:8003",
			UDPRTCPAddress: "127.0.0.1:8004",
			RTSPAddress:    "localhost:8554",
		}
		err := s.Start()
		require.Error(t, err)
	})
}

func TestServerErrorInvalidMulticastRange(t *testing.T) {
	for _, address := range []string{"192.0.2.0/24", "224.0.0.0/3", "2001:db8::/64", "ff02::/7"} {
		t.Run(address, func(t *testing.T) {
			s := &gortsplib.Server{
				RTSPAddress:       "127.0.0.1:0",
				MulticastIPRange:  address,
				MulticastRTPPort:  8000,
				MulticastRTCPPort: 8001,
			}
			require.EqualError(t, s.Start(), "MulticastIPRange must contain only multicast addresses")
		})
	}
}

func TestServerMulticastRangeScope(t *testing.T) {
	for _, ca := range []struct {
		prefix string
		valid  bool
	}{
		{"224.1.0.0/16", true},
		{"ff15::/16", true},
		{"ff15::/64", true},
		{"ff15::676f:7274:7301/128", true},
		{"ff15::/15", false},
		{"ff11::/64", false},
		{"ff12::/64", false},
		{"ff05::/64", false},
		{"ff18::/64", false},
	} {
		t.Run(ca.prefix, func(t *testing.T) {
			s := &gortsplib.Server{
				RTSPAddress:       "127.0.0.1:0",
				MulticastIPRange:  ca.prefix,
				MulticastRTPPort:  8000,
				MulticastRTCPPort: 8001,
			}
			err := s.Start()
			if err == nil {
				t.Cleanup(s.Close)
			}
			if ca.valid {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, "MulticastIPRange must be within ff15::/16 for IPv6")
			}
		})
	}
}

func TestServerConnClose(t *testing.T) {
	nconnClosed := make(chan struct{})

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onConnOpen: func(ctx *gortsplib.ServerHandlerOnConnOpenCtx) {
				ctx.Conn.Close()
				ctx.Conn.Close()
			},
			onConnClose: func(_ *gortsplib.ServerHandlerOnConnCloseCtx) {
				close(nconnClosed)
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	<-nconnClosed

	_, err = writeReqReadRes(conn, base.Request{
		Method: base.Options,
		URL:    mustParseURL("rtsp://localhost:8554/"),
		Header: base.Header{
			"CSeq": base.HeaderValue{"1"},
		},
	})
	require.Error(t, err)
}

func TestServerCSeq(t *testing.T) {
	s := &gortsplib.Server{
		RTSPAddress: "localhost:8554",
	}
	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Options,
		URL:    mustParseURL("rtsp://localhost:8554/"),
		Header: base.Header{
			"CSeq": base.HeaderValue{"5"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	require.Equal(t, base.HeaderValue{"5"}, res.Header["CSeq"])
}

func TestServerErrorCSeqMissing(t *testing.T) {
	nconnClosed := make(chan struct{})

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onConnClose: func(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
				require.EqualError(t, ctx.Error, "CSeq is missing")
				close(nconnClosed)
			},
		},
		RTSPAddress: "localhost:8554",
	}
	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Options,
		URL:    mustParseURL("rtsp://localhost:8554/"),
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusBadRequest, res.StatusCode)

	<-nconnClosed
}

func TestServerErrorNilURL(t *testing.T) {
	nconnClosed := make(chan struct{})

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onConnClose: func(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
				require.EqualError(t, ctx.Error, "invalid path")
				close(nconnClosed)
			},
		},
		RTSPAddress: "localhost:8554",
	}
	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Describe,
		URL:    nil,
		Header: base.Header{
			"CSeq": base.HeaderValue{"1"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusBadRequest, res.StatusCode)

	<-nconnClosed
}

func TestServerDescribeNonNilBody(t *testing.T) {
	sdpBody := []byte("foo-sdp")

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
					Body:       sdpBody,
				}, nil, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}
	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Describe,
		URL:    mustParseURL("rtsp://localhost:8554/"),
		Header: base.Header{
			"CSeq": base.HeaderValue{"1"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)
	require.Equal(t, sdpBody, res.Body)
}

func TestServerDescribeMediaAttributes(t *testing.T) {
	medi1 := &description.Media{
		Type:     description.MediaTypeVideo,
		ID:       "video1",
		Language: "en",
		Formats:  testH264Media.Formats,
	}

	medi2 := &description.Media{
		Type:     description.MediaTypeAudio,
		ID:       "audio1",
		Language: "it",
		Formats:  []format.Format{&format.G711{MULaw: true}},
	}

	medi3 := &description.Media{
		Type:    description.MediaTypeAudio,
		ID:      "audio2",
		Formats: []format.Format{&format.G711{MULaw: false}},
	}

	var stream *gortsplib.ServerStream

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}
	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc:   &description.Session{Medias: []*description.Media{medi1, medi2, medi3}},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	desc := doDescribe(t, conn, false)

	require.Len(t, desc.Medias, 3)
	require.Equal(t, "video1", desc.Medias[0].ID)
	require.Equal(t, "en", desc.Medias[0].Language)
	require.Equal(t, "audio1", desc.Medias[1].ID)
	require.Equal(t, "it", desc.Medias[1].Language)
	require.Equal(t, "audio2", desc.Medias[2].ID)
	require.Equal(t, "", desc.Medias[2].Language)
}

type testServerErrMethodNotImplemented struct {
	stream *gortsplib.ServerStream
}

func (s *testServerErrMethodNotImplemented) OnDescribe(
	_ *gortsplib.ServerHandlerOnDescribeCtx,
) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{
		StatusCode: base.StatusOK,
	}, s.stream, nil
}

func (s *testServerErrMethodNotImplemented) OnSetup(
	_ *gortsplib.ServerHandlerOnSetupCtx,
) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{
		StatusCode: base.StatusOK,
	}, s.stream, nil
}

func TestServerErrorMethodNotImplemented(t *testing.T) {
	for _, ca := range []string{"outside session", "inside session"} {
		t.Run(ca, func(t *testing.T) {
			h := &testServerErrMethodNotImplemented{}

			s := &gortsplib.Server{
				Handler:     h,
				RTSPAddress: "localhost:8554",
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			stream := &gortsplib.ServerStream{
				Server: s,
				Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
			}
			err = stream.Initialize()
			require.NoError(t, err)
			defer stream.Close()

			h.stream = stream

			nconn, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			desc := doDescribe(t, conn, false)

			var session string

			if ca == "inside session" {
				inTH := &headers.Transport{
					Protocol:       headers.TransportProtocolTCP,
					Delivery:       new(headers.TransportDeliveryUnicast),
					Mode:           new(headers.TransportModePlay),
					InterleavedIDs: &[2]int{0, 1},
				}

				res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

				session = readSession(t, res)
			}

			headers := base.Header{
				"CSeq": base.HeaderValue{"2"},
			}
			if ca == "inside session" {
				headers["Session"] = base.HeaderValue{session}
			}

			res, err := writeReqReadRes(conn, base.Request{
				Method: base.SetParameter,
				URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
				Header: headers,
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusNotImplemented, res.StatusCode)

			headers = base.Header{
				"CSeq": base.HeaderValue{"3"},
			}
			if ca == "inside session" {
				headers["Session"] = base.HeaderValue{session}
			}

			res, err = writeReqReadRes(conn, base.Request{
				Method: base.Options,
				URL:    mustParseURL("rtsp://localhost:8554/teststream/"),
				Header: headers,
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)
		})
	}
}

func TestServerErrorTCPTwoConnOneSession(t *testing.T) { //nolint:dupl
	var stream *gortsplib.ServerStream

	s := &gortsplib.Server{ //nolint:dupl
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
			onPause: func(_ *gortsplib.ServerHandlerOnPauseCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	nconn1, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn1.Close()
	conn1 := conn.NewConn(bufio.NewReader(nconn1), nconn1)

	desc1 := doDescribe(t, conn1, false)

	inTH := &headers.Transport{
		Protocol:       headers.TransportProtocolTCP,
		Delivery:       new(headers.TransportDeliveryUnicast),
		Mode:           new(headers.TransportModePlay),
		InterleavedIDs: &[2]int{0, 1},
	}

	res, _ := doSetup(t, conn1, mediaURL(t, desc1.BaseURL, desc1.Medias[0]).String(), inTH, "")

	session := readSession(t, res)

	doPlay(t, conn1, "rtsp://localhost:8554/teststream", session)

	nconn2, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn2.Close()
	conn2 := conn.NewConn(bufio.NewReader(nconn2), nconn2)

	desc2 := doDescribe(t, conn2, false)

	res, err = writeReqReadRes(conn2, base.Request{
		Method: base.Setup,
		URL:    mediaURL(t, desc2.BaseURL, desc2.Medias[0]),
		Header: base.Header{
			"CSeq": base.HeaderValue{"1"},
			"Transport": headers.Transport{
				Protocol:       headers.TransportProtocolTCP,
				Delivery:       new(headers.TransportDeliveryUnicast),
				Mode:           new(headers.TransportModePlay),
				InterleavedIDs: &[2]int{0, 1},
			}.Marshal(),
			"Session": base.HeaderValue{session},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusBadRequest, res.StatusCode)
}

func TestServerErrorTCPOneConnTwoSessions(t *testing.T) { //nolint:dupl
	var stream *gortsplib.ServerStream

	s := &gortsplib.Server{ //nolint:dupl
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
			onPause: func(_ *gortsplib.ServerHandlerOnPauseCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	desc := doDescribe(t, conn, false)

	inTH := &headers.Transport{
		Protocol:       headers.TransportProtocolTCP,
		Delivery:       new(headers.TransportDeliveryUnicast),
		Mode:           new(headers.TransportModePlay),
		InterleavedIDs: &[2]int{0, 1},
	}

	res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

	session := readSession(t, res)

	doPlay(t, conn, "rtsp://localhost:8554/teststream", session)

	res, err = writeReqReadRes(conn, base.Request{
		Method: base.Setup,
		URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
		Header: base.Header{
			"CSeq": base.HeaderValue{"3"},
			"Transport": headers.Transport{
				Protocol:       headers.TransportProtocolTCP,
				Delivery:       new(headers.TransportDeliveryUnicast),
				Mode:           new(headers.TransportModePlay),
				InterleavedIDs: &[2]int{0, 1},
			}.Marshal(),
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusBadRequest, res.StatusCode)
}

func TestServerSetupMultipleTransports(t *testing.T) {
	var stream *gortsplib.ServerStream

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	desc := doDescribe(t, conn, false)

	inTHS := headers.Transports{
		{
			Delivery:    new(headers.TransportDeliveryUnicast),
			Mode:        new(headers.TransportModePlay),
			Protocol:    headers.TransportProtocolUDP,
			ClientPorts: &[2]int{35466, 35467},
		},
		{
			Delivery:       new(headers.TransportDeliveryUnicast),
			Mode:           new(headers.TransportModePlay),
			Protocol:       headers.TransportProtocolTCP,
			InterleavedIDs: &[2]int{0, 1},
		},
	}

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Setup,
		URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
		Header: base.Header{
			"CSeq":      base.HeaderValue{"1"},
			"Transport": inTHS.Marshal(),
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	var th headers.Transport
	err = th.Unmarshal(res.Header["Transport"])
	require.NoError(t, err)
	require.Equal(t, headers.Transport{
		Delivery:       new(headers.TransportDeliveryUnicast),
		Protocol:       headers.TransportProtocolTCP,
		InterleavedIDs: &[2]int{0, 1},
		SSRC:           th.SSRC,
	}, th)
}

func TestServerGetSetParameter(t *testing.T) {
	for _, ca := range []string{"inside session", "outside session"} {
		t.Run(ca, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			var params []byte

			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, stream, nil
					},
					onSetup: func(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
						ctx.Session.SetUserData(123)
						return &base.Response{
							StatusCode: base.StatusOK,
						}, stream, nil
					},
					onSetParameter: func(ctx *gortsplib.ServerHandlerOnSetParameterCtx) (*base.Response, error) {
						if ca == "inside session" {
							require.NotNil(t, ctx.Session)
							require.Equal(t, 123, ctx.Session.UserData())
						} else {
							ctx.Conn.SetUserData(456)
						}
						params = ctx.Request.Body
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
					onGetParameter: func(ctx *gortsplib.ServerHandlerOnGetParameterCtx) (*base.Response, error) {
						if ca == "inside session" {
							require.NotNil(t, ctx.Session)
						} else {
							require.Equal(t, 456, ctx.Conn.UserData())
						}
						return &base.Response{
							StatusCode: base.StatusOK,
							Body:       params,
						}, nil
					},
				},
				RTSPAddress: "localhost:8554",
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			stream = &gortsplib.ServerStream{
				Server: s,
				Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
			}
			err = stream.Initialize()
			require.NoError(t, err)
			defer stream.Close()

			nconn, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			desc := doDescribe(t, conn, false)

			var session string

			if ca == "inside session" {
				inTH := &headers.Transport{
					Protocol:       headers.TransportProtocolTCP,
					Delivery:       new(headers.TransportDeliveryUnicast),
					Mode:           new(headers.TransportModePlay),
					InterleavedIDs: &[2]int{0, 1},
				}

				res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

				session = readSession(t, res)
			}

			headers := base.Header{
				"CSeq": base.HeaderValue{"3"},
			}
			if ca == "inside session" {
				headers["Session"] = base.HeaderValue{session}
			}

			res, err := writeReqReadRes(conn, base.Request{
				Method: base.SetParameter,
				URL:    mustParseURL("rtsp://localhost:8554/teststream"),
				Header: headers,
				Body:   []byte("param1: 123456\r\n"),
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)

			headers = base.Header{
				"CSeq": base.HeaderValue{"4"},
			}
			if ca == "inside session" {
				headers["Session"] = base.HeaderValue{session}
			}

			res, err = writeReqReadRes(conn, base.Request{
				Method: base.GetParameter,
				URL:    mustParseURL("rtsp://localhost:8554/teststream"),
				Header: headers,
				Body:   []byte("param1\r\n"),
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)
			require.Equal(t, []byte("param1: 123456\r\n"), res.Body)
		})
	}
}

func TestServerErrorInvalidSession(t *testing.T) {
	for _, method := range []base.Method{
		base.Play,
		base.Record,
		base.Pause,
		base.Teardown,
	} {
		t.Run(string(method), func(t *testing.T) {
			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
					onRecord: func(_ *gortsplib.ServerHandlerOnRecordCtx) (*base.Response, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
					onPause: func(_ *gortsplib.ServerHandlerOnPauseCtx) (*base.Response, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: "localhost:8554",
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			nconn, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			res, err := writeReqReadRes(conn, base.Request{
				Method: method,
				URL:    mustParseURL("rtsp://localhost:8554/teststream"),
				Header: base.Header{
					"CSeq":    base.HeaderValue{"1"},
					"Session": base.HeaderValue{"ABC"},
				},
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusSessionNotFound, res.StatusCode)
		})
	}
}

func TestServerAuth(t *testing.T) {
	for _, method := range []string{"all", "basic", "digest_md5", "digest_sha256"} {
		t.Run(method, func(t *testing.T) {
			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onAnnounce: func(ctx *gortsplib.ServerHandlerOnAnnounceCtx) (*base.Response, error) {
						ok := ctx.Conn.VerifyCredentials(ctx.Request, "myuser", "mypass")
						if !ok {
							return &base.Response{
								StatusCode: base.StatusUnauthorized,
							}, liberrors.ErrServerAuth{}
						}

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: "localhost:8554",
				AuthMethods: func() []auth.Method {
					switch method {
					case "basic":
						return []auth.Method{auth.MethodBasic}

					case "digest_md5":
						return []auth.Method{auth.MethodDigestMD5}

					case "digest_sha256":
						return []auth.Method{auth.MethodDigestSHA256}
					}
					return nil
				}(),
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			nconn, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			medias := []*description.Media{testH264Media}

			req := base.Request{
				Method: base.Announce,
				URL:    mustParseURL("rtsp://localhost:8554/teststream"),
				Header: base.Header{
					"CSeq":         base.HeaderValue{"1"},
					"Content-Type": base.HeaderValue{"application/sdp"},
				},
				Body: mediasToSDP(medias),
			}

			res, err := writeReqReadRes(conn, req)
			require.NoError(t, err)
			require.Equal(t, base.StatusUnauthorized, res.StatusCode)

			sender := &auth.Sender{
				WWWAuth: res.Header["WWW-Authenticate"],
				User:    "myuser",
				Pass:    "mypass",
			}
			err = sender.Initialize()
			require.NoError(t, err)

			sender.AddAuthorization(&req)
			res, err = writeReqReadRes(conn, req)
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)
		})
	}
}

func TestServerAuthFail(t *testing.T) {
	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onConnClose: func(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
				require.EqualError(t, ctx.Error, "authentication error")
			},
			onAnnounce: func(ctx *gortsplib.ServerHandlerOnAnnounceCtx) (*base.Response, error) {
				ok := ctx.Conn.VerifyCredentials(ctx.Request, "myuser2", "mypass2")
				if !ok {
					return &base.Response{
						StatusCode: http.StatusUnauthorized,
					}, liberrors.ErrServerAuth{}
				}

				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	medias := []*description.Media{testH264Media}

	req := base.Request{
		Method: base.Announce,
		URL:    mustParseURL("rtsp://localhost:8554/teststream"),
		Header: base.Header{
			"CSeq":         base.HeaderValue{"1"},
			"Content-Type": base.HeaderValue{"application/sdp"},
		},
		Body: mediasToSDP(medias),
	}

	res, err := writeReqReadRes(conn, req)
	require.NoError(t, err)
	require.Equal(t, base.StatusUnauthorized, res.StatusCode)

	sender := &auth.Sender{
		WWWAuth: res.Header["WWW-Authenticate"],
		User:    "myuser",
		Pass:    "mypass",
	}
	err = sender.Initialize()
	require.NoError(t, err)

	sender.AddAuthorization(&req)

	res, err = writeReqReadRes(conn, req)
	require.NoError(t, err)
	require.Equal(t, base.StatusUnauthorized, res.StatusCode)

	_, err = writeReqReadRes(conn, req)
	require.Error(t, err)
}

func TestServerSessionClose(t *testing.T) {
	var stream *gortsplib.ServerStream
	var session *gortsplib.ServerSession
	connClosed := make(chan struct{})

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onSessionOpen: func(ctx *gortsplib.ServerHandlerOnSessionOpenCtx) {
				session = ctx.Session
			},
			onConnClose: func(_ *gortsplib.ServerHandlerOnConnCloseCtx) {
				close(connClosed)
			},
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	desc := doDescribe(t, conn, false)

	inTH := &headers.Transport{
		Protocol:       headers.TransportProtocolTCP,
		Delivery:       new(headers.TransportDeliveryUnicast),
		Mode:           new(headers.TransportModePlay),
		InterleavedIDs: &[2]int{0, 1},
	}

	doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

	session.Close()
	session.Close()

	select {
	case <-connClosed:
	case <-time.After(2 * time.Second):
		t.Errorf("should not happen")
	}

	_, err = writeReqReadRes(conn, base.Request{
		Method: base.Options,
		URL:    mustParseURL("rtsp://localhost:8554/"),
		Header: base.Header{
			"CSeq": base.HeaderValue{"2"},
		},
	})
	require.Error(t, err)
}

func TestServerSessionAutoClose(t *testing.T) {
	for _, ca := range []string{
		"200", "400",
	} {
		t.Run(ca, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			sessionClosed := make(chan struct{})

			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onSessionClose: func(_ *gortsplib.ServerHandlerOnSessionCloseCtx) {
						close(sessionClosed)
					},
					onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, stream, nil
					},
					onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
						if ca == "200" {
							return &base.Response{
								StatusCode: base.StatusOK,
							}, stream, nil
						}

						return &base.Response{
							StatusCode: base.StatusBadRequest,
						}, nil, fmt.Errorf("error")
					},
				},
				RTSPAddress: "localhost:8554",
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			stream = &gortsplib.ServerStream{
				Server: s,
				Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
			}
			err = stream.Initialize()
			require.NoError(t, err)
			defer stream.Close()

			nconn, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			desc := doDescribe(t, conn, false)

			inTH := &headers.Transport{
				Protocol:       headers.TransportProtocolTCP,
				Delivery:       new(headers.TransportDeliveryUnicast),
				Mode:           new(headers.TransportModePlay),
				InterleavedIDs: &[2]int{0, 1},
			}

			res, err := writeReqReadRes(conn, base.Request{
				Method: base.Setup,
				URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
				Header: base.Header{
					"CSeq":      base.HeaderValue{"1"},
					"Transport": inTH.Marshal(),
				},
			})
			require.NoError(t, err)

			if ca == "200" {
				require.Equal(t, base.StatusOK, res.StatusCode)
			} else {
				require.Equal(t, base.StatusBadRequest, res.StatusCode)
			}

			nconn.Close()

			<-sessionClosed
		})
	}
}

func TestServerSessionTeardown(t *testing.T) {
	var stream *gortsplib.ServerStream

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	desc := doDescribe(t, conn, false)

	inTH := &headers.Transport{
		Protocol:       headers.TransportProtocolTCP,
		Delivery:       new(headers.TransportDeliveryUnicast),
		Mode:           new(headers.TransportModePlay),
		InterleavedIDs: &[2]int{0, 1},
	}

	res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

	session := readSession(t, res)

	doTeardown(t, conn, "rtsp://localhost:8554/", session)

	res, err = writeReqReadRes(conn, base.Request{
		Method: base.Options,
		URL:    mustParseURL("rtsp://localhost:8554/"),
		Header: base.Header{
			"CSeq": base.HeaderValue{"3"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)
}

func TestServerStreamErrorNoServer(t *testing.T) {
	s := &gortsplib.Server{}

	stream := &gortsplib.ServerStream{Server: s}
	err := stream.Initialize()
	require.Error(t, err)
}

func TestServerTunnelHTTP(t *testing.T) {
	for _, ca := range []string{"http", "https"} {
		t.Run(ca, func(t *testing.T) {
			done := make(chan struct{})
			var n atomic.Uint64

			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onConnClose: func(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
						switch n.Add(1) {
						case 1:
							require.EqualError(t, ctx.Error, "upgraded to HTTP conn")

						case 2:
							require.EqualError(t, ctx.Error, "upgraded to HTTP conn")
							close(done)
						}
					},
					onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusNotFound,
						}, nil, nil
					},
				},
				RTSPAddress: "localhost:8554",
			}

			if ca == "https" {
				cert, err := tls.X509KeyPair(serverCert, serverKey)
				require.NoError(t, err)
				s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			nconn1, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			defer nconn1.Close()

			if ca == "https" {
				nconn1 = tls.Client(nconn1, &tls.Config{InsecureSkipVerify: true})
			}

			_, err = nconn1.Write([]byte(
				"GET / HTTP/1.1\r\n" +
					"Host: localhost:8554\r\n" +
					"X-Sessioncookie: testtunid\r\n" +
					"Accept: application/x-rtsp-tunnelled\r\n" +
					"Content-Length: 30000\r\n" +
					"\r\n",
			))
			require.NoError(t, err)

			buf1 := bufio.NewReader(nconn1)
			res, err := http.ReadResponse(buf1, nil)
			require.NoError(t, err)
			res.Body.Close()

			require.Equal(t, &http.Response{
				Status:        "200 OK",
				StatusCode:    http.StatusOK,
				Proto:         "HTTP/1.1",
				ProtoMajor:    1,
				ProtoMinor:    1,
				ContentLength: -1,
				Close:         true,
				Header: http.Header{
					"Cache-Control": []string{"no-cache"},
					"Content-Type":  []string{"application/x-rtsp-tunnelled"},
					"Pragma":        []string{"no-cache"},
				},
				Body: res.Body,
			}, res)

			nconn2, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			defer nconn2.Close()

			if ca == "https" {
				nconn2 = tls.Client(nconn2, &tls.Config{InsecureSkipVerify: true})
			}

			_, err = nconn2.Write([]byte(
				"POST / HTTP/1.1\r\n" +
					"Host: localhost:8554\r\n" +
					"X-Sessioncookie: testtunid\r\n" +
					"Content-Type: application/x-rtsp-tunnelled\r\n" +
					"Content-Length: 30000\r\n" +
					"\r\n",
			))
			require.NoError(t, err)

			buf2 := bufio.NewReader(nconn2)
			res, err = http.ReadResponse(buf2, nil)
			require.NoError(t, err)
			res.Body.Close()

			require.Equal(t, &http.Response{
				Status:        "200 OK",
				StatusCode:    http.StatusOK,
				Proto:         "HTTP/1.1",
				ProtoMajor:    1,
				ProtoMinor:    1,
				ContentLength: -1,
				Close:         true,
				Header: http.Header{
					"Cache-Control": []string{"no-cache"},
					"Content-Type":  []string{"application/x-rtsp-tunnelled"},
					"Pragma":        []string{"no-cache"},
				},
				Body: res.Body,
			}, res)

			conn := conn.NewConn(bufio.NewReader(buf1), base64.NewEncoder(base64.StdEncoding, nconn2))

			rres, err := writeReqReadRes(conn, base.Request{
				Method: base.Describe,
				URL:    mustParseURL("rtsp://localhost:8554/teststream?param=value"),
				Header: base.Header{
					"CSeq": base.HeaderValue{"1"},
				},
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusNotFound, rres.StatusCode)

			<-done
		})
	}
}

type delayedWriteConn struct {
	net.Conn
}

func (c *delayedWriteConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	time.Sleep(200 * time.Millisecond)
	return n, err
}

type firstConnDelayedListener struct {
	net.Listener
	n atomic.Uint64
}

func (l *firstConnDelayedListener) Accept() (net.Conn, error) {
	nconn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if l.n.Add(1) == 1 {
		return &delayedWriteConn{Conn: nconn}, nil
	}
	return nconn, nil
}

func TestServerTunnelHTTPDelayedGET(t *testing.T) {
	s := &gortsplib.Server{
		Handler:     &testServerHandler{},
		RTSPAddress: "localhost:8554",
		Listen: func(network string, address string) (net.Listener, error) {
			ln, err := net.Listen(network, address)
			if err != nil {
				return nil, err
			}
			return &firstConnDelayedListener{Listener: ln}, nil
		},
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	u := mustParseURL("rtsp://localhost:8554/teststream")

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
		Tunnel: gortsplib.TunnelHTTP,
	}
	err = c.Start()
	require.NoError(t, err)
	defer c.Close()

	_, err = c.Options(u)
	require.NoError(t, err)
}

func TestServerReloadDesc(t *testing.T) {
	var stream *gortsplib.ServerStream

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	forma := &format.H264{
		PayloadTyp: 96,
		SPS: []byte{
			0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
			0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
			0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9,
			0x20,
		},
		PPS:               []byte{0x08},
		PacketizationMode: 1,
	}

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc: &description.Session{Medias: []*description.Media{{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{forma},
		}}},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	nconn, err := net.Dial("tcp", "localhost:8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	// first call
	desc := doDescribe(t, conn, false)
	require.Equal(t, []*description.Media{{
		Control: "trackID=0",
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{&format.H264{
			PayloadTyp: 96,
			SPS: []byte{
				0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
				0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
				0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9,
				0x20,
			},
			PPS:               []byte{0x08},
			PacketizationMode: 1,
		}},
	}}, desc.Medias)

	// change parameters
	forma.SPS = []byte{
		0x67, 0x64, 0x00, 0x0c, 0xac, 0x3b, 0x50, 0xb0,
		0x4b, 0x42, 0x00, 0x00, 0x03, 0x00, 0x02, 0x00,
		0x00, 0x03, 0x00, 0x3d, 0x08,
	}
	forma.PPS = []byte{0x08, 0x07, 0x08, 0x09}

	// without calling ReloadDesc(), new parameters should not be passed to clients
	desc = doDescribe(t, conn, false)
	require.Equal(t, []*description.Media{{
		Control: "trackID=0",
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{&format.H264{
			PayloadTyp: 96,
			SPS: []byte{
				0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
				0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
				0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9,
				0x20,
			},
			PPS:               []byte{0x08},
			PacketizationMode: 1,
		}},
	}}, desc.Medias)

	// call ReloadDesc()
	stream.ReloadDesc()

	// new parameters should be visible now
	desc = doDescribe(t, conn, false)
	require.Equal(t, []*description.Media{{
		Control: "trackID=0",
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{&format.H264{
			PayloadTyp: 96,
			SPS: []byte{
				0x67, 0x64, 0x00, 0x0c, 0xac, 0x3b, 0x50, 0xb0,
				0x4b, 0x42, 0x00, 0x00, 0x03, 0x00, 0x02, 0x00,
				0x00, 0x03, 0x00, 0x3d, 0x08,
			},
			PPS:               []byte{0x08, 0x07, 0x08, 0x09},
			PacketizationMode: 1,
		}},
	}}, desc.Medias)
}

func TestServerStreamH264PacketizationMode0TCPOK(t *testing.T) {
	s := &gortsplib.Server{
		RTSPAddress: "localhost:8554",
	}
	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	forma := &format.H264{
		PayloadTyp:        96,
		PacketizationMode: 0,
	}

	stream := &gortsplib.ServerStream{
		Server: s,
		Desc: &description.Session{Medias: []*description.Media{{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{forma},
		}}},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()
}

func TestServerStreamH264PacketizationMode0UDPReject(t *testing.T) {
	s := &gortsplib.Server{
		RTSPAddress:    "localhost:8555",
		UDPRTPAddress:  "127.0.0.1:8002",
		UDPRTCPAddress: "127.0.0.1:8003",
	}
	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	forma := &format.H264{
		PayloadTyp:        96,
		PacketizationMode: 0,
	}

	stream := &gortsplib.ServerStream{
		Server: s,
		Desc: &description.Session{Medias: []*description.Media{{
			Type:    description.MediaTypeVideo,
			Formats: []format.Format{forma},
		}}},
	}
	err = stream.Initialize()
	require.Error(t, err)
	require.EqualError(t, err, "H264 packetization-mode=0 is not supported by the server")
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func freeUDPPair(t *testing.T) (int, int) {
	t.Helper()
	for range 100 {
		l1, err := net.ListenPacket("udp", "127.0.0.1:0")
		require.NoError(t, err)
		port := l1.LocalAddr().(*net.UDPAddr).Port
		if port%2 != 0 {
			l1.Close()
			continue
		}
		l2, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port+1)))
		l1.Close()
		if err == nil {
			l2.Close()
			return port, port + 1
		}
	}
	t.Fatal("unable to find free UDP ports")
	return 0, 0
}

type udpPortsTestEnv struct {
	rtspPort int
	medias   int
}

const udpPortsOtherStreamPath = "otherstream"

func newUDPPortsTestEnv(t *testing.T, medias int) *udpPortsTestEnv {
	t.Helper()

	rtp, rtcp := freeUDPPair(t)
	env := &udpPortsTestEnv{rtspPort: freeTCPPort(t), medias: medias}

	var stream *gortsplib.ServerStream
	var otherStream *gortsplib.ServerStream

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{StatusCode: base.StatusOK}, stream, nil
			},
			onSetup: func(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				if ctx.Path == udpPortsOtherStreamPath {
					return &base.Response{StatusCode: base.StatusOK}, otherStream, nil
				}
				return &base.Response{StatusCode: base.StatusOK}, stream, nil
			},
		},
		RTSPAddress:    net.JoinHostPort("127.0.0.1", strconv.Itoa(env.rtspPort)),
		UDPRTPAddress:  net.JoinHostPort("127.0.0.1", strconv.Itoa(rtp)),
		UDPRTCPAddress: net.JoinHostPort("127.0.0.1", strconv.Itoa(rtcp)),
	}
	require.NoError(t, s.Start())
	t.Cleanup(s.Close)

	desc := &description.Session{}
	for range medias {
		desc.Medias = append(desc.Medias, &description.Media{
			Type:    description.MediaTypeAudio,
			Formats: []format.Format{&format.G711{MULaw: true}},
		})
	}

	stream = &gortsplib.ServerStream{Server: s, Desc: desc}
	require.NoError(t, stream.Initialize())
	t.Cleanup(stream.Close)

	otherStream = &gortsplib.ServerStream{Server: s, Desc: desc}
	require.NoError(t, otherStream.Initialize())
	t.Cleanup(otherStream.Close)

	return env
}

type udpPortsTestClient struct {
	nconn   net.Conn
	conn    *conn.Conn
	env     *udpPortsTestEnv
	path    string
	session string
	cseq    int
}

func (env *udpPortsTestEnv) dial(t *testing.T) *udpPortsTestClient {
	t.Helper()
	nconn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(env.rtspPort)))
	require.NoError(t, err)
	t.Cleanup(func() { nconn.Close() })
	return &udpPortsTestClient{
		nconn: nconn,
		conn:  conn.NewConn(bufio.NewReader(nconn), nconn),
		env:   env,
		path:  "teststream",
	}
}

func (c *udpPortsTestClient) setup(trackID int, rtpPort int) (*base.Response, error) {
	c.cseq++

	u, err := base.ParseURL(fmt.Sprintf("rtsp://127.0.0.1:%d/%s/trackID=%d", c.env.rtspPort, c.path, trackID))
	if err != nil {
		return nil, err
	}

	th := &headers.Transport{
		Delivery:    new(headers.TransportDeliveryUnicast),
		Mode:        new(headers.TransportModePlay),
		Protocol:    headers.TransportProtocolUDP,
		ClientPorts: &[2]int{rtpPort, rtpPort + 1},
	}

	h := base.Header{
		"CSeq":      base.HeaderValue{strconv.Itoa(c.cseq)},
		"Transport": th.Marshal(),
	}
	if c.session != "" {
		h["Session"] = base.HeaderValue{c.session}
	}

	err = c.conn.WriteRequest(&base.Request{Method: base.Setup, URL: u, Header: h})
	if err != nil {
		return nil, err
	}

	var res *base.Response
	for res == nil {
		var what any
		what, err = c.conn.Read()
		if err != nil {
			return nil, err
		}
		res, _ = what.(*base.Response)
	}

	if res.StatusCode == base.StatusOK && c.session == "" {
		var sx headers.Session
		err = sx.Unmarshal(res.Header["Session"])
		if err != nil {
			return nil, err
		}
		c.session = sx.Session
	}

	return res, nil
}

func TestServerStreamUDPPortsSameIPInitialSetup(t *testing.T) {
	env := newUDPPortsTestEnv(t, 2)

	res, err := env.dial(t).setup(0, 40000)
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	res, err = env.dial(t).setup(0, 40000)
	require.NoError(t, err)
	require.Equal(t, base.StatusBadRequest, res.StatusCode)
}

func TestServerStreamUDPPortsLaterTrackConflict(t *testing.T) {
	env := newUDPPortsTestEnv(t, 2)

	a := env.dial(t)
	res, err := a.setup(0, 40000)
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	b := env.dial(t)
	res, err = b.setup(0, 40010)
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	res, err = b.setup(1, 40000)
	require.NoError(t, err)
	require.Equal(t, base.StatusBadRequest, res.StatusCode)
}

func TestServerStreamUDPPortsDifferentStreamsConflict(t *testing.T) {
	env := newUDPPortsTestEnv(t, 1)

	res, err := env.dial(t).setup(0, 40000)
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	other := env.dial(t)
	other.path = udpPortsOtherStreamPath
	res, err = other.setup(0, 40000)
	require.NoError(t, err)
	require.Equal(t, base.StatusBadRequest, res.StatusCode)
}

func TestServerStreamUDPPortsReleasedOnClose(t *testing.T) {
	env := newUDPPortsTestEnv(t, 1)

	a := env.dial(t)
	res, err := a.setup(0, 40000)
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	a.nconn.Close()

	require.Eventually(t, func() bool {
		res2, err2 := env.dial(t).setup(0, 40000)
		return err2 == nil && res2.StatusCode == base.StatusOK
	}, 5*time.Second, 50*time.Millisecond)
}

func TestServerStreamUDPPortsConcurrentSetup(t *testing.T) {
	const (
		medias   = 32
		sessions = 12
		scanners = 6
	)

	env := newUDPPortsTestEnv(t, medias)

	clients := make([]*udpPortsTestClient, sessions)
	for i := range clients {
		clients[i] = env.dial(t)
		res, err := clients[i].setup(0, 20000+i*1000)
		require.NoError(t, err)
		require.Equal(t, base.StatusOK, res.StatusCode)
	}

	var wg sync.WaitGroup

	for i, c := range clients {
		wg.Go(func() {
			for track := 1; track < medias; track++ {
				res, err := c.setup(track, 20000+i*1000+track*2)
				if !assert.NoError(t, err) {
					return
				}
				assert.Equal(t, base.StatusOK, res.StatusCode)
			}
		})
	}

	for i := range scanners {
		wg.Go(func() {
			for j := range 20 {
				c := env.dial(t)
				res, err := c.setup(0, 45000+i*200+j*2)
				if !assert.NoError(t, err) {
					return
				}
				assert.Equal(t, base.StatusOK, res.StatusCode)
			}
		})
	}

	wg.Wait()
}

func TestServerTunnelWebSocket(t *testing.T) {
	for _, ca := range []string{"ws", "wss"} {
		t.Run(ca, func(t *testing.T) {
			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusNotFound,
						}, nil, nil
					},
				},
				RTSPAddress: "localhost:8554",
			}

			if ca == "wss" {
				cert, err := tls.X509KeyPair(serverCert, serverKey)
				require.NoError(t, err)
				s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			h := http.Header{}
			h.Set("Sec-WebSocket-Protocol", "rtsp.onvif.org")
			c, _, err := (&websocket.Dialer{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			}).Dial(ca+"://localhost:8554", h) //nolint:bodyclose
			require.NoError(t, err)
			defer c.Close() //nolint:errcheck

			rw := &wsreadwriter.ReadWriter{Conn: c}
			conn := conn.NewConn(bufio.NewReader(rw), rw)

			rres, err := writeReqReadRes(conn, base.Request{
				Method: base.Describe,
				URL:    mustParseURL("rtsp://localhost:8554/teststream?param=value"),
				Header: base.Header{
					"CSeq": base.HeaderValue{"1"},
				},
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusNotFound, rres.StatusCode)
		})
	}
}
