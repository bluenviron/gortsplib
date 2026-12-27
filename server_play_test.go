package gortsplib_test //nolint:revive

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/ipv4"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/internal/srtpcontext"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/conn"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/headers"
	"github.com/bluenviron/gortsplib/v5/pkg/mikey"
	"github.com/bluenviron/gortsplib/v5/pkg/ntp"
	"github.com/bluenviron/gortsplib/v5/pkg/sdpunmarshaler"
)

func multicastCapableIP(t *testing.T) string {
	t.Helper()
	intfs, err := net.Interfaces()
	require.NoError(t, err)

	for _, intf := range intfs {
		if (intf.Flags & net.FlagMulticast) != 0 {
			var addrs []net.Addr
			addrs, err = intf.Addrs()
			if err != nil {
				continue
			}

			for _, addr := range addrs {
				switch v := addr.(type) {
				case *net.IPNet:
					return v.IP.String()
				case *net.IPAddr:
					return v.IP.String()
				}
			}
		}
	}

	t.Errorf("unable to find a multicast IP")
	return ""
}

func multicastIPv6TestIP(t *testing.T) string {
	t.Helper()
	intfs, err := net.Interfaces()
	require.NoError(t, err)

	for _, intf := range intfs {
		if (intf.Flags & (net.FlagUp | net.FlagMulticast)) != net.FlagUp|net.FlagMulticast {
			continue
		}

		group := &net.UDPAddr{IP: net.ParseIP("ff15::676f:7274:73ff"), Zone: intf.Name}
		receiver, err2 := net.ListenMulticastUDP("udp6", &intf, group)
		if err2 != nil {
			continue
		}
		group.Port = receiver.LocalAddr().(*net.UDPAddr).Port
		sender, err2 := net.DialUDP("udp6", nil, group)
		if err2 != nil {
			require.NoError(t, receiver.Close())
			continue
		}
		ip := sender.LocalAddr().(*net.UDPAddr).IP
		require.NoError(t, sender.SetWriteDeadline(time.Now().Add(100*time.Millisecond)))
		_, writeErr := sender.Write([]byte{1})
		require.NoError(t, sender.Close())
		require.NoError(t, receiver.SetReadDeadline(time.Now().Add(100*time.Millisecond)))
		var buf [1]byte
		_, _, readErr := receiver.ReadFromUDP(buf[:])
		require.NoError(t, receiver.Close())
		if writeErr == nil && readErr == nil && ip.IsLinkLocalUnicast() {
			return ip.String() + "%" + intf.Name
		}
	}

	t.Skip("no usable link-local IPv6 multicast interface")
	return ""
}

func multicastIPv6TestPorts(t *testing.T) [2]int {
	t.Helper()

	for range 10 {
		first, err := net.ListenUDP("udp6", &net.UDPAddr{})
		require.NoError(t, err)
		port := first.LocalAddr().(*net.UDPAddr).Port
		second, err := net.ListenUDP("udp6", &net.UDPAddr{Port: port ^ 1})
		require.NoError(t, first.Close())
		if err == nil {
			require.NoError(t, second.Close())
			return [2]int{port &^ 1, port | 1}
		}
	}

	t.Fatal("no consecutive UDP ports available")
	return [2]int{}
}

func mediaURL(t *testing.T, baseURL *base.URL, media *description.Media) *base.URL {
	t.Helper()
	u, err := media.URL(baseURL)
	require.NoError(t, err)
	return u
}

func doSetup(t *testing.T, conn *conn.Conn, u string,
	inTH *headers.Transport, session string,
) (*base.Response, *headers.Transport) {
	t.Helper()

	h := base.Header{
		"CSeq":      base.HeaderValue{"1"},
		"Transport": inTH.Marshal(),
	}

	if session != "" {
		h["Session"] = base.HeaderValue{session}
	}

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Setup,
		URL:    mustParseURL(u),
		Header: h,
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	var th headers.Transport
	err = th.Unmarshal(res.Header["Transport"])
	require.NoError(t, err)

	return res, &th
}

func doPlay(t *testing.T, conn *conn.Conn, u string, session string) *base.Response {
	t.Helper()

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Play,
		URL:    mustParseURL(u),
		Header: base.Header{
			"CSeq":    base.HeaderValue{"1"},
			"Session": base.HeaderValue{session},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)
	return res
}

func doPause(t *testing.T, conn *conn.Conn, u string, session string) {
	t.Helper()

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Pause,
		URL:    mustParseURL(u),
		Header: base.Header{
			"CSeq":    base.HeaderValue{"1"},
			"Session": base.HeaderValue{session},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)
}

func doTeardown(t *testing.T, conn *conn.Conn, u string, session string) {
	t.Helper()

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Teardown,
		URL:    mustParseURL(u),
		Header: base.Header{
			"CSeq":    base.HeaderValue{"1"},
			"Session": base.HeaderValue{session},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)
}

func readSession(t *testing.T, res *base.Response) string {
	t.Helper()

	var sx headers.Session
	err := sx.Unmarshal(res.Header["Session"])
	require.NoError(t, err)
	return sx.Session
}

func TestServerPlayPath(t *testing.T) {
	for _, ca := range []struct {
		name     string
		setupURL string
		playURL  string
		path     string
	}{
		{
			"standard",
			"rtsp://localhost:8554/teststream[control]",
			"rtsp://localhost:8554/teststream/",
			"/teststream",
		},
		{
			"play on media url",
			"rtsp://localhost:8554/teststream[control]",
			"rtsp://localhost:8554/teststream/trackID=1",
			"/teststream",
		},
		{
			"no query, ffmpeg format",
			"rtsp://localhost:8554/teststream?testing=123[control]",
			"rtsp://localhost:8554/teststream/",
			"/teststream",
		},
		{
			"no query, gstreamer format",
			"rtsp://localhost:8554/teststream[control]?testing=123",
			"rtsp://localhost:8554/teststream/",
			"/teststream",
		},
		{
			// this is needed to support reading mpegts with ffmpeg
			"no control",
			"rtsp://localhost:8554/teststream/",
			"rtsp://localhost:8554/teststream/",
			"/teststream",
		},
		{
			"no control, query, ffmpeg",
			"rtsp://localhost:8554/teststream?testing=123/",
			"rtsp://localhost:8554/teststream/",
			"/teststream",
		},
		{
			"no control, query, gstreamer",
			"rtsp://localhost:8554/teststream/?testing=123",
			"rtsp://localhost:8554/teststream/",
			"/teststream",
		},
		{
			"subpath",
			"rtsp://localhost:8554/test/stream[control]",
			"rtsp://localhost:8554/test/stream/",
			"/test/stream",
		},
		{
			"subpath, no control",
			"rtsp://localhost:8554/test/stream/",
			"rtsp://localhost:8554/test/stream/",
			"/test/stream",
		},
		{
			"subpath with query, ffmpeg format",
			"rtsp://localhost:8554/test/stream?testing=123[control]",
			"rtsp://localhost:8554/test/stream",
			"/test/stream",
		},
		{
			"subpath with query, gstreamer format",
			"rtsp://localhost:8554/test/stream[control]?testing=123",
			"rtsp://localhost:8554/test/stream",
			"/test/stream",
		},
		{
			"no path, no slash",
			"rtsp://localhost:8554[control]",
			"rtsp://localhost:8554",
			"",
		},
		{
			"single slash",
			"rtsp://localhost:8554/[control]",
			"rtsp://localhost:8554//",
			"/",
		},
		{
			"no control, no path",
			"rtsp://localhost:8554/",
			"rtsp://localhost:8554/",
			"/",
		},
		{
			"no control, no path, no slash",
			"rtsp://localhost:8554",
			"rtsp://localhost:8554",
			"",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var stream *gortsplib.ServerStream

			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, stream, nil
					},
					onSetup: func(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
						require.Equal(t, ca.path, ctx.Path)

						return &base.Response{
							StatusCode: base.StatusOK,
						}, stream, nil
					},
					onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						require.Equal(t, ca.path, ctx.Path)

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
				Desc: &description.Session{
					Medias: []*description.Media{
						testH264Media,
						testH264Media,
						testH264Media,
						testH264Media,
					},
				},
			}
			err = stream.Initialize()
			require.NoError(t, err)
			defer stream.Close()

			nconn, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			desc := doDescribe(t, conn, false)

			th := &headers.Transport{
				Protocol:       headers.TransportProtocolTCP,
				Delivery:       new(headers.TransportDeliveryUnicast),
				Mode:           new(headers.TransportModePlay),
				InterleavedIDs: &[2]int{0, 1},
			}

			res, _ := doSetup(t, conn,
				strings.ReplaceAll(ca.setupURL, "[control]", "/"+desc.Medias[1].Control),
				th, "")

			session := readSession(t, res)

			doPlay(t, conn, ca.playURL, session)
		})
	}
}

func TestServerPlaySetupErrors(t *testing.T) {
	for _, ca := range []string{
		"invalid path",
		"closed stream",
		"different paths",
		"double setup",
		"different protocols",
	} {
		t.Run(ca, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			nconnClosed := make(chan struct{})

			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onConnClose: func(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
						switch ca {
						case "invalid path":
							require.EqualError(t, ctx.Error, "invalid SETUP path. "+
								"This typically happens when VLC fails a request, and then switches to an unsupported RTSP dialect")

						case "closed stream":
							require.EqualError(t, ctx.Error, "stream is closed")

						case "different paths":
							require.EqualError(t, ctx.Error, "can't setup medias with different paths")

						case "double setup":
							require.EqualError(t, ctx.Error, "media has already been setup")

						case "different protocols":
							require.EqualError(t, ctx.Error, "can't setup medias with different transports")
						}
						close(nconnClosed)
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
				RTSPAddress:    "localhost:8554",
				UDPRTPAddress:  "127.0.0.1:8000",
				UDPRTCPAddress: "127.0.0.1:8001",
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

			if ca == "closed stream" {
				stream.Close()
			} else {
				defer stream.Close()
			}

			nconn, err := net.Dial("tcp", "localhost:8554")
			require.NoError(t, err)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			var desc *description.Session
			var th *headers.Transport
			var res *base.Response

			switch ca {
			case "invalid path":
				th = &headers.Transport{
					Protocol:    headers.TransportProtocolUDP,
					Delivery:    new(headers.TransportDeliveryUnicast),
					Mode:        new(headers.TransportModePlay),
					ClientPorts: &[2]int{35466, 35467},
				}

				res, err = writeReqReadRes(conn, base.Request{
					Method: base.Setup,
					URL: &base.URL{
						Scheme: "rtsp",
						Host:   "localhost:8554",
						Path:   "/invalid",
					},
					Header: base.Header{
						"CSeq":      base.HeaderValue{"2"},
						"Transport": th.Marshal(),
					},
				})

				require.NoError(t, err)
				require.Equal(t, base.StatusBadRequest, res.StatusCode)

			default:
				desc = doDescribe(t, conn, false)

				th = &headers.Transport{
					Protocol:    headers.TransportProtocolUDP,
					Delivery:    new(headers.TransportDeliveryUnicast),
					Mode:        new(headers.TransportModePlay),
					ClientPorts: &[2]int{35466, 35467},
				}

				res, err = writeReqReadRes(conn, base.Request{
					Method: base.Setup,
					URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
					Header: base.Header{
						"CSeq":      base.HeaderValue{"2"},
						"Transport": th.Marshal(),
					},
				})

				if ca != "closed stream" {
					require.NoError(t, err)
					require.Equal(t, base.StatusOK, res.StatusCode)
				}
			}

			switch ca {
			case "closed stream":
				require.NoError(t, err)
				require.Equal(t, base.StatusBadRequest, res.StatusCode)

			case "different paths":
				session := readSession(t, res)

				th.ClientPorts = &[2]int{35468, 35469}

				res, err = writeReqReadRes(conn, base.Request{
					Method: base.Setup,
					URL:    mustParseURL("rtsp://localhost:8554/test12stream/" + desc.Medias[0].Control),
					Header: base.Header{
						"CSeq":      base.HeaderValue{"3"},
						"Transport": th.Marshal(),
						"Session":   base.HeaderValue{session},
					},
				})
				require.NoError(t, err)
				require.Equal(t, base.StatusBadRequest, res.StatusCode)

			case "double setup":
				session := readSession(t, res)

				th.ClientPorts = &[2]int{35468, 35469}

				res, err = writeReqReadRes(conn, base.Request{
					Method: base.Setup,
					URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
					Header: base.Header{
						"CSeq":      base.HeaderValue{"4"},
						"Transport": th.Marshal(),
						"Session":   base.HeaderValue{session},
					},
				})
				require.NoError(t, err)
				require.Equal(t, base.StatusBadRequest, res.StatusCode)

			case "different protocols":
				session := readSession(t, res)

				th.Protocol = headers.TransportProtocolTCP
				th.InterleavedIDs = &[2]int{0, 1}

				res, err = writeReqReadRes(conn, base.Request{
					Method: base.Setup,
					URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
					Header: base.Header{
						"CSeq":      base.HeaderValue{"4"},
						"Transport": th.Marshal(),
						"Session":   base.HeaderValue{session},
					},
				})
				require.NoError(t, err)
				require.Equal(t, base.StatusBadRequest, res.StatusCode)
			}

			<-nconnClosed
		})
	}
}

func TestServerPlaySetupErrorSameUDPPortsAndIP(t *testing.T) {
	var stream *gortsplib.ServerStream
	var first atomic.Int32
	first.Store(1)
	errorRecv := make(chan struct{})

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onConnClose: func(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
				if first.Swap(0) == 1 {
					require.EqualError(t, ctx.Error,
						"UDP ports 35466 and 35467 are already assigned to another reader with the same IP")
					close(errorRecv)
				}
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
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		UDPRTPAddress:  "127.0.0.1:8000",
		UDPRTCPAddress: "127.0.0.1:8001",
		RTSPAddress:    "localhost:8554",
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

	for i := range 2 {
		var nconn net.Conn
		nconn, err = net.Dial("tcp", "localhost:8554")
		require.NoError(t, err)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		inTH := &headers.Transport{
			Delivery:    new(headers.TransportDeliveryUnicast),
			Mode:        new(headers.TransportModePlay),
			Protocol:    headers.TransportProtocolUDP,
			ClientPorts: &[2]int{35466, 35467},
		}

		desc := doDescribe(t, conn, false)

		var res *base.Response
		res, err = writeReqReadRes(conn, base.Request{
			Method: base.Setup,
			URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
			Header: base.Header{
				"CSeq":      base.HeaderValue{"2"},
				"Transport": inTH.Marshal(),
			},
		})
		require.NoError(t, err)

		if i == 0 {
			require.Equal(t, base.StatusOK, res.StatusCode)
		} else {
			require.Equal(t, base.StatusBadRequest, res.StatusCode)
		}
	}

	<-errorRecv
}

func TestServerPlaySocketError(t *testing.T) {
	for _, transport := range []string{
		"udp",
		"multicast",
		"tcp",
	} {
		t.Run(transport, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			connClosed := make(chan struct{})
			writeDone := make(chan struct{})
			listenIP := multicastCapableIP(t)

			s := &gortsplib.Server{
				Handler: &testServerHandler{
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
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						go func() {
							defer close(writeDone)

							t := time.NewTicker(50 * time.Millisecond)
							defer t.Stop()

							for range t.C {
								err := stream.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
								if err != nil {
									return
								}
							}
						}()

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: listenIP + ":8554",
			}

			switch transport {
			case "udp":
				s.UDPRTPAddress = "127.0.0.1:8000"
				s.UDPRTCPAddress = "127.0.0.1:8001"

			case "multicast":
				s.MulticastIPRange = "224.1.0.0/16"
				s.MulticastRTPPort = 8000
				s.MulticastRTCPPort = 8001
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

			func() {
				var nconn net.Conn
				nconn, err = net.Dial("tcp", listenIP+":8554")
				require.NoError(t, err)
				defer nconn.Close()

				conn := conn.NewConn(bufio.NewReader(nconn), nconn)

				desc := doDescribe(t, conn, false)

				inTH := &headers.Transport{
					Mode: new(headers.TransportModePlay),
				}

				switch transport {
				case "udp":
					inTH.Delivery = new(headers.TransportDeliveryUnicast)
					inTH.Protocol = headers.TransportProtocolUDP
					inTH.ClientPorts = &[2]int{35466, 35467}

				case "multicast":
					inTH.Delivery = new(headers.TransportDeliveryMulticast)
					inTH.Protocol = headers.TransportProtocolUDP

				default:
					inTH.Delivery = new(headers.TransportDeliveryUnicast)
					inTH.Protocol = headers.TransportProtocolTCP
					inTH.InterleavedIDs = &[2]int{5, 6} // odd value
				}

				res, th := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

				var l1 net.PacketConn
				var l2 net.PacketConn

				switch transport {
				case "udp":
					require.Equal(t, headers.TransportProtocolUDP, th.Protocol)
					require.Equal(t, headers.TransportDeliveryUnicast, *th.Delivery)

					l1, err = net.ListenPacket("udp", listenIP+":35466")
					require.NoError(t, err)
					defer l1.Close()

					l2, err = net.ListenPacket("udp", listenIP+":35467")
					require.NoError(t, err)
					defer l2.Close()

				case "multicast": //nolint:dupl
					require.Equal(t, headers.TransportProtocolUDP, th.Protocol)
					require.Equal(t, headers.TransportDeliveryMulticast, *th.Delivery)

					l1, err = net.ListenPacket("udp", "224.0.0.0:"+strconv.FormatInt(int64(th.Ports[0]), 10))
					require.NoError(t, err)
					defer l1.Close()

					p := ipv4.NewPacketConn(l1)

					var intfs []net.Interface
					intfs, err = net.Interfaces()
					require.NoError(t, err)

					for _, intf := range intfs {
						err = p.JoinGroup(&intf, &net.UDPAddr{IP: net.ParseIP(*th.Destination2)})
						require.NoError(t, err)
					}

					l2, err = net.ListenPacket("udp", "224.0.0.0:"+strconv.FormatInt(int64(th.Ports[1]), 10))
					require.NoError(t, err)
					defer l2.Close()

					p = ipv4.NewPacketConn(l2)

					intfs, err = net.Interfaces()
					require.NoError(t, err)

					for _, intf := range intfs {
						err = p.JoinGroup(&intf, &net.UDPAddr{IP: net.ParseIP(*th.Destination2)})
						require.NoError(t, err)
					}

				default:
					require.Equal(t, headers.TransportProtocolTCP, th.Protocol)
					require.Equal(t, headers.TransportDeliveryUnicast, *th.Delivery)
				}

				session := readSession(t, res)

				doPlay(t, conn, "rtsp://"+listenIP+":8554/teststream", session)
			}()

			<-connClosed

			stream.Close()
			<-writeDone
		})
	}
}

func TestServerPlayDecodeErrors(t *testing.T) {
	for _, ca := range []struct {
		proto string
		name  string
	}{
		{"udp", "rtcp invalid"},
		{"udp", "rtcp too big"},
		{"tcp", "rtcp invalid"},
		{"tcp", "rtcp too big"},
	} {
		t.Run(ca.proto+" "+ca.name, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			errorRecv := make(chan struct{})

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
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
					onDecodeError: func(ctx *gortsplib.ServerHandlerOnDecodeErrorCtx) {
						switch {
						case ca.proto == "udp" && ca.name == "rtcp invalid":
							require.EqualError(t, ctx.Error, "rtcp: packet too short")

						case ca.proto == "udp" && ca.name == "rtcp too big":
							require.EqualError(t, ctx.Error, "RTCP packet is too big to be read with UDP")

						case ca.proto == "tcp" && ca.name == "rtcp invalid":
							require.EqualError(t, ctx.Error, "rtcp: packet too short")

						case ca.proto == "tcp" && ca.name == "rtcp too big":
							require.EqualError(t, ctx.Error, "RTCP packet size (2000) is greater than maximum allowed (1472)")
						}
						close(errorRecv)
					},
				},
				UDPRTPAddress:  "127.0.0.1:8000",
				UDPRTCPAddress: "127.0.0.1:8001",
				RTSPAddress:    "localhost:8554",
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
				Mode:     new(headers.TransportModePlay),
				Delivery: new(headers.TransportDeliveryUnicast),
			}

			if ca.proto == "udp" {
				inTH.Protocol = headers.TransportProtocolUDP
				inTH.ClientPorts = &[2]int{35466, 35467}
			} else {
				inTH.Protocol = headers.TransportProtocolTCP
				inTH.InterleavedIDs = &[2]int{0, 1}
			}

			res, resTH := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

			var l1 net.PacketConn
			var l2 net.PacketConn

			if ca.proto == "udp" {
				l1, err = net.ListenPacket("udp", "127.0.0.1:35466")
				require.NoError(t, err)
				defer l1.Close()

				l2, err = net.ListenPacket("udp", "127.0.0.1:35467")
				require.NoError(t, err)
				defer l2.Close()
			}

			session := readSession(t, res)

			doPlay(t, conn, "rtsp://localhost:8554/teststream", session)

			switch { //nolint:dupl
			case ca.proto == "udp" && ca.name == "rtcp invalid":
				_, err = l2.WriteTo([]byte{0x01, 0x02}, &net.UDPAddr{
					IP:   net.ParseIP("127.0.0.1"),
					Port: resTH.ServerPorts[1],
				})
				require.NoError(t, err)

			case ca.proto == "udp" && ca.name == "rtcp too big":
				_, err = l2.WriteTo(bytes.Repeat([]byte{0x01, 0x02}, 2000/2), &net.UDPAddr{
					IP:   net.ParseIP("127.0.0.1"),
					Port: resTH.ServerPorts[1],
				})
				require.NoError(t, err)

			case ca.proto == "tcp" && ca.name == "rtcp invalid":
				err = conn.WriteInterleavedFrame(&base.InterleavedFrame{
					Channel: 1,
					Payload: []byte{0x01, 0x02},
				}, make([]byte, 2048))
				require.NoError(t, err)

			case ca.proto == "tcp" && ca.name == "rtcp too big":
				err = conn.WriteInterleavedFrame(&base.InterleavedFrame{
					Channel: 1,
					Payload: bytes.Repeat([]byte{0x01, 0x02}, 2000/2),
				}, make([]byte, 2048))
				require.NoError(t, err)
			}

			<-errorRecv
		})
	}
}

func TestServerPlayVLCMulticast(t *testing.T) {
	var stream *gortsplib.ServerStream

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, stream, nil
			},
		},
		RTSPAddress:       "127.0.0.1:0",
		MulticastIPRange:  "239.10.5.7/16",
		MulticastRTPPort:  8000,
		MulticastRTCPPort: 8001,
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

	addr := s.NetListener().Addr().String()
	nconn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	res, err := writeReqReadRes(conn, base.Request{
		Method: base.Describe,
		URL:    mustParseURL("rtsp://" + addr + "/teststream?vlcmulticast"),
		Header: base.Header{
			"CSeq": base.HeaderValue{"1"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, base.StatusOK, res.StatusCode)

	desc, err := sdpunmarshaler.Unmarshal(res.Body)
	require.NoError(t, err)

	require.Equal(t, "IP4", desc.ConnectionInformation.AddressType)
	require.Equal(t, "239.10.0.0", desc.ConnectionInformation.Address.Address)
}

func TestServerPlayTCPResponseBeforeFrames(t *testing.T) {
	var stream *gortsplib.ServerStream
	writerDone := make(chan struct{})
	writerTerminate := make(chan struct{})

	s := &gortsplib.Server{
		RTSPAddress: "localhost:8554",
		Handler: &testServerHandler{
			onConnClose: func(_ *gortsplib.ServerHandlerOnConnCloseCtx) {
				close(writerTerminate)
				<-writerDone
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
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				go func() {
					defer close(writerDone)

					err := stream.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
					require.NoError(t, err)

					ti := time.NewTicker(50 * time.Millisecond)
					defer ti.Stop()

					for {
						select {
						case <-ti.C:
							err = stream.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
							require.NoError(t, err)
						case <-writerTerminate:
							return
						}
					}
				}()

				time.Sleep(50 * time.Millisecond)

				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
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

	_, err = conn.ReadInterleavedFrame()
	require.NoError(t, err)
}

func TestServerPlayPause(t *testing.T) {
	for _, protocol := range []string{
		"tcp",
		"udp",
		"multicast",
	} {
		t.Run(protocol, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			writerStarted := false
			writerDone := make(chan struct{})
			writerTerminate := make(chan struct{})

			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onConnClose: func(_ *gortsplib.ServerHandlerOnConnCloseCtx) {
						close(writerTerminate)
						<-writerDone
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
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						if !writerStarted {
							writerStarted = true
							go func() {
								defer close(writerDone)

								ti := time.NewTicker(50 * time.Millisecond)
								defer ti.Stop()

								for {
									select {
									case <-ti.C:
										err := stream.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
										require.NoError(t, err)
									case <-writerTerminate:
										return
									}
								}
							}()
						}

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
					onPause: func(ctx *gortsplib.ServerHandlerOnPauseCtx) (*base.Response, error) {
						// test that properties can be accessed in parallel
						go func() {
							ctx.Session.State()
							ctx.Session.Stats()
						}()

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress:       "localhost:8554",
				UDPRTPAddress:     "127.0.0.1:8000",
				UDPRTCPAddress:    "127.0.0.1:8001",
				MulticastIPRange:  "224.1.0.0/16",
				MulticastRTPPort:  8000,
				MulticastRTCPPort: 8001,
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
				Mode: new(headers.TransportModePlay),
			}

			switch protocol {
			case "tcp":
				inTH.Delivery = new(headers.TransportDeliveryUnicast)
				inTH.Protocol = headers.TransportProtocolTCP
				inTH.InterleavedIDs = &[2]int{0, 1}

			case "udp":
				inTH.Delivery = new(headers.TransportDeliveryUnicast)
				inTH.Protocol = headers.TransportProtocolUDP
				inTH.ClientPorts = &[2]int{35466, 35467}

			case "multicast":
				inTH.Delivery = new(headers.TransportDeliveryMulticast)
				inTH.Protocol = headers.TransportProtocolUDP
			}

			res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

			session := readSession(t, res)

			doPlay(t, conn, "rtsp://localhost:8554/teststream", session)
			doPause(t, conn, "rtsp://localhost:8554/teststream", session)
		})
	}
}

func TestServerPlayPlayPausePausePlay(t *testing.T) {
	for _, protocol := range []string{
		"tcp",
		"udp",
		"multicast",
	} {
		for _, mode := range []string{"stream", "direct"} {
			t.Run(protocol+"_"+mode, func(t *testing.T) {
				var stream *gortsplib.ServerStream
				writerStarted := false
				writerDone := make(chan struct{})
				writerTerminate := make(chan struct{})

				s := &gortsplib.Server{
					Handler: &testServerHandler{
						onConnClose: func(_ *gortsplib.ServerHandlerOnConnCloseCtx) {
							close(writerTerminate)
							<-writerDone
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
						onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
							if !writerStarted {
								writerStarted = true
								go func() {
									defer close(writerDone)

									ti := time.NewTicker(50 * time.Millisecond)
									defer ti.Stop()

									for {
										select {
										case <-ti.C:
											if mode == "stream" {
												err := stream.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
												require.NoError(t, err)
											} else {
												err := ctx.Session.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
												require.NoError(t, err)
											}

										case <-writerTerminate:
											return
										}
									}
								}()
							}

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
					RTSPAddress:       "localhost:8554",
					UDPRTPAddress:     "127.0.0.1:8000",
					UDPRTCPAddress:    "127.0.0.1:8001",
					MulticastIPRange:  "224.1.0.0/16",
					MulticastRTPPort:  8000,
					MulticastRTCPPort: 8001,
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
					Mode: new(headers.TransportModePlay),
				}

				switch protocol {
				case "tcp":
					inTH.Delivery = new(headers.TransportDeliveryUnicast)
					inTH.Protocol = headers.TransportProtocolTCP
					inTH.InterleavedIDs = &[2]int{0, 1}

				case "udp":
					inTH.Delivery = new(headers.TransportDeliveryUnicast)
					inTH.Protocol = headers.TransportProtocolUDP
					inTH.ClientPorts = &[2]int{35466, 35467}

				case "multicast":
					inTH.Delivery = new(headers.TransportDeliveryMulticast)
					inTH.Protocol = headers.TransportProtocolUDP
				}

				res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

				session := readSession(t, res)

				doPlay(t, conn, "rtsp://localhost:8554/teststream", session)
				doPlay(t, conn, "rtsp://localhost:8554/teststream", session)
				doPause(t, conn, "rtsp://localhost:8554/teststream", session)
				doPause(t, conn, "rtsp://localhost:8554/teststream", session)
				time.Sleep(500 * time.Millisecond)
				doPlay(t, conn, "rtsp://localhost:8554/teststream", session)
			})
		}
	}
}

func TestServerPlayWithoutTeardown(t *testing.T) {
	for _, transport := range []string{
		"udp",
		"tcp",
	} {
		t.Run(transport, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			nconnClosed := make(chan struct{})
			sessionClosed := make(chan struct{})

			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onConnClose: func(_ *gortsplib.ServerHandlerOnConnCloseCtx) {
						close(nconnClosed)
					},
					onSessionClose: func(_ *gortsplib.ServerHandlerOnSessionCloseCtx) {
						close(sessionClosed)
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
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				ReadTimeout: 1 * time.Second,
				IdleTimeout: 1 * time.Second,
				RTSPAddress: "localhost:8554",
			}

			if transport == "udp" {
				s.UDPRTPAddress = "127.0.0.1:8000"
				s.UDPRTCPAddress = "127.0.0.1:8001"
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
				Delivery: new(headers.TransportDeliveryUnicast),
				Mode:     new(headers.TransportModePlay),
			}

			if transport == "udp" {
				inTH.Protocol = headers.TransportProtocolUDP
				inTH.ClientPorts = &[2]int{35466, 35467}
			} else {
				inTH.Protocol = headers.TransportProtocolTCP
				inTH.InterleavedIDs = &[2]int{0, 1}
			}

			res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

			session := readSession(t, res)

			doPlay(t, conn, "rtsp://localhost:8554/teststream", session)

			nconn.Close()

			<-sessionClosed
			<-nconnClosed
		})
	}
}

func TestServerPlayUDPChangeConn(t *testing.T) {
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
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
			onGetParameter: func(_ *gortsplib.ServerHandlerOnGetParameterCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		UDPRTPAddress:  "127.0.0.1:8000",
		UDPRTCPAddress: "127.0.0.1:8001",
		RTSPAddress:    "localhost:8554",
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

	sxID := ""

	func() {
		var nconn net.Conn
		nconn, err = net.Dial("tcp", "localhost:8554")
		require.NoError(t, err)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		desc := doDescribe(t, conn, false)

		inTH := &headers.Transport{
			Delivery:    new(headers.TransportDeliveryUnicast),
			Mode:        new(headers.TransportModePlay),
			Protocol:    headers.TransportProtocolUDP,
			ClientPorts: &[2]int{35466, 35467},
		}

		res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

		session := readSession(t, res)

		doPlay(t, conn, "rtsp://localhost:8554/teststream", session)

		sxID = session
	}()

	func() {
		var nconn net.Conn
		nconn, err = net.Dial("tcp", "localhost:8554")
		require.NoError(t, err)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		var res *base.Response
		res, err = writeReqReadRes(conn, base.Request{
			Method: base.GetParameter,
			URL:    mustParseURL("rtsp://localhost:8554/teststream/"),
			Header: base.Header{
				"CSeq":    base.HeaderValue{"4"},
				"Session": base.HeaderValue{sxID},
			},
		})
		require.NoError(t, err)
		require.Equal(t, base.StatusOK, res.StatusCode)
	}()
}

func TestServerPlayPartialMedias(t *testing.T) {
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
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				go func() {
					time.Sleep(500 * time.Millisecond)
					err := stream.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
					require.NoError(t, err)
					err = stream.WritePacketRTP(stream.Desc.Medias[1], &testRTPPacket)
					require.NoError(t, err)
				}()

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
		Desc:   &description.Session{Medias: []*description.Media{testH264Media, testH264Media}},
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
		Delivery:       new(headers.TransportDeliveryUnicast),
		Mode:           new(headers.TransportModePlay),
		Protocol:       headers.TransportProtocolTCP,
		InterleavedIDs: &[2]int{4, 5},
	}

	res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

	session := readSession(t, res)

	doPlay(t, conn, "rtsp://localhost:8554/teststream", session)

	f, err := conn.ReadInterleavedFrame()
	require.NoError(t, err)
	require.Equal(t, 4, f.Channel)

	var pkt rtp.Packet
	err = pkt.Unmarshal(f.Payload)
	require.NoError(t, err)
	pkt.SSRC = testRTPPacket.SSRC
	require.Equal(t, testRTPPacket, pkt)
}

func TestServerPlayAdditionalInfos(t *testing.T) {
	getInfos := func() (*headers.RTPInfo, []*uint32) {
		nconn, err := net.Dial("tcp", "localhost:8554")
		require.NoError(t, err)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		desc := doDescribe(t, conn, false)

		inTH := &headers.Transport{
			Delivery:       new(headers.TransportDeliveryUnicast),
			Mode:           new(headers.TransportModePlay),
			Protocol:       headers.TransportProtocolTCP,
			InterleavedIDs: &[2]int{0, 1},
		}

		res, th := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

		ssrcs := make([]*uint32, 2)
		ssrcs[0] = th.SSRC

		inTH = &headers.Transport{
			Delivery:       new(headers.TransportDeliveryUnicast),
			Mode:           new(headers.TransportModePlay),
			Protocol:       headers.TransportProtocolTCP,
			InterleavedIDs: &[2]int{2, 3},
		}

		session := readSession(t, res)

		_, th = doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[1]).String(), inTH, session)

		ssrcs[1] = th.SSRC

		res = doPlay(t, conn, "rtsp://localhost:8554/teststream", session)

		var ri headers.RTPInfo
		err = ri.Unmarshal(res.Header["RTP-Info"])
		require.NoError(t, err)

		return &ri, ssrcs
	}

	forma := &format.Generic{
		PayloadTyp: 96,
		RTPMa:      "private/90000",
	}
	err := forma.Init()
	require.NoError(t, err)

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
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err = s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc: &description.Session{
			Medias: []*description.Media{
				{
					Type:    "application",
					Formats: []format.Format{forma},
				},
				{
					Type:    "application",
					Formats: []format.Format{forma},
				},
			},
		},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	err = stream.WritePacketRTP(stream.Desc.Medias[0], &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			PayloadType:    96,
			SequenceNumber: 556,
			Timestamp:      984512368,
			SSRC:           96342362,
		},
		Payload: []byte{0x01, 0x02, 0x03, 0x04},
	})
	require.NoError(t, err)

	rtpInfo, ssrcs := getInfos()
	require.True(t, strings.HasPrefix(mustParseURL((*rtpInfo)[0].URL).Path, "/teststream/trackID="))
	require.Equal(t, &headers.RTPInfo{
		&headers.RTPInfoEntry{
			URL: (&base.URL{
				Scheme: "rtsp",
				Host:   "localhost:8554",
				Path:   mustParseURL((*rtpInfo)[0].URL).Path,
			}).String(),
			SequenceNumber: new(uint16(557)),
			Timestamp:      (*rtpInfo)[0].Timestamp,
		},
		&headers.RTPInfoEntry{
			URL: (&base.URL{
				Scheme: "rtsp",
				Host:   "localhost:8554",
				Path:   mustParseURL((*rtpInfo)[1].URL).Path,
			}).String(),
		},
	}, rtpInfo)
	require.Len(t, ssrcs, 2)
	require.NotNil(t, ssrcs[0])
	require.NotNil(t, ssrcs[1])

	err = stream.WritePacketRTP(stream.Desc.Medias[1], &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			PayloadType:    96,
			SequenceNumber: 87,
			Timestamp:      756436454,
			SSRC:           536474323,
		},
		Payload: []byte{0x01, 0x02, 0x03, 0x04},
	})
	require.NoError(t, err)

	rtpInfo, ssrcs = getInfos()
	require.True(t, strings.HasPrefix(mustParseURL((*rtpInfo)[0].URL).Path, "/teststream/trackID="))
	require.Equal(t, &headers.RTPInfo{
		&headers.RTPInfoEntry{
			URL: (&base.URL{
				Scheme: "rtsp",
				Host:   "localhost:8554",
				Path:   mustParseURL((*rtpInfo)[0].URL).Path,
			}).String(),
			SequenceNumber: new(uint16(557)),
			Timestamp:      (*rtpInfo)[0].Timestamp,
		},
		&headers.RTPInfoEntry{
			URL: (&base.URL{
				Scheme: "rtsp",
				Host:   "localhost:8554",
				Path:   mustParseURL((*rtpInfo)[1].URL).Path,
			}).String(),
			SequenceNumber: new(uint16(88)),
			Timestamp:      (*rtpInfo)[1].Timestamp,
		},
	}, rtpInfo)
	require.Len(t, ssrcs, 2)
	require.NotNil(t, ssrcs[0])
	require.NotNil(t, ssrcs[1])
}

func TestServerPlayNoInterleavedIDs(t *testing.T) {
	forma := &format.Generic{
		PayloadTyp: 96,
		RTPMa:      "private/90000",
	}
	err := forma.Init()
	require.NoError(t, err)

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
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err = s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc: &description.Session{
			Medias: []*description.Media{
				{
					Type:    "application",
					Formats: []format.Format{forma},
				},
				{
					Type:    "application",
					Formats: []format.Format{forma},
				},
			},
		},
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
		Delivery: new(headers.TransportDeliveryUnicast),
		Mode:     new(headers.TransportModePlay),
		Protocol: headers.TransportProtocolTCP,
	}

	res, th := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

	require.Equal(t, &[2]int{0, 1}, th.InterleavedIDs)

	session := readSession(t, res)

	_, th = doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[1]).String(), inTH, session)

	require.Equal(t, &[2]int{2, 3}, th.InterleavedIDs)

	doPlay(t, conn, "rtsp://localhost:8554/teststream", session)

	for i := range 2 {
		err = stream.WritePacketRTP(stream.Desc.Medias[i], &testRTPPacket)
		require.NoError(t, err)

		// skip any initial RTCP sender reports that arrive before the RTP frame
		var f *base.InterleavedFrame
		for {
			f, err = conn.ReadInterleavedFrame()
			require.NoError(t, err)
			if f.Channel == i*2 {
				break
			}
		}

		var pkt rtp.Packet
		err = pkt.Unmarshal(f.Payload)
		require.NoError(t, err)
		pkt.SSRC = testRTPPacket.SSRC
		require.Equal(t, testRTPPacket, pkt)
	}
}

func TestServerPlayStreamStats(t *testing.T) {
	var stream *gortsplib.ServerStream

	s := &gortsplib.Server{
		RTSPAddress:       "localhost:8554",
		MulticastIPRange:  "224.1.0.0/16",
		MulticastRTPPort:  8000,
		MulticastRTCPPort: 8001,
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
		},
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

	for _, transport := range []string{"tcp", "multicast"} {
		var nconn net.Conn
		nconn, err = net.Dial("tcp", "localhost:8554")
		require.NoError(t, err)
		defer nconn.Close()
		conn := conn.NewConn(bufio.NewReader(nconn), nconn)

		desc := doDescribe(t, conn, false)

		inTH := &headers.Transport{
			Mode: new(headers.TransportModePlay),
		}

		if transport == "multicast" {
			inTH.Delivery = new(headers.TransportDeliveryMulticast)
			inTH.Protocol = headers.TransportProtocolUDP
		} else {
			inTH.Delivery = new(headers.TransportDeliveryUnicast)
			inTH.Protocol = headers.TransportProtocolTCP
			inTH.InterleavedIDs = &[2]int{0, 1}
		}

		res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

		session := readSession(t, res)

		doPlay(t, conn, "rtsp://localhost:8554/teststream", session)
	}

	err = stream.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
	require.NoError(t, err)

	st := stream.Stats()
	require.Equal(t, &gortsplib.ServerStreamStats{
		OutboundBytes:       32,
		OutboundRTPPackets:  2,
		OutboundRTCPPackets: 0,
		Medias: map[*description.Media]gortsplib.ServerStreamStatsMedia{
			stream.Desc.Medias[0]: {
				OutboundBytes:       32,
				OutboundRTCPPackets: 0,
				Formats: map[format.Format]gortsplib.ServerStreamStatsFormat{
					stream.Desc.Medias[0].Formats[0]: {
						OutboundRTPPackets: 2,
						LocalSSRC: st.Medias[stream.Desc.Medias[0]].
							Formats[stream.Desc.Medias[0].Formats[0]].LocalSSRC,
						RTPPacketsSent: 2,
					},
				},
				BytesSent:       32,
				RTCPPacketsSent: 0,
			},
		},
		BytesSent:       32,
		RTPPacketsSent:  2,
		RTCPPacketsSent: 0,
	}, st)
}

func TestServerPlayBackChannel(t *testing.T) {
	for _, transport := range []string{
		"udp",
		"tcp",
	} {
		t.Run(transport, func(t *testing.T) {
			serverOk := make(chan struct{})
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
					onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						ctx.Session.OnPacketRTPAny(func(_ *description.Media, _ format.Format, _ *rtp.Packet) {
							close(serverOk)
						})

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: "127.0.0.1:8554",
			}

			if transport == "udp" {
				s.UDPRTPAddress = "127.0.0.1:8000"
				s.UDPRTCPAddress = "127.0.0.1:8001"
			}

			err := s.Start()
			require.NoError(t, err)
			defer s.Close()

			stream = &gortsplib.ServerStream{
				Server: s,
				Desc: &description.Session{Medias: []*description.Media{
					testH264Media,
					{
						Type:          description.MediaTypeAudio,
						IsBackChannel: true,
						Formats: []format.Format{&format.G711{
							PayloadTyp:   8,
							MULaw:        false,
							SampleRate:   8000,
							ChannelCount: 1,
						}},
					},
				}},
			}
			err = stream.Initialize()
			require.NoError(t, err)
			defer stream.Close()

			nconn, err := net.Dial("tcp", "127.0.0.1:8554")
			require.NoError(t, err)
			defer nconn.Close()

			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			desc := doDescribe(t, conn, true)

			var session string
			var serverPorts [2]*[2]int
			var l1s [2]net.PacketConn
			var l2s [2]net.PacketConn

			for i := range 2 {
				inTH := &headers.Transport{
					Mode: new(headers.TransportModePlay),
				}

				if transport == "udp" {
					inTH.Delivery = new(headers.TransportDeliveryUnicast)
					inTH.Protocol = headers.TransportProtocolUDP
					inTH.ClientPorts = &[2]int{35466 + i*2, 35467 + i*2}
				} else {
					inTH.Delivery = new(headers.TransportDeliveryUnicast)
					inTH.Protocol = headers.TransportProtocolTCP
					inTH.InterleavedIDs = &[2]int{0 + i*2, 1 + i*2}
				}

				res, th := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[i]).String(), inTH, "")

				if transport == "udp" {
					serverPorts[i] = th.ServerPorts

					l1s[i], err = net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.FormatInt(int64(35466+i*2), 10)))
					require.NoError(t, err)
					defer l1s[i].Close()

					l2s[i], err = net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.FormatInt(int64(35467+i*2), 10)))
					require.NoError(t, err)
					defer l2s[i].Close()
				}

				session = readSession(t, res)
			}

			doPlay(t, conn, "rtsp://127.0.0.1:8554/teststream", session)

			// client -> server

			pkt := &rtp.Packet{
				Header: rtp.Header{
					Version:     2,
					PayloadType: 8,
				},
				Payload: []byte{1, 2, 3, 4},
			}
			buf, err := pkt.Marshal()
			require.NoError(t, err)

			if transport == "udp" {
				_, err = l1s[1].WriteTo(buf, &net.UDPAddr{
					IP:   net.ParseIP("127.0.0.1"),
					Port: serverPorts[1][0],
				})
				require.NoError(t, err)
			} else {
				err = conn.WriteInterleavedFrame(&base.InterleavedFrame{
					Channel: 2,
					Payload: buf,
				}, make([]byte, 1024))
				require.NoError(t, err)
			}

			<-serverOk

			doTeardown(t, conn, "rtsp://127.0.0.1:8554/teststream", session)
		})
	}
}

func TestServerPlayBackChannelReportedLostStats(t *testing.T) {
	var stream *gortsplib.ServerStream

	sessionClosed := make(chan struct{})
	receiverReportProcessed := make(chan struct{})

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onSessionClose: func(ctx *gortsplib.ServerHandlerOnSessionCloseCtx) {
				stats := ctx.Session.Stats()
				require.Equal(t, uint64(9), stats.OutboundRTPPacketsReportedLost)
				require.Equal(t, uint64(9), stats.RTPPacketsReportedLost)

				formatStats := stats.Medias[testH264Media].Formats[testH264Media.Formats[0]]
				require.Equal(t, uint64(9), formatStats.OutboundRTPPacketsReportedLost)
				require.Equal(t, uint64(9), formatStats.RTPPacketsReportedLost)

				close(sessionClosed)
			},
			onDescribe: func(*gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{StatusCode: base.StatusOK}, stream, nil
			},
			onSetup: func(*gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{StatusCode: base.StatusOK}, stream, nil
			},
			onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				ctx.Session.OnPacketRTCPAny(func(_ *description.Media, pkt rtcp.Packet) {
					if _, ok := pkt.(*rtcp.ReceiverReport); ok {
						select {
						case <-receiverReportProcessed:
						default:
							close(receiverReportProcessed)
						}
					}
				})

				return &base.Response{StatusCode: base.StatusOK}, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc: &description.Session{
			Medias: []*description.Media{testH264Media},
		},
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	u := mustParseURL("rtsp://localhost:8554/teststream")

	c := gortsplib.Client{Protocol: new(gortsplib.ProtocolTCP)}
	c.Scheme = u.Scheme
	c.Host = u.Host
	err = c.Start()
	require.NoError(t, err)
	sd, _, err := c.Describe(u)
	require.NoError(t, err)

	err = c.SetupAll(sd.BaseURL, sd.Medias)
	require.NoError(t, err)

	rtpReceived := make(chan struct{})

	c.OnPacketRTPAny(func(medi *description.Media, _ format.Format, pkt *rtp.Packet) {
		err2 := c.WritePacketRTCP(medi, &rtcp.ReceiverReport{
			Reports: []rtcp.ReceptionReport{{
				SSRC:      pkt.SSRC,
				TotalLost: 9,
			}},
		})
		require.NoError(t, err2)

		select {
		case <-rtpReceived:
		default:
			close(rtpReceived)
		}
	})

	_, err = c.Play(nil)
	require.NoError(t, err)

	err = stream.WritePacketRTP(testH264Media, &testRTPPacket)
	require.NoError(t, err)

	<-rtpReceived
	<-receiverReportProcessed

	c.Close()

	<-sessionClosed
}

func TestServerPlayMulticastParams(t *testing.T) {
	listenIP := multicastCapableIP(t)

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
			onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				return &base.Response{
					StatusCode: base.StatusOK,
				}, nil
			},
		},
		RTSPAddress:       listenIP + ":8554",
		MulticastIPRange:  "224.1.0.0/16",
		MulticastRTPPort:  8000,
		MulticastRTCPPort: 8001,
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	media1 := &description.Media{
		Type: description.MediaTypeVideo,
		Formats: []format.Format{&format.H264{
			PayloadTyp: 96,
			SPS: []byte{
				0x67, 0x42, 0xc0, 0x28, 0xd9, 0x00, 0x78, 0x02,
				0x27, 0xe5, 0x84, 0x00, 0x00, 0x03, 0x00, 0x04,
				0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc9,
				0x20,
			},
			PPS: []byte{
				0x44, 0x01, 0xc0, 0x25, 0x2f, 0x05, 0x32, 0x40,
			},
			PacketizationMode: 1,
		}},
	}

	media2 := &description.Media{
		Type: description.MediaTypeAudio,
		Formats: []format.Format{&format.MPEG4Audio{
			PayloadTyp: 97,
			Config: &mpeg4audio.AudioSpecificConfig{
				Type:          mpeg4audio.ObjectTypeAACLC,
				SampleRate:    48000,
				ChannelConfig: 2,
				ChannelCount:  2, //nolint:staticcheck
			},
			SizeLength:       13,
			IndexLength:      3,
			IndexDeltaLength: 3,
		}},
	}

	multicastParams := map[*description.Media]gortsplib.StreamMediaMulticastParams{
		media1: {
			IP:       net.ParseIP("224.2.0.50"),
			RTPPort:  9000,
			RTCPPort: 9001,
		},
		media2: {
			IP:       net.ParseIP("224.2.0.51"),
			RTPPort:  9002,
			RTCPPort: 9003,
		},
	}

	stream = &gortsplib.ServerStream{
		Server: s,
		Desc: &description.Session{
			Medias: []*description.Media{media1, media2},
		},
		MulticastParams: multicastParams,
	}
	err = stream.Initialize()
	require.NoError(t, err)
	defer stream.Close()

	nconn, err := net.Dial("tcp", listenIP+":8554")
	require.NoError(t, err)
	defer nconn.Close()
	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	desc := doDescribe(t, conn, false)

	inTH1 := &headers.Transport{
		Delivery: new(headers.TransportDeliveryMulticast),
		Protocol: headers.TransportProtocolUDP,
		Mode:     new(headers.TransportModePlay),
	}

	res1, th1 := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH1, "")
	session := readSession(t, res1)

	require.Equal(t, headers.TransportProtocolUDP, th1.Protocol)
	require.Equal(t, headers.TransportDeliveryMulticast, *th1.Delivery)
	require.Equal(t, "224.2.0.50", *th1.Destination2)
	require.Equal(t, [2]int{9000, 9001}, *th1.Ports)

	inTH2 := &headers.Transport{
		Delivery: new(headers.TransportDeliveryMulticast),
		Protocol: headers.TransportProtocolUDP,
		Mode:     new(headers.TransportModePlay),
	}

	_, th2 := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[1]).String(), inTH2, session)

	require.Equal(t, headers.TransportProtocolUDP, th2.Protocol)
	require.Equal(t, headers.TransportDeliveryMulticast, *th2.Delivery)
	require.Equal(t, "224.2.0.51", *th2.Destination2)
	require.Equal(t, [2]int{9002, 9003}, *th2.Ports)
}

func TestServerPlay(t *testing.T) {
	for _, ca := range []struct {
		scheme    string
		transport string
		secure    string
	}{
		{
			"rtsp",
			"udp",
			"unsecure",
		},
		{
			"rtsp",
			"multicast",
			"unsecure",
		},
		{
			"rtsp",
			"tcp",
			"unsecure",
		},
		{
			"rtsps",
			"tcp",
			"unsecure",
		},
		{
			"rtsps",
			"udp",
			"secure",
		},
		{
			"rtsps",
			"multicast",
			"secure",
		},
		{
			"rtsps",
			"tcp",
			"secure",
		},
	} {
		t.Run(ca.scheme+"_"+ca.transport+"_"+ca.secure, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			nconnOpened := make(chan struct{})
			nconnClosed := make(chan struct{})
			sessionOpened := make(chan struct{})
			sessionClosed := make(chan struct{})
			framesReceived := make(chan struct{})
			var counter atomic.Uint64

			listenIP := multicastCapableIP(t)

			s := &gortsplib.Server{
				Handler: &testServerHandler{
					onConnOpen: func(_ *gortsplib.ServerHandlerOnConnOpenCtx) {
						close(nconnOpened)
					},
					onConnClose: func(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
						s := ctx.Conn.Stats()
						require.Greater(t, s.BytesSent, uint64(800))
						require.Less(t, s.BytesSent, uint64(1600))
						require.Greater(t, s.BytesReceived, uint64(400))
						require.Less(t, s.BytesReceived, uint64(950))

						close(nconnClosed)
					},
					onSessionOpen: func(ctx *gortsplib.ServerHandlerOnSessionOpenCtx) {
						require.NotEmpty(t, ctx.Session.Conns())

						// test that properties can be accessed in parallel
						go func() {
							ctx.Session.Conns()
						}()

						close(sessionOpened)
					},
					onSessionClose: func(ctx *gortsplib.ServerHandlerOnSessionCloseCtx) {
						// test that stats are available after session is closed
						if ca.transport != "multicast" {
							s := ctx.Session.Stats()
							require.Greater(t, s.BytesSent, uint64(50))
							require.Less(t, s.BytesSent, uint64(300))
							require.Greater(t, s.BytesReceived, uint64(15))
							require.Less(t, s.BytesReceived, uint64(35))

							require.Equal(t, uint64(1), s.RTPPacketsSent)

							mediaStats := s.Medias[stream.Desc.Medias[0]]
							formatStats := mediaStats.Formats[stream.Desc.Medias[0].Formats[0]]

							require.Equal(t, uint64(1), mediaStats.Formats[stream.Desc.Medias[0].Formats[0]].RTPPacketsSent)
							require.Equal(t, testRTPPacket.SequenceNumber, formatStats.RTPPacketsLastSequenceNumber)
							require.Equal(t, testRTPPacket.Timestamp, formatStats.RTPPacketsLastRTP)
							require.False(t, formatStats.RTPPacketsLastNTP.IsZero())
						}

						close(sessionClosed)
					},
					onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, stream, nil
					},
					onSetup: func(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
						// test that properties can be accessed in parallel
						go func() {
							ctx.Conn.Session()
							ctx.Conn.Stats()
							ctx.Session.State()
							ctx.Session.Stats()
							ctx.Session.Medias()
							ctx.Session.Path()
							ctx.Session.Query()
							ctx.Session.Stream()
							ctx.Session.Transport()
						}()

						return &base.Response{
							StatusCode: base.StatusOK,
						}, stream, nil
					},
					onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						require.NotNil(t, ctx.Conn.Session())

						var proto gortsplib.Protocol
						switch ca.transport {
						case "udp":
							proto = gortsplib.ProtocolUDP

						case "tcp":
							proto = gortsplib.ProtocolTCP

						case "multicast":
							proto = gortsplib.ProtocolUDPMulticast
						}

						var profile headers.TransportProfile
						if ca.secure == "secure" {
							profile = headers.TransportProfileSAVP
						} else {
							profile = headers.TransportProfileAVP
						}

						require.Equal(t, &gortsplib.SessionTransport{
							Protocol: proto,
							Profile:  profile,
						}, ctx.Session.Transport())

						require.Equal(t, "param=value", ctx.Session.Query())
						require.Equal(t, stream.Desc.Medias, ctx.Session.Medias())

						// send RTCP packets directly to the session.
						// these are sent after the response, only if onPlay returns StatusOK.
						if ca.transport != "multicast" {
							err := ctx.Session.WritePacketRTCP(stream.Desc.Medias[0], &testRTCPPacket)
							require.NoError(t, err)
						}

						ctx.Session.OnPacketRTCPAny(func(medi *description.Media, pkt rtcp.Packet) {
							// ignore multicast loopback
							if ca.secure == "unsecure" && ca.transport == "multicast" && counter.Add(1) > 1 {
								return
							}

							require.Equal(t, stream.Desc.Medias[0], medi)
							require.Equal(t, &testRTCPPacket, pkt)
							close(framesReceived)
						})

						// the session is added to the stream only after onPlay returns
						// with StatusOK; therefore we must wait before calling
						// ServerStream.WritePacket*()
						go func() {
							time.Sleep(500 * time.Millisecond)
							err := stream.WritePacketRTCP(stream.Desc.Medias[0], &testRTCPPacket)
							require.NoError(t, err)
							err = stream.WritePacketRTP(stream.Desc.Medias[0], &testRTPPacket)
							require.NoError(t, err)
						}()

						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
					onGetParameter: func(_ *gortsplib.ServerHandlerOnGetParameterCtx) (*base.Response, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: listenIP + ":8554",
			}

			switch ca.transport {
			case "udp":
				s.UDPRTPAddress = "127.0.0.1:8000"
				s.UDPRTCPAddress = "127.0.0.1:8001"

			case "multicast":
				s.MulticastIPRange = "224.1.0.0/16"
				s.MulticastRTPPort = 8000
				s.MulticastRTCPPort = 8001
			}

			if ca.scheme == "rtsps" {
				cert, err := tls.X509KeyPair(serverCert, serverKey)
				require.NoError(t, err)
				s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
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

			nconn, err := net.Dial("tcp", listenIP+":8554")
			require.NoError(t, err)

			nconn = func() net.Conn {
				if ca.scheme == "rtsps" {
					return tls.Client(nconn, &tls.Config{InsecureSkipVerify: true})
				}
				return nconn
			}()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			<-nconnOpened

			desc := doDescribe(t, conn, false)

			if ca.secure == "secure" {
				require.Equal(t, headers.TransportProfileSAVP, desc.Medias[0].Profile)
				require.NotEmpty(t, desc.Medias[0].KeyMgmtMikey)
			}

			inTH := &headers.Transport{
				Mode: new(headers.TransportModePlay),
			}

			switch ca.transport {
			case "udp":
				inTH.Delivery = new(headers.TransportDeliveryUnicast)
				inTH.Protocol = headers.TransportProtocolUDP
				inTH.ClientPorts = &[2]int{35466, 35467}

			case "multicast":
				inTH.Delivery = new(headers.TransportDeliveryMulticast)
				inTH.Protocol = headers.TransportProtocolUDP

			case "tcp":
				inTH.Delivery = new(headers.TransportDeliveryUnicast)
				inTH.Protocol = headers.TransportProtocolTCP
				inTH.InterleavedIDs = &[2]int{5, 6} // odd value
			}

			h := base.Header{
				"CSeq": base.HeaderValue{"1"},
			}

			var srtpOutCtx *srtpcontext.Context

			if ca.secure == "secure" {
				inTH.Profile = headers.TransportProfileSAVP

				key := make([]byte, srtpcontext.KeyLength)
				_, err = rand.Read(key)
				require.NoError(t, err)

				srtpOutCtx = &srtpcontext.Context{
					Key:   key,
					SSRCs: []uint32{2345423},
				}
				err = srtpOutCtx.Initialize()
				require.NoError(t, err)

				var mikeyMsg *mikey.Message
				mikeyMsg, err = srtpOutCtx.ToMIKEY()
				require.NoError(t, err)

				var enc base.HeaderValue
				enc, err = headers.KeyMgmt{
					URL:          mediaURL(t, desc.BaseURL, desc.Medias[0]).String(),
					MikeyMessage: mikeyMsg,
				}.Marshal()
				require.NoError(t, err)
				h["KeyMgmt"] = enc
			}

			h["Transport"] = inTH.Marshal()

			res, err := writeReqReadRes(conn, base.Request{
				Method: base.Setup,
				URL:    mediaURL(t, desc.BaseURL, desc.Medias[0]),
				Header: h,
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusOK, res.StatusCode)

			var th headers.Transport
			err = th.Unmarshal(res.Header["Transport"])
			require.NoError(t, err)

			var srtpInCtx *srtpcontext.Context

			if ca.secure == "secure" {
				require.Equal(t, headers.TransportProfileSAVP, th.Profile)

				var keyMgmt headers.KeyMgmt
				err = keyMgmt.Unmarshal(res.Header["KeyMgmt"])
				require.NoError(t, err)

				pl1, _ := mikeyGetPayload[*mikey.PayloadKEMAC](keyMgmt.MikeyMessage)
				pl2, _ := mikeyGetPayload[*mikey.PayloadKEMAC](desc.Medias[0].KeyMgmtMikey)
				require.Equal(t, pl1, pl2)

				srtpInCtx = &srtpcontext.Context{}
				err = srtpInCtx.FromMIKEY(keyMgmt.MikeyMessage)
				require.NoError(t, err)
			}

			var l1 net.PacketConn
			var l2 net.PacketConn

			switch ca.transport {
			case "udp":
				require.Equal(t, headers.TransportProtocolUDP, th.Protocol)
				require.Equal(t, headers.TransportDeliveryUnicast, *th.Delivery)

				l1, err = net.ListenPacket("udp", listenIP+":35466")
				require.NoError(t, err)
				defer l1.Close()

				l2, err = net.ListenPacket("udp", listenIP+":35467")
				require.NoError(t, err)
				defer l2.Close()

			case "multicast": //nolint:dupl
				require.Equal(t, headers.TransportProtocolUDP, th.Protocol)
				require.Equal(t, headers.TransportDeliveryMulticast, *th.Delivery)

				l1, err = net.ListenPacket("udp", "224.0.0.0:"+strconv.FormatInt(int64(th.Ports[0]), 10))
				require.NoError(t, err)
				defer l1.Close()

				p := ipv4.NewPacketConn(l1)

				var intfs []net.Interface
				intfs, err = net.Interfaces()
				require.NoError(t, err)

				for _, intf := range intfs {
					err = p.JoinGroup(&intf, &net.UDPAddr{IP: net.ParseIP(*th.Destination2)})
					require.NoError(t, err)
				}

				l2, err = net.ListenPacket("udp", "224.0.0.0:"+strconv.FormatInt(int64(th.Ports[1]), 10))
				require.NoError(t, err)
				defer l2.Close()

				p = ipv4.NewPacketConn(l2)

				intfs, err = net.Interfaces()
				require.NoError(t, err)

				for _, intf := range intfs {
					err = p.JoinGroup(&intf, &net.UDPAddr{IP: net.ParseIP(*th.Destination2)})
					require.NoError(t, err)
				}

			case "tcp":
				require.Equal(t, headers.TransportProtocolTCP, th.Protocol)
				require.Equal(t, headers.TransportDeliveryUnicast, *th.Delivery)
			}

			<-sessionOpened

			session := readSession(t, res)

			doPlay(t, conn, "rtsp://"+listenIP+":8554/teststream", session)

			// server -> client (direct)

			if ca.transport != "multicast" {
				var buf []byte

				switch ca.transport {
				case "udp":
					buf = make([]byte, 2048)
					var n int
					n, _, err = l2.ReadFrom(buf)
					require.NoError(t, err)
					buf = buf[:n]

				case "tcp":
					var f *base.InterleavedFrame
					f, err = conn.ReadInterleavedFrame()
					require.NoError(t, err)
					require.Equal(t, 6, f.Channel)
					buf = f.Payload
				}

				if ca.secure == "secure" {
					buf, err = srtpInCtx.DecryptRTCP(buf, buf, nil)
					require.NoError(t, err)
				}

				require.Equal(t, testRTCPPacketMarshaled, buf)
			}

			// server -> client (through stream)

			var buf1 []byte
			var buf2 []byte

			switch ca.transport {
			case "udp", "multicast":
				buf1 = make([]byte, 2048)
				var n int
				n, _, err = l1.ReadFrom(buf1)
				require.NoError(t, err)
				buf1 = buf1[:n]

				buf2 = make([]byte, 2048)
				n, _, err = l2.ReadFrom(buf2)
				require.NoError(t, err)
				buf2 = buf2[:n]

			case "tcp":
				var f *base.InterleavedFrame
				f, err = conn.ReadInterleavedFrame()
				require.NoError(t, err)
				require.Equal(t, 6, f.Channel)
				buf2 = f.Payload

				f, err = conn.ReadInterleavedFrame()
				require.NoError(t, err)
				require.Equal(t, 5, f.Channel)
				buf1 = f.Payload
			}

			if ca.secure == "secure" {
				buf1, err = srtpInCtx.DecryptRTP(buf1, buf1, nil)
				require.NoError(t, err)
			}

			var pkt rtp.Packet
			err = pkt.Unmarshal(buf1)
			require.NoError(t, err)
			pkt.SSRC = testRTPPacket.SSRC
			require.Equal(t, testRTPPacket, pkt)

			if ca.secure == "secure" {
				buf2, err = srtpInCtx.DecryptRTCP(buf2, buf2, nil)
				require.NoError(t, err)
			}

			require.Equal(t, testRTCPPacketMarshaled, buf2)

			// client -> server

			buf := testRTCPPacketMarshaled

			if ca.secure == "secure" {
				encr := make([]byte, 2000)
				encr, err = srtpOutCtx.EncryptRTCP(encr, buf, nil)
				require.NoError(t, err)
				buf = encr
			}

			switch ca.transport {
			case "udp":
				_, err = l2.WriteTo(buf, &net.UDPAddr{
					IP:   net.ParseIP("127.0.0.1"),
					Port: th.ServerPorts[1],
				})
				require.NoError(t, err)

			case "multicast":
				_, err = l2.WriteTo(buf, &net.UDPAddr{
					IP:   net.ParseIP(*th.Destination2),
					Port: th.Ports[1],
				})
				require.NoError(t, err)

			case "tcp":
				err = conn.WriteInterleavedFrame(&base.InterleavedFrame{
					Channel: 6,
					Payload: buf,
				}, make([]byte, 1024))
				require.NoError(t, err)
			}

			<-framesReceived

			// ping

			switch ca.transport {
			case "udp", "multicast":
				// ping with OPTIONS
				res, err = writeReqReadRes(conn, base.Request{
					Method: base.Options,
					URL:    mustParseURL("rtsp://" + listenIP + ":8554/teststream"),
					Header: base.Header{
						"CSeq":    base.HeaderValue{"4"},
						"Session": base.HeaderValue{session},
					},
				})
				require.NoError(t, err)
				require.Equal(t, base.StatusOK, res.StatusCode)

				// ping with GET_PARAMETER
				res, err = writeReqReadRes(conn, base.Request{
					Method: base.GetParameter,
					URL:    mustParseURL("rtsp://" + listenIP + ":8554/teststream"),
					Header: base.Header{
						"CSeq":    base.HeaderValue{"5"},
						"Session": base.HeaderValue{session},
					},
				})
				require.NoError(t, err)
				require.Equal(t, base.StatusOK, res.StatusCode)
			}

			doTeardown(t, conn, "rtsp://"+listenIP+":8554/teststream", session)

			<-sessionClosed

			nconn.Close()
			<-nconnClosed
		})
	}
}

func TestServerPlayTimeout(t *testing.T) {
	for _, transport := range []string{
		"udp",
		"multicast",
		// there's no timeout when reading with TCP
	} {
		t.Run(transport, func(t *testing.T) {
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
						return &base.Response{
							StatusCode: base.StatusOK,
						}, stream, nil
					},
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				ReadTimeout: 1 * time.Second,
				IdleTimeout: 1 * time.Second,
				RTSPAddress: "localhost:8554",
			}

			switch transport {
			case "udp":
				s.UDPRTPAddress = "127.0.0.1:8000"
				s.UDPRTCPAddress = "127.0.0.1:8001"

			case "multicast":
				s.MulticastIPRange = "224.1.0.0/16"
				s.MulticastRTPPort = 8000
				s.MulticastRTCPPort = 8001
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
				Mode: new(headers.TransportModePlay),
			}

			switch transport {
			case "udp":
				inTH.Delivery = new(headers.TransportDeliveryUnicast)
				inTH.Protocol = headers.TransportProtocolUDP
				inTH.ClientPorts = &[2]int{35466, 35467}

			case "multicast":
				inTH.Delivery = new(headers.TransportDeliveryMulticast)
				inTH.Protocol = headers.TransportProtocolUDP
			}

			res, _ := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

			session := readSession(t, res)

			doPlay(t, conn, "rtsp://localhost:8554/teststream", session)

			<-sessionClosed
		})
	}
}

func TestServerPlayRTCPReport(t *testing.T) {
	for _, ca := range []string{"udp", "tcp", "multicast"} {
		t.Run(ca, func(t *testing.T) {
			var stream *gortsplib.ServerStream
			listenIP := "localhost"
			if ca == "multicast" {
				listenIP = multicastCapableIP(t)
			}

			var curTime time.Time
			var curTimeMutex sync.Mutex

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
					onPlay: func(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
						return &base.Response{
							StatusCode: base.StatusOK,
						}, nil
					},
				},
				RTSPAddress: listenIP + ":8554",
				TimeNow: func() time.Time {
					curTimeMutex.Lock()
					defer curTimeMutex.Unlock()
					return curTime
				},
				SenderReportPeriod: 100 * time.Millisecond,
			}

			if ca == "multicast" {
				s.MulticastIPRange = "224.1.0.0/16"
				s.MulticastRTPPort = 8000
				s.MulticastRTCPPort = 8001
			} else {
				s.UDPRTPAddress = "127.0.0.1:8000"
				s.UDPRTCPAddress = "127.0.0.1:8001"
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

			nconn, err := net.Dial("tcp", listenIP+":8554")
			require.NoError(t, err)
			defer nconn.Close()
			conn := conn.NewConn(bufio.NewReader(nconn), nconn)

			desc := doDescribe(t, conn, false)

			inTH := &headers.Transport{
				Mode: new(headers.TransportModePlay),
			}

			switch ca {
			case "udp":
				inTH.Delivery = new(headers.TransportDeliveryUnicast)
				inTH.Protocol = headers.TransportProtocolUDP
				inTH.ClientPorts = &[2]int{35466, 35467}
			case "tcp":
				inTH.Delivery = new(headers.TransportDeliveryUnicast)
				inTH.Protocol = headers.TransportProtocolTCP
				inTH.InterleavedIDs = &[2]int{0, 1}
			default:
				inTH.Delivery = new(headers.TransportDeliveryMulticast)
				inTH.Protocol = headers.TransportProtocolUDP
			}

			res, th := doSetup(t, conn, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), inTH, "")

			var l1 net.PacketConn
			var l2 net.PacketConn
			switch ca {
			case "udp":
				l1, err = net.ListenPacket("udp", "localhost:35466")
				require.NoError(t, err)
				defer l1.Close()

				l2, err = net.ListenPacket("udp", "localhost:35467")
				require.NoError(t, err)
				defer l2.Close()

			case "multicast":
				l1, err = net.ListenPacket("udp", "224.0.0.0:"+strconv.FormatInt(int64(th.Ports[0]), 10))
				require.NoError(t, err)
				defer l1.Close()

				p := ipv4.NewPacketConn(l1)

				var intfs []net.Interface
				intfs, err = net.Interfaces()
				require.NoError(t, err)

				for _, intf := range intfs {
					err = p.JoinGroup(&intf, &net.UDPAddr{IP: net.ParseIP(*th.Destination2)})
					require.NoError(t, err)
				}

				l2, err = net.ListenPacket("udp", "224.0.0.0:"+strconv.FormatInt(int64(th.Ports[1]), 10))
				require.NoError(t, err)
				defer l2.Close()

				p = ipv4.NewPacketConn(l2)

				intfs, err = net.Interfaces()
				require.NoError(t, err)

				for _, intf := range intfs {
					err = p.JoinGroup(&intf, &net.UDPAddr{IP: net.ParseIP(*th.Destination2)})
					require.NoError(t, err)
				}
			}

			session := readSession(t, res)

			doPlay(t, conn, "rtsp://"+listenIP+":8554/teststream", session)

			curTimeMutex.Lock()
			curTime = time.Date(2014, 6, 7, 15, 0, 0, 0, time.UTC)
			curTimeMutex.Unlock()

			err = stream.WritePacketRTPWithNTP(
				stream.Desc.Medias[0],
				&rtp.Packet{
					Header: rtp.Header{
						Version:     2,
						PayloadType: 96,
						SSRC:        0x38F27A2F,
						Timestamp:   240000,
					},
					Payload: []byte{0x05}, // IDR
				},
				time.Date(2017, 8, 10, 12, 22, 0, 0, time.UTC))
			require.NoError(t, err)

			readRTCP := func() []byte {
				if ca == "udp" || ca == "multicast" {
					buf := make([]byte, 2048)
					n, _, err2 := l2.ReadFrom(buf)
					require.NoError(t, err2)
					return buf[:n]
				}

				for {
					f, err2 := conn.ReadInterleavedFrame()
					require.NoError(t, err2)
					if f.Channel == 1 { // skip the RTP packet
						return f.Payload
					}
				}
			}

			buf := readRTCP()
			packets, err := rtcp.Unmarshal(buf)
			require.NoError(t, err)
			require.Equal(t, []rtcp.Packet{
				&rtcp.SenderReport{
					SSRC:        packets[0].(*rtcp.SenderReport).SSRC,
					NTPTime:     ntp.Encode(time.Date(2017, 8, 10, 12, 22, 0, 0, time.UTC)),
					RTPTime:     240000,
					PacketCount: 1,
					OctetCount:  1,
				},
			}, packets)

			curTimeMutex.Lock()
			curTime = time.Date(2014, 6, 7, 15, 0, 30, 0, time.UTC)
			curTimeMutex.Unlock()

			buf = readRTCP()

			// the multicast listener can receive the initial sender report several times
			// because we've joined several interfaces, and because writing to some interfaces
			// (like docker0) might result in several packets being written anyway.
			if ca == "multicast" {
				for {
					var pkts []rtcp.Packet
					if pkts, err = rtcp.Unmarshal(buf); err == nil && len(pkts) > 0 {
						if sr, ok := pkts[0].(*rtcp.SenderReport); ok && sr.RTPTime != 240000 {
							break
						}
					}
					buf = readRTCP()
				}
			}

			packets, err = rtcp.Unmarshal(buf)
			require.NoError(t, err)
			require.Equal(t, []rtcp.Packet{
				&rtcp.SenderReport{
					SSRC:        packets[0].(*rtcp.SenderReport).SSRC,
					NTPTime:     ntp.Encode(time.Date(2017, 8, 10, 12, 22, 30, 0, time.UTC)),
					RTPTime:     240000 + 90000*30,
					PacketCount: 1,
					OctetCount:  1,
				},
			}, packets)

			doTeardown(t, conn, "rtsp://localhost:8554/teststream", session)
		})
	}
}

type multicastReader struct {
	nconn   net.Conn
	conn    *conn.Conn
	session string
}

func newMulticastReader(t *testing.T, rtspAddr string) (*multicastReader, *headers.Transport) {
	t.Helper()

	nconn, err := net.Dial("tcp", rtspAddr)
	require.NoError(t, err)

	c := conn.NewConn(bufio.NewReader(nconn), nconn)

	desc := doDescribe(t, c, false)

	res, th := doSetup(t, c, mediaURL(t, desc.BaseURL, desc.Medias[0]).String(), &headers.Transport{
		Mode:     new(headers.TransportModePlay),
		Delivery: new(headers.TransportDeliveryMulticast),
		Protocol: headers.TransportProtocolUDP,
	}, "")

	session := readSession(t, res)
	doPlay(t, c, "rtsp://"+rtspAddr+"/teststream", session)

	return &multicastReader{
		nconn:   nconn,
		conn:    c,
		session: session,
	}, th
}

func (r *multicastReader) leave(t *testing.T, rtspAddr string) {
	t.Helper()
	doTeardown(t, r.conn, "rtsp://"+rtspAddr+"/teststream", r.session)
	r.nconn.Close()
}

func listenMulticastRTCP(t *testing.T, th *headers.Transport) net.PacketConn {
	t.Helper()

	l, err := net.ListenPacket("udp", "224.0.0.0:"+strconv.FormatInt(int64(th.Ports[1]), 10))
	require.NoError(t, err)

	p := ipv4.NewPacketConn(l)

	intfs, err := net.Interfaces()
	require.NoError(t, err)

	for _, intf := range intfs {
		err = p.JoinGroup(&intf, &net.UDPAddr{IP: net.ParseIP(*th.Destination2)})
		require.NoError(t, err)
	}

	return l
}

func requireSignal(t *testing.T, ch chan struct{}, msg string) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal(msg)
	}
}

func TestServerPlayMulticastSameIPReaders(t *testing.T) {
	listenIP := multicastCapableIP(t)

	var stream *gortsplib.ServerStream
	var mutex sync.Mutex
	var rtcpReceived []chan struct{} // indexed by play order

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{StatusCode: base.StatusOK}, stream, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{StatusCode: base.StatusOK}, stream, nil
			},
			onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				ch := make(chan struct{}, 10)

				mutex.Lock()
				rtcpReceived = append(rtcpReceived, ch)
				mutex.Unlock()

				ctx.Session.OnPacketRTCPAny(func(_ *description.Media, _ rtcp.Packet) {
					ch <- struct{}{}
				})

				return &base.Response{StatusCode: base.StatusOK}, nil
			},
		},
		RTSPAddress:       listenIP + ":0",
		MulticastIPRange:  "224.1.0.0/16",
		MulticastRTPPort:  8000,
		MulticastRTCPPort: 8001,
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

	rtspAddr := s.NetListener().Addr().String()

	readerA, th := newMulticastReader(t, rtspAddr)
	readerB, _ := newMulticastReader(t, rtspAddr)
	defer readerB.nconn.Close()

	mutex.Lock()
	require.Len(t, rtcpReceived, 2)
	chA := rtcpReceived[0]
	chB := rtcpReceived[1]
	mutex.Unlock()

	// both readers share the same IP and send their feedback from the multicast RTCP port.
	feedback := listenMulticastRTCP(t, th)
	defer feedback.Close()

	sendFeedback := func() {
		_, err2 := feedback.WriteTo(testRTCPPacketMarshaled, &net.UDPAddr{
			IP:   net.ParseIP(*th.Destination2),
			Port: th.Ports[1],
		})
		require.NoError(t, err2)
	}

	sendFeedback()
	requireSignal(t, chA, "reader A did not receive RTCP")
	requireSignal(t, chB, "reader B did not receive RTCP")

	readerA.leave(t, rtspAddr)
	time.Sleep(200 * time.Millisecond)

	for len(chB) > 0 {
		<-chB
	}

	sendFeedback()
	requireSignal(t, chB, "reader B stopped receiving RTCP after reader A left")
}

func TestServerPlayIPv6Multicast(t *testing.T) {
	ip := multicastIPv6TestIP(t)
	ports := multicastIPv6TestPorts(t)
	const group = "ff15::676f:7274:7300"

	var stream *gortsplib.ServerStream
	ready := make(chan struct{})
	feedback := make(chan *description.Media, 1)
	s := &gortsplib.Server{
		RTSPAddress:        net.JoinHostPort(ip, "0"),
		MulticastIPRange:   group + "/127",
		MulticastRTPPort:   ports[0],
		MulticastRTCPPort:  ports[1],
		SenderReportPeriod: 100 * time.Millisecond,
		Handler: &testServerHandler{
			onDescribe: func(_ *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
				<-ready
				return &base.Response{StatusCode: base.StatusOK}, stream, nil
			},
			onSetup: func(_ *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				<-ready
				return &base.Response{StatusCode: base.StatusOK}, stream, nil
			},
			onPlay: func(ctx *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
				ctx.Session.OnPacketRTCPAny(func(medi *description.Media, pkt rtcp.Packet) {
					if _, ok := pkt.(*rtcp.ReceiverReport); ok {
						select {
						case feedback <- medi:
						default:
						}
					}
				})
				return &base.Response{StatusCode: base.StatusOK}, nil
			},
		},
	}
	require.NoError(t, s.Start())
	defer s.Close()

	media1, media2, media3 := *testH264Media, *testH264Media, *testH264Media
	const overrideGroup = "ff15::676f:7274:7310"
	stream = &gortsplib.ServerStream{
		Server: s,
		Desc:   &description.Session{Medias: []*description.Media{&media1, &media2, &media3}},
		MulticastParams: map[*description.Media]gortsplib.StreamMediaMulticastParams{
			&media3: {IP: net.ParseIP(overrideGroup), RTPPort: ports[0], RTCPPort: ports[1]},
		},
	}
	require.NoError(t, stream.Initialize())
	defer stream.Close()
	close(ready)

	port := s.NetListener().Addr().(*net.TCPAddr).Port
	u := &base.URL{Scheme: "rtsp", Host: net.JoinHostPort(ip, strconv.Itoa(port)), Path: "/teststream"}
	c := &gortsplib.Client{
		Scheme:               u.Scheme,
		Host:                 u.Host,
		Protocol:             new(gortsplib.ProtocolUDPMulticast),
		ReadTimeout:          3 * time.Second,
		ReceiverReportPeriod: 100 * time.Millisecond,
	}
	require.NoError(t, c.Start())
	defer c.Close()

	vlcURL := u.Clone()
	vlcURL.RawQuery = "vlcmulticast"
	_, res, err := c.Describe(vlcURL)
	require.NoError(t, err)
	require.Contains(t, string(res.Body), "c=IN IP6 "+group+"\r\n")

	desc, _, err := c.Describe(u)
	require.NoError(t, err)
	require.Len(t, desc.Medias, 3)
	for i, expectedGroup := range []string{"ff15::676f:7274:7301", group, overrideGroup} {
		res, err = c.Setup(desc.BaseURL, desc.Medias[i], 0, 0)
		require.NoError(t, err)
		var transport headers.Transport
		require.NoError(t, transport.Unmarshal(res.Header["Transport"]))
		require.Equal(t, new(expectedGroup), transport.Destination2)
		require.Equal(t, &ports, transport.Ports)
		require.Nil(t, transport.TTL)
	}

	rtpReceived := make(chan *description.Media, 1)
	senderReport := make(chan *description.Media, 1)
	c.OnPacketRTPAny(func(medi *description.Media, _ format.Format, _ *rtp.Packet) {
		select {
		case rtpReceived <- medi:
		default:
		}
	})
	c.OnPacketRTCPAny(func(medi *description.Media, pkt rtcp.Packet) {
		if _, ok := pkt.(*rtcp.SenderReport); ok {
			select {
			case senderReport <- medi:
			default:
			}
		}
	})
	_, err = c.Play(nil)
	require.NoError(t, err)

	require.NoError(t, stream.WritePacketRTP(&media3, &testRTPPacket))
	select {
	case media := <-rtpReceived:
		require.Same(t, desc.Medias[2], media)
	case <-time.After(2 * time.Second):
		t.Fatal("client did not receive multicast RTP")
	}
	select {
	case media := <-senderReport:
		require.Same(t, desc.Medias[2], media)
	case <-time.After(2 * time.Second):
		t.Fatal("client did not receive a multicast RTCP sender report")
	}
	select {
	case media := <-feedback:
		require.Same(t, &media3, media)
	case <-time.After(2 * time.Second):
		t.Fatal("server did not receive a multicast RTCP receiver report")
	}
}

func TestServerPlayMulticastParamsInvalid(t *testing.T) {
	const multicastIP = "239.255.0.1"
	s := &gortsplib.Server{
		RTSPAddress:       "127.0.0.1:0",
		MulticastIPRange:  multicastIP + "/32",
		MulticastRTPPort:  18000,
		MulticastRTCPPort: 18001,
	}
	require.NoError(t, s.Start())
	defer s.Close()

	for _, ca := range []struct {
		name  string
		ip    string
		ports [2]int
		err   string
	}{
		{
			name:  "missing IP",
			ports: [2]int{18000, 18001},
			err:   "multicast parameters require an IP and non-zero RTP and RTCP ports",
		},
		{
			name:  "unicast IP",
			ip:    "2001:db8::1",
			ports: [2]int{18000, 18001},
			err:   "invalid multicast IP: 2001:db8::1",
		},
		{
			name:  "link-local IPv6 multicast IP",
			ip:    "ff12::1",
			ports: [2]int{18000, 18001},
			err:   "IPv6 multicast IP must be within ff15::/16: ff12::1",
		},
		{
			name:  "permanent site-local IPv6 multicast IP",
			ip:    "ff05::1",
			ports: [2]int{18000, 18001},
			err:   "IPv6 multicast IP must be within ff15::/16: ff05::1",
		},
		{
			name:  "missing RTP port",
			ip:    multicastIP,
			ports: [2]int{0, 1},
			err:   "multicast parameters require an IP and non-zero RTP and RTCP ports",
		},
		{
			name:  "missing RTCP port",
			ip:    multicastIP,
			ports: [2]int{18000, 0},
			err:   "multicast parameters require an IP and non-zero RTP and RTCP ports",
		},
		{
			name:  "odd RTP port",
			ip:    multicastIP,
			ports: [2]int{18001, 18002},
			err:   "RTP port (18001) must be even",
		},
		{
			name:  "non-consecutive ports",
			ip:    multicastIP,
			ports: [2]int{18000, 18003},
			err:   "multicast RTP (18000) and RTCP (18003) ports must be consecutive",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			st := &gortsplib.ServerStream{
				Server: s,
				Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
				MulticastParams: map[*description.Media]gortsplib.StreamMediaMulticastParams{
					testH264Media: {IP: net.ParseIP(ca.ip), RTPPort: ca.ports[0], RTCPPort: ca.ports[1]},
				},
			}
			require.EqualError(t, st.Initialize(), ca.err)
		})
	}
}

func TestServerPlayMulticastIPReservations(t *testing.T) {
	for _, ca := range []struct {
		name        string
		ipv6        bool
		firstPorts  [2]int
		secondPorts [2]int
		setupError  string
	}{
		{
			name:       "pool exhaustion",
			setupError: "multicast IP range is exhausted",
		},
		{
			name:       "explicit then automatic on same ports",
			firstPorts: [2]int{18000, 18001},
			setupError: "multicast IP range is exhausted",
		},
		{
			name:        "automatic then explicit on same ports",
			secondPorts: [2]int{18000, 18001},
			setupError:  "multicast IP and RTP port are already in use",
		},
		{
			name:       "explicit then automatic on different ports",
			firstPorts: [2]int{18002, 18003},
		},
		{
			name:        "automatic then explicit on different ports",
			secondPorts: [2]int{18002, 18003},
		},
		{
			name:        "explicit then explicit on different ports",
			firstPorts:  [2]int{18000, 18001},
			secondPorts: [2]int{18002, 18003},
		},
		{
			name:       "IPv6 explicit then automatic on same ports",
			ipv6:       true,
			firstPorts: [2]int{18000, 18001},
			setupError: "multicast IP range is exhausted",
		},
		{
			name:        "IPv6 automatic then explicit on same ports",
			ipv6:        true,
			secondPorts: [2]int{18000, 18001},
			setupError:  "multicast IP and RTP port are already in use",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			listenIP, group, prefix := "127.0.0.1", "239.255.0.1", "/32"
			if ca.ipv6 {
				listenIP, group, prefix = multicastIPv6TestIP(t), "ff15::676f:7274:7301", "/128"
			}

			streams := make(map[string]*gortsplib.ServerStream)
			streamsReady := make(chan struct{})
			connErrors := make(chan error, 3)
			s := &gortsplib.Server{
				RTSPAddress:       net.JoinHostPort(listenIP, "0"),
				MulticastIPRange:  group + prefix,
				MulticastRTPPort:  18000,
				MulticastRTCPPort: 18001,
				Handler: &testServerHandler{
					onSetup: func(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
						<-streamsReady
						return &base.Response{StatusCode: base.StatusOK}, streams[ctx.Path], nil
					},
					onConnClose: func(ctx *gortsplib.ServerHandlerOnConnCloseCtx) {
						connErrors <- ctx.Error
					},
				},
			}
			require.NoError(t, s.Start())
			t.Cleanup(s.Close)

			for path, ports := range map[string][2]int{"/first": ca.firstPorts, "/second": ca.secondPorts} {
				stream := &gortsplib.ServerStream{
					Server: s,
					Desc:   &description.Session{Medias: []*description.Media{testH264Media}},
				}
				if ports != [2]int{} {
					stream.MulticastParams = map[*description.Media]gortsplib.StreamMediaMulticastParams{
						testH264Media: {IP: net.ParseIP(group), RTPPort: ports[0], RTCPPort: ports[1]},
					}
				}
				require.NoError(t, stream.Initialize())
				t.Cleanup(stream.Close)
				streams[path] = stream
			}
			close(streamsReady)

			port := s.NetListener().Addr().(*net.TCPAddr).Port
			addr := net.JoinHostPort(listenIP, strconv.Itoa(port))
			dial := func() *conn.Conn {
				nconn, err := net.DialTimeout("tcp", addr, time.Second)
				require.NoError(t, err)
				t.Cleanup(func() { nconn.Close() })
				require.NoError(t, nconn.SetDeadline(time.Now().Add(5*time.Second)))
				return conn.NewConn(bufio.NewReader(nconn), nconn)
			}
			transport := &headers.Transport{
				Protocol: headers.TransportProtocolUDP,
				Delivery: new(headers.TransportDeliveryMulticast),
			}
			firstURL := (&base.URL{Scheme: "rtsp", Host: addr, Path: "/first/trackID=0"}).String()
			secondURL := (&base.URL{Scheme: "rtsp", Host: addr, Path: "/second/trackID=0"}).String()
			_, th := doSetup(t, dial(), firstURL, transport, "")
			require.Equal(t, group, *th.Destination2)

			if ca.setupError == "" {
				_, th = doSetup(t, dial(), secondURL, transport, "")
				require.Equal(t, group, *th.Destination2)
				ports := ca.secondPorts
				if ports == [2]int{} {
					ports = [2]int{s.MulticastRTPPort, s.MulticastRTCPPort}
				}
				require.Equal(t, ports, *th.Ports)
				return
			}

			res, err := writeReqReadRes(dial(), base.Request{
				Method: base.Setup,
				URL:    mustParseURL(secondURL),
				Header: base.Header{
					"CSeq":      base.HeaderValue{"1"},
					"Transport": transport.Marshal(),
				},
			})
			require.NoError(t, err)
			require.Equal(t, base.StatusServiceUnavailable, res.StatusCode)
			select {
			case err = <-connErrors:
				require.EqualError(t, err, ca.setupError)
			case <-time.After(time.Second):
				t.Fatal("missing connection error")
			}

			streams["/first"].Close()

			_, th = doSetup(t, dial(), secondURL, transport, "")
			require.Equal(t, group, *th.Destination2)
		})
	}
}
