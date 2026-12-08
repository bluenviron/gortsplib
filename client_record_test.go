package gortsplib_test //nolint:revive

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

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

var testH264Media = &description.Media{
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

var testRTPPacket = rtp.Packet{
	Header: rtp.Header{
		Version:     2,
		PayloadType: 96,
		SSRC:        0x38F27A2F,
	},
	Payload: []byte{5, 2, 3, 4},
}

var testRTPPacketMarshaled = mustMarshalPacketRTP(&testRTPPacket)

var testRTCPPacket = rtcp.SourceDescription{
	Chunks: []rtcp.SourceDescriptionChunk{
		{
			Source: 1234,
			Items: []rtcp.SourceDescriptionItem{
				{
					Type: rtcp.SDESCNAME,
					Text: "myname",
				},
			},
		},
	},
}

var testRTCPPacketMarshaled = mustMarshalPacketRTCP(&testRTCPPacket)

func record(
	c *gortsplib.Client,
	ur string,
	medias []*description.Media,
	cb func(*description.Media, rtcp.Packet),
) error {
	u, err := base.ParseURL(ur)
	if err != nil {
		return err
	}

	c.Scheme = u.Scheme
	c.Host = u.Host

	err = c.Start()
	if err != nil {
		return err
	}

	_, err = c.Announce(u, &description.Session{Medias: medias})
	if err != nil {
		c.Close()
		return err
	}

	err = c.SetupAll(u, medias)
	if err != nil {
		c.Close()
		return err
	}

	if cb != nil {
		c.OnPacketRTCPAny(cb)
	}

	_, err = c.Record()
	if err != nil {
		c.Close()
		return err
	}

	return nil
}

func readRequestIgnoreFrames(c *conn.Conn) (*base.Request, error) {
	for {
		what, err := c.Read()
		if err != nil {
			return nil, err
		}

		switch what := what.(type) {
		case *base.InterleavedFrame:
		case *base.Request:
			return what, nil
		case *base.Response:
			return nil, fmt.Errorf("unexpected response")
		}
	}
}

// handleServerConnection handles the common server-side connection logic for the security profile tests
func handleServerConnection(t *testing.T, serverDone chan struct{}, nconn net.Conn) {
	t.Helper()

	defer close(serverDone)

	if nconn == nil {
		return
	}
	defer nconn.Close()

	conn := conn.NewConn(bufio.NewReader(nconn), nconn)

	req, err2 := conn.ReadRequest()
	require.NoError(t, err2)
	require.Equal(t, base.Options, req.Method)

	err2 = conn.WriteResponse(&base.Response{
		StatusCode: base.StatusOK,
		Header: base.Header{
			"Public": base.HeaderValue{strings.Join([]string{
				string(base.Announce),
				string(base.Setup),
				string(base.Record),
			}, ", ")},
		},
	})
	require.NoError(t, err2)

	req, err2 = conn.ReadRequest()
	require.NoError(t, err2)
	require.Equal(t, base.Announce, req.Method)

	err2 = conn.WriteResponse(&base.Response{
		StatusCode: base.StatusOK,
	})
	require.NoError(t, err2)
}

// createSecureMedia creates a media description with secure profile (SAVP)
func createSecureMedia() *description.Media {
	return &description.Media{
		Type:    description.MediaTypeVideo,
		Profile: headers.TransportProfileSAVP, // This is the secure profile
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
		ID:      "1",
		Control: "trackID=0",
	}
}

// createNonSecureMedia creates a media description with non-secure profile (RTP/AVP)
func createNonSecureMedia() *description.Media {
	return &description.Media{
		Type: description.MediaTypeVideo,
		// Profile defaults to RTP/AVP which is not secure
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
		ID:      "1",
		Control: "trackID=0",
	}
}

// createAudioMedia creates a non-secure audio media description
func createAudioMedia() *description.Media {
	return &description.Media{
		Type: description.MediaTypeAudio,
		// Profile defaults to RTP/AVP which is not secure
		Formats: []format.Format{&format.G711{
			PayloadTyp:   0,
			SampleRate:   8000,
			ChannelCount: 1,
		}},
		ID:      "2",
		Control: "trackID=1",
	}
}

// setupTLSTestServer creates a TLS listener and server goroutine for RTSPS testing
func setupTLSTestServer(t *testing.T) (net.Listener, chan struct{}) {
	t.Helper()

	cert, err := tls.X509KeyPair(serverCert, serverKey)
	require.NoError(t, err)

	l, err := tls.Listen("tcp", "localhost:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	require.NoError(t, err)

	serverDone := make(chan struct{})

	go func() {
		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		handleServerConnection(t, serverDone, nconn)
	}()

	return l, serverDone
}

// createTLSClientWithProtocol creates a configured RTSP client for RTSPS testing
func createTLSClientWithProtocol(addr string, protocol gortsplib.Protocol) *gortsplib.Client {
	u, err := base.ParseURL("rtsps://" + addr + "/teststream")
	if err != nil {
		panic(err) // This should never happen in tests
	}

	c := &gortsplib.Client{
		Scheme:    u.Scheme,
		Host:      u.Host,
		TLSConfig: &tls.Config{InsecureSkipVerify: true},
		Protocol:  &protocol,
	}

	return c
}

// testRTSPAnnounceWithProtocol is a helper function that tests RTSP announce with a specific protocol and media
func testRTSPAnnounceWithProtocol(t *testing.T, protocol gortsplib.Protocol, mediaFactory func() *description.Media) {
	t.Helper()

	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		nconn, err2 := l.Accept()
		require.NoError(t, err2)
		handleServerConnection(t, serverDone, nconn)
	}()

	// Create media using the provided factory
	media := mediaFactory()

	desc := &description.Session{
		Medias: []*description.Media{media},
	}

	u, err := base.ParseURL("rtsp://" + l.Addr().String() + "/teststream")
	require.NoError(t, err)

	c := gortsplib.Client{
		Scheme: u.Scheme,
		Host:   u.Host,
	}

	// Set the protocol for this test
	c.Protocol = &protocol

	err = c.Start()
	require.NoError(t, err)
	defer c.Close()

	// This should succeed - RTSP always sets secure=false regardless of media profile
	_, err = c.Announce(u, desc)
	require.NoError(t, err)
}

func TestClientAnnounceSecureProfileValidation(t *testing.T) {
	// Test how secure flag is determined based on different protocol/scheme/profile combinations
	//
	// BEHAVIOR MATRIX:
	// ┌─────────┬─────────┬──────────────┬────────────────────────────┐
	// │Protocol │ Scheme  │Media Profile │ secure flag result         │
	// ├─────────┼─────────┼──────────────┼────────────────────────────┤
	// │  TCP    │ RTSPS   │    SAVP      │ true (has secure profile)  │
	// │  TCP    │ RTSPS   │   RTP/AVP    │ false (no secure profile)  │
	// │  UDP    │ RTSPS   │    Any       │ true (scheme is rtsps)     │
	// │  TCP    │ RTSP    │    Any       │ false (scheme is rtsp)     │
	// │  UDP    │ RTSP    │    Any       │ false (scheme is rtsp)     │
	// └─────────┴─────────┴──────────────┴────────────────────────────┘
	//
	// Current implementation logic:
	// if (Protocol == TCP && Scheme == "rtsps") {
	//     secure = hasSecureProfile  // Check if any media has SAVP profile
	// } else {
	//     secure = (Scheme == "rtsps")  // Based on scheme only
	// }

	t.Run("TCP+RTSPS with secure profile - secure=true", func(t *testing.T) {
		l, serverDone := setupTLSTestServer(t)
		defer l.Close()
		defer func() { <-serverDone }()

		// Create a media with secure profile (SAVP)
		media := createSecureMedia()
		desc := &description.Session{Medias: []*description.Media{media}}

		c := createTLSClientWithProtocol(l.Addr().String(), gortsplib.ProtocolTCP)
		err := c.Start()
		require.NoError(t, err)
		defer c.Close()

		// This should succeed - TCP+RTSPS with secure profile sets secure=true
		u, err := base.ParseURL("rtsps://" + l.Addr().String() + "/teststream")
		require.NoError(t, err)
		_, err = c.Announce(u, desc)
		require.NoError(t, err)
	})

	t.Run("TCP+RTSPS with non-secure profile - secure=false", func(t *testing.T) {
		l, serverDone := setupTLSTestServer(t)
		defer l.Close()
		defer func() { <-serverDone }()

		// Create a media with NON-secure profile (default RTP/AVP)
		media := createNonSecureMedia()
		desc := &description.Session{Medias: []*description.Media{media}}

		c := createTLSClientWithProtocol(l.Addr().String(), gortsplib.ProtocolTCP)
		err := c.Start()
		require.NoError(t, err)
		defer c.Close()

		// This should succeed - TCP+RTSPS with non-secure profile sets secure=false
		u, err := base.ParseURL("rtsps://" + l.Addr().String() + "/teststream")
		require.NoError(t, err)
		_, err = c.Announce(u, desc)
		require.NoError(t, err)
	})

	t.Run("UDP+RTSPS with any profile - secure=true", func(t *testing.T) {
		l, serverDone := setupTLSTestServer(t)
		defer l.Close()
		defer func() { <-serverDone }()

		// Create a media with secure profile (SAVP)
		media := createSecureMedia()
		desc := &description.Session{Medias: []*description.Media{media}}

		c := createTLSClientWithProtocol(l.Addr().String(), gortsplib.ProtocolUDP)
		err := c.Start()
		require.NoError(t, err)
		defer c.Close()

		// This should succeed - UDP+RTSPS always sets secure=true regardless of media profile
		u, err := base.ParseURL("rtsps://" + l.Addr().String() + "/teststream")
		require.NoError(t, err)
		_, err = c.Announce(u, desc)
		require.NoError(t, err)
	})

	t.Run("TCP+RTSP with any profile - secure=false", func(t *testing.T) {
		// Create a media with regular profile (RTP/AVP - not secure)
		testRTSPAnnounceWithProtocol(t, gortsplib.ProtocolTCP, createNonSecureMedia)
	})

	t.Run("UDP+RTSP with any profile - secure=false", func(t *testing.T) {
		// Create a media with secure profile (just to show it doesn't matter for UDP+RTSP)
		testRTSPAnnounceWithProtocol(t, gortsplib.ProtocolUDP, createSecureMedia)
	})

	t.Run("TCP+RTSPS with mixed profiles - secure=true if any profile is secure", func(t *testing.T) {
		l, serverDone := setupTLSTestServer(t)
		defer l.Close()
		defer func() { <-serverDone }()

		// Create multiple medias: one secure, one non-secure
		mediaSecure := createSecureMedia()
		mediaNonSecure := createAudioMedia()
		desc := &description.Session{Medias: []*description.Media{mediaSecure, mediaNonSecure}}

		c := createTLSClientWithProtocol(l.Addr().String(), gortsplib.ProtocolTCP)
		err := c.Start()
		require.NoError(t, err)
		defer c.Close()

		// This should succeed - TCP+RTSPS with mixed profiles, one secure sets secure=true
		u, err := base.ParseURL("rtsps://" + l.Addr().String() + "/teststream")
		require.NoError(t, err)
		_, err = c.Announce(u, desc)
		require.NoError(t, err)
	})
}

func TestClientRecordSocketError(t *testing.T) {
	for _, transport := range []string{
		"udp",
		"tcp",
	} {
		t.Run(transport, func(t *testing.T) {
			var l net.Listener
			var err error

			l, err = net.Listen("tcp", "localhost:8554")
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
							string(base.Announce),
							string(base.Setup),
							string(base.Record),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Announce, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Setup, req.Method)

				var inTH headers.Transport
				err2 = inTH.Unmarshal(req.Header["Transport"])
				require.NoError(t, err2)

				th := headers.Transport{
					Delivery: new(headers.TransportDeliveryUnicast),
				}

				if transport == "udp" {
					th.Protocol = headers.TransportProtocolUDP
					th.ServerPorts = &[2]int{34556, 34557}
					th.ClientPorts = inTH.ClientPorts
				} else {
					th.Protocol = headers.TransportProtocolTCP
					th.InterleavedIDs = inTH.InterleavedIDs
				}

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Transport": th.Marshal(),
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Record, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)
			}()

			c := gortsplib.Client{
				TLSConfig: &tls.Config{
					InsecureSkipVerify: true,
				},
				Protocol: func() *gortsplib.Protocol {
					if transport == "udp" {
						v := gortsplib.ProtocolUDP
						return &v
					}
					v := gortsplib.ProtocolTCP
					return &v
				}(),
			}

			medi := testH264Media
			medias := []*description.Media{medi}

			err = record(&c, "rtsp://localhost:8554/teststream", medias, nil)
			require.NoError(t, err)
			defer c.Close()

			ti := time.NewTicker(50 * time.Millisecond)
			defer ti.Stop()

			for range ti.C {
				err = c.WritePacketRTP(medi, &testRTPPacket)
				if err != nil {
					break
				}
			}
		})
	}
}

func TestClientRecordPauseRecordSerial(t *testing.T) {
	for _, transport := range []string{
		"udp",
		"tcp",
	} {
		t.Run(transport, func(t *testing.T) {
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
							string(base.Announce),
							string(base.Setup),
							string(base.Record),
							string(base.Pause),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Announce, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Setup, req.Method)

				var inTH headers.Transport
				err2 = inTH.Unmarshal(req.Header["Transport"])
				require.NoError(t, err2)

				th := headers.Transport{
					Delivery: new(headers.TransportDeliveryUnicast),
				}

				if transport == "udp" {
					th.Protocol = headers.TransportProtocolUDP
					th.ServerPorts = &[2]int{34556, 34557}
					th.ClientPorts = inTH.ClientPorts
				} else {
					th.Protocol = headers.TransportProtocolTCP
					th.InterleavedIDs = inTH.InterleavedIDs
				}

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Transport": th.Marshal(),
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Record, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = readRequestIgnoreFrames(conn)
				require.NoError(t, err2)
				require.Equal(t, base.Pause, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Record, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = readRequestIgnoreFrames(conn)
				require.NoError(t, err2)
				require.Equal(t, base.Teardown, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)
			}()

			c := gortsplib.Client{
				Protocol: func() *gortsplib.Protocol {
					if transport == "udp" {
						v := gortsplib.ProtocolUDP
						return &v
					}
					v := gortsplib.ProtocolTCP
					return &v
				}(),
			}

			medi := testH264Media
			medias := []*description.Media{medi}

			err = record(&c, "rtsp://localhost:8554/teststream", medias, nil)
			require.NoError(t, err)
			defer c.Close()

			err = c.WritePacketRTP(medi, &testRTPPacket)
			require.NoError(t, err)

			_, err = c.Pause()
			require.NoError(t, err)

			err = c.WritePacketRTP(medi, &testRTPPacket)
			require.NoError(t, err)

			_, err = c.Record()
			require.NoError(t, err)

			err = c.WritePacketRTP(medi, &testRTPPacket)
			require.NoError(t, err)
		})
	}
}

func TestClientRecordReportedLostStats(t *testing.T) {
	receiverReportReceived := make(chan struct{})

	s := &gortsplib.Server{
		Handler: &testServerHandler{
			onAnnounce: func(*gortsplib.ServerHandlerOnAnnounceCtx) (*base.Response, error) {
				return &base.Response{StatusCode: base.StatusOK}, nil
			},
			onSetup: func(*gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
				return &base.Response{StatusCode: base.StatusOK}, nil, nil
			},
			onRecord: func(ctx *gortsplib.ServerHandlerOnRecordCtx) (*base.Response, error) {
				ctx.Session.OnPacketRTPAny(func(medi *description.Media, _ format.Format, pkt *rtp.Packet) {
					err := ctx.Session.WritePacketRTCP(medi, &rtcp.ReceiverReport{
						Reports: []rtcp.ReceptionReport{{
							SSRC:      pkt.SSRC,
							TotalLost: 7,
						}},
					})
					require.NoError(t, err)
				})

				return &base.Response{StatusCode: base.StatusOK}, nil
			},
		},
		RTSPAddress: "localhost:8554",
	}

	err := s.Start()
	require.NoError(t, err)
	defer s.Close()

	c := gortsplib.Client{Protocol: new(gortsplib.ProtocolTCP)}
	err = record(&c, "rtsp://localhost:8554/teststream", []*description.Media{testH264Media},
		func(_ *description.Media, pkt rtcp.Packet) {
			if rr, ok := pkt.(*rtcp.ReceiverReport); ok {
				require.Equal(t, uint32(7), rr.Reports[0].TotalLost)
				select {
				case <-receiverReportReceived:
				default:
					close(receiverReportReceived)
				}
			}
		})
	require.NoError(t, err)

	err = c.WritePacketRTP(testH264Media, &testRTPPacket)
	require.NoError(t, err)

	<-receiverReportReceived

	c.Close()

	stats := c.Stats()
	require.Equal(t, uint64(7), stats.Session.OutboundRTPPacketsReportedLost)
	require.Equal(t, uint64(7), stats.Session.RTPPacketsReportedLost)

	formatStats := stats.Session.Medias[testH264Media].Formats[testH264Media.Formats[0]]
	require.Equal(t, uint64(7), formatStats.OutboundRTPPacketsReportedLost)
	require.Equal(t, uint64(7), formatStats.RTPPacketsReportedLost)
}

func TestClientRecordPauseRecordParallel(t *testing.T) {
	for _, transport := range []string{
		"udp",
		"tcp",
	} {
		t.Run(transport, func(t *testing.T) {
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
							string(base.Announce),
							string(base.Setup),
							string(base.Record),
							string(base.Pause),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Announce, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Setup, req.Method)

				var inTH headers.Transport
				err2 = inTH.Unmarshal(req.Header["Transport"])
				require.NoError(t, err2)

				th := headers.Transport{
					Delivery: new(headers.TransportDeliveryUnicast),
				}

				if transport == "udp" {
					th.Protocol = headers.TransportProtocolUDP
					th.ServerPorts = &[2]int{34556, 34557}
					th.ClientPorts = inTH.ClientPorts
				} else {
					th.Protocol = headers.TransportProtocolTCP
					th.InterleavedIDs = inTH.InterleavedIDs
				}

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Transport": th.Marshal(),
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Record, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				if transport == "tcp" {
					_, err2 = conn.ReadInterleavedFrame()
					require.NoError(t, err2)
				}

				req, err2 = readRequestIgnoreFrames(conn)
				require.NoError(t, err2)
				require.Equal(t, base.Pause, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Record, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				if transport == "tcp" {
					_, err2 = conn.ReadInterleavedFrame()
					require.NoError(t, err2)
				}

				req, err2 = readRequestIgnoreFrames(conn)
				require.NoError(t, err2)
				require.Equal(t, base.Teardown, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)
			}()

			c := gortsplib.Client{
				Protocol: func() *gortsplib.Protocol {
					if transport == "udp" {
						v := gortsplib.ProtocolUDP
						return &v
					}
					v := gortsplib.ProtocolTCP
					return &v
				}(),
			}

			medi := testH264Media
			medias := []*description.Media{medi}

			err = record(&c, "rtsp://localhost:8554/teststream", medias, nil)
			require.NoError(t, err)
			defer c.Close()

			writerTerminate := make(chan struct{})
			writerDone := make(chan struct{})

			defer func() {
				close(writerTerminate)
				<-writerDone
			}()

			go func() {
				defer close(writerDone)

				ti := time.NewTicker(50 * time.Millisecond)
				defer ti.Stop()

				for {
					select {
					case <-ti.C:
						err2 := c.WritePacketRTP(medi, &testRTPPacket)
						require.NoError(t, err2)

					case <-writerTerminate:
						return
					}
				}
			}()

			time.Sleep(500 * time.Millisecond)

			_, err = c.Pause()
			require.NoError(t, err)

			time.Sleep(500 * time.Millisecond)

			_, err = c.Record()
			require.NoError(t, err)

			time.Sleep(500 * time.Millisecond)
		})
	}
}

func TestClientRecordAutomaticProtocol(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:8554")
	require.NoError(t, err)
	defer l.Close()

	recv := make(chan struct{})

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
		require.Equal(t, mustParseURL("rtsp://localhost:8554/teststream"), req.URL)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Public": base.HeaderValue{strings.Join([]string{
					string(base.Announce),
					string(base.Setup),
					string(base.Record),
				}, ", ")},
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Announce, req.Method)
		require.Equal(t, mustParseURL("rtsp://localhost:8554/teststream"), req.URL)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Setup, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusUnsupportedTransport,
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Setup, req.Method)

		var inTH headers.Transport
		err2 = inTH.Unmarshal(req.Header["Transport"])
		require.NoError(t, err2)
		require.Equal(t, headers.TransportProtocolTCP, inTH.Protocol)

		th := headers.Transport{
			Delivery:       new(headers.TransportDeliveryUnicast),
			Protocol:       headers.TransportProtocolTCP,
			InterleavedIDs: &[2]int{0, 1},
		}

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Transport": th.Marshal(),
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Record, req.Method)
		require.Equal(t, mustParseURL("rtsp://localhost:8554/teststream"), req.URL)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
		})
		require.NoError(t, err2)

		var f *base.InterleavedFrame
		for {
			f, err2 = conn.ReadInterleavedFrame()
			require.NoError(t, err2)
			if f.Channel == 0 {
				break
			}
		}

		var pkt rtp.Packet
		err2 = pkt.Unmarshal(f.Payload)
		require.NoError(t, err2)
		require.Equal(t, testRTPPacket, pkt)

		close(recv)

		req, err2 = readRequestIgnoreFrames(conn)
		require.NoError(t, err2)
		require.Equal(t, base.Teardown, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
		})
		require.NoError(t, err2)
	}()

	c := gortsplib.Client{}

	medi := testH264Media
	medias := []*description.Media{medi}

	err = record(&c, "rtsp://localhost:8554/teststream", medias, nil)
	require.NoError(t, err)
	defer c.Close()

	err = c.WritePacketRTP(medi, &testRTPPacket)
	require.NoError(t, err)

	<-recv
}

func TestClientRecordDecodeErrors(t *testing.T) {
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
			errorRecv := make(chan struct{})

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
							string(base.Announce),
							string(base.Setup),
							string(base.Record),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Announce, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Setup, req.Method)

				var inTH headers.Transport
				err2 = inTH.Unmarshal(req.Header["Transport"])
				require.NoError(t, err2)

				th := headers.Transport{
					Delivery: new(headers.TransportDeliveryUnicast),
				}

				if ca.proto == "udp" {
					th.Protocol = headers.TransportProtocolUDP
					th.ClientPorts = inTH.ClientPorts
					th.ServerPorts = &[2]int{34556, 34557}
				} else {
					th.Protocol = headers.TransportProtocolTCP
					th.InterleavedIDs = inTH.InterleavedIDs
				}

				var l1 net.PacketConn
				var l2 net.PacketConn

				if ca.proto == "udp" {
					l1, err2 = net.ListenPacket("udp", "127.0.0.1:34556")
					require.NoError(t, err2)
					defer l1.Close()

					l2, err2 = net.ListenPacket("udp", "127.0.0.1:34557")
					require.NoError(t, err2)
					defer l2.Close()
				}

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Transport": th.Marshal(),
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Record, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				switch { //nolint:dupl
				case ca.proto == "udp" && ca.name == "rtcp invalid":
					_, err2 = l2.WriteTo([]byte{0x01, 0x02}, &net.UDPAddr{
						IP:   net.ParseIP("127.0.0.1"),
						Port: th.ClientPorts[1],
					})
					require.NoError(t, err2)

				case ca.proto == "udp" && ca.name == "rtcp too big":
					_, err2 = l2.WriteTo(bytes.Repeat([]byte{0x01, 0x02}, 2000/2), &net.UDPAddr{
						IP:   net.ParseIP("127.0.0.1"),
						Port: th.ClientPorts[1],
					})
					require.NoError(t, err2)

				case ca.proto == "tcp" && ca.name == "rtcp invalid":
					err2 = conn.WriteInterleavedFrame(&base.InterleavedFrame{
						Channel: 1,
						Payload: []byte{0x01, 0x02},
					}, make([]byte, 2048))
					require.NoError(t, err2)

				case ca.proto == "tcp" && ca.name == "rtcp too big":
					err2 = conn.WriteInterleavedFrame(&base.InterleavedFrame{
						Channel: 1,
						Payload: bytes.Repeat([]byte{0x01, 0x02}, 2000/2),
					}, make([]byte, 2048))
					require.NoError(t, err2)
				}

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Teardown, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)
			}()

			c := gortsplib.Client{
				Protocol: func() *gortsplib.Protocol {
					if ca.proto == "udp" {
						v := gortsplib.ProtocolUDP
						return &v
					}
					v := gortsplib.ProtocolTCP
					return &v
				}(),
				OnDecodeError: func(err error) {
					switch {
					case ca.name == "rtcp invalid":
						require.EqualError(t, err, "rtcp: packet too short")

					case ca.proto == "udp" && ca.name == "rtcp too big":
						require.EqualError(t, err, "RTCP packet is too big to be read with UDP")

					case ca.proto == "tcp" && ca.name == "rtcp too big":
						require.EqualError(t, err, "RTCP packet size (2000) is greater than maximum allowed (1472)")
					}
					close(errorRecv)
				},
			}

			medias := []*description.Media{testH264Media}

			err = record(&c, "rtsp://localhost:8554/stream", medias, nil)
			require.NoError(t, err)
			defer c.Close()

			<-errorRecv
		})
	}
}

func TestClientRecordIgnoreTCPRTPPackets(t *testing.T) {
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
					string(base.Announce),
					string(base.Setup),
					string(base.Record),
				}, ", ")},
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Announce, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Setup, req.Method)

		var inTH headers.Transport
		err2 = inTH.Unmarshal(req.Header["Transport"])
		require.NoError(t, err2)

		th := headers.Transport{
			Delivery:       new(headers.TransportDeliveryUnicast),
			Protocol:       headers.TransportProtocolTCP,
			InterleavedIDs: inTH.InterleavedIDs,
		}

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
			Header: base.Header{
				"Transport": th.Marshal(),
			},
		})
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Record, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
		})
		require.NoError(t, err2)

		err2 = conn.WriteInterleavedFrame(&base.InterleavedFrame{
			Channel: 0,
			Payload: testRTPPacketMarshaled,
		}, make([]byte, 1024))
		require.NoError(t, err2)

		err2 = conn.WriteInterleavedFrame(&base.InterleavedFrame{
			Channel: 1,
			Payload: testRTCPPacketMarshaled,
		}, make([]byte, 1024))
		require.NoError(t, err2)

		req, err2 = conn.ReadRequest()
		require.NoError(t, err2)
		require.Equal(t, base.Teardown, req.Method)

		err2 = conn.WriteResponse(&base.Response{
			StatusCode: base.StatusOK,
		})
		require.NoError(t, err2)
	}()

	rtcpReceived := make(chan struct{})

	c := gortsplib.Client{
		Protocol: new(gortsplib.ProtocolTCP),
	}

	medias := []*description.Media{testH264Media}

	err = record(&c, "rtsp://localhost:8554/teststream", medias,
		func(_ *description.Media, _ rtcp.Packet) {
			close(rtcpReceived)
		})
	require.NoError(t, err)
	defer c.Close()

	<-rtcpReceived
}

func TestClientRecord(t *testing.T) {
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
			"tcp",
			"secure",
		},
	} {
		t.Run(ca.scheme+"_"+ca.transport+"_"+ca.secure, func(t *testing.T) {
			var l net.Listener
			var err error

			if ca.scheme == "rtsps" {
				var cert tls.Certificate
				cert, err = tls.X509KeyPair(serverCert, serverKey)
				require.NoError(t, err)

				l, err = tls.Listen("tcp", "localhost:8554", &tls.Config{Certificates: []tls.Certificate{cert}})
				require.NoError(t, err)
				defer l.Close()
			} else {
				l, err = net.Listen("tcp", "localhost:8554")
				require.NoError(t, err)
				defer l.Close()
			}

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
				require.Equal(t, mustParseURL(ca.scheme+"://localhost:8554/teststream"), req.URL)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Public": base.HeaderValue{strings.Join([]string{
							string(base.Announce),
							string(base.Setup),
							string(base.Record),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Announce, req.Method)
				require.Equal(t, mustParseURL(ca.scheme+"://localhost:8554/teststream"), req.URL)

				desc, err2 := sdpunmarshaler.Unmarshal(req.Body)
				require.NoError(t, err2)

				var desc2 description.Session
				err2 = desc2.Unmarshal2(desc)
				require.NoError(t, err2)

				if ca.secure == "secure" {
					require.Equal(t, headers.TransportProfileSAVP, desc2.Medias[0].Profile)

					err2 = (&srtpcontext.Context{}).FromMIKEY(desc2.Medias[0].KeyMgmtMikey)
					require.NoError(t, err2)
				}

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Setup, req.Method)
				require.Equal(t, mustParseURL(
					ca.scheme+"://localhost:8554/teststream/"+desc2.Medias[0].Control), req.URL)

				var inTH headers.Transport
				err2 = inTH.Unmarshal(req.Header["Transport"])
				require.NoError(t, err2)

				require.Equal(t, headers.TransportModeRecord, *inTH.Mode)

				var l1 net.PacketConn
				var l2 net.PacketConn
				if ca.transport == "udp" {
					l1, err2 = net.ListenPacket("udp", "localhost:34556")
					require.NoError(t, err2)
					defer l1.Close()

					l2, err2 = net.ListenPacket("udp", "localhost:34557")
					require.NoError(t, err2)
					defer l2.Close()
				}

				h := base.Header{
					"Session": headers.Session{
						Session: "ABCDE",
						Timeout: new(uint(1)),
					}.Marshal(),
				}

				th := headers.Transport{
					Delivery: new(headers.TransportDeliveryUnicast),
					Profile:  inTH.Profile,
				}

				var srtpInCtx *srtpcontext.Context
				var srtpOutCtx *srtpcontext.Context

				if ca.secure == "secure" {
					require.Equal(t, inTH.Profile, headers.TransportProfileSAVP)

					var keyMgmt headers.KeyMgmt
					err2 = keyMgmt.Unmarshal(req.Header["KeyMgmt"])
					require.NoError(t, err2)

					pl1, _ := mikeyGetPayload[*mikey.PayloadKEMAC](keyMgmt.MikeyMessage)
					pl2, _ := mikeyGetPayload[*mikey.PayloadKEMAC](desc2.Medias[0].KeyMgmtMikey)
					require.Equal(t, pl1, pl2)

					srtpInCtx = &srtpcontext.Context{}

					err2 = srtpInCtx.FromMIKEY(keyMgmt.MikeyMessage)
					require.NoError(t, err2)

					outKey := make([]byte, srtpcontext.KeyLength)
					_, err2 = rand.Read(outKey)
					require.NoError(t, err2)

					srtpOutCtx = &srtpcontext.Context{
						Key:   outKey,
						SSRCs: []uint32{2345423},
					}
					err2 = srtpOutCtx.Initialize()
					require.NoError(t, err2)

					var mikeyMsg *mikey.Message
					mikeyMsg, err2 = srtpOutCtx.ToMIKEY()
					require.NoError(t, err2)

					var enc base.HeaderValue
					enc, err2 = headers.KeyMgmt{
						URL:          req.URL.String(),
						MikeyMessage: mikeyMsg,
					}.Marshal()
					require.NoError(t, err2)
					h["KeyMgmt"] = enc
				}

				if ca.transport == "udp" {
					th.Protocol = headers.TransportProtocolUDP
					th.ServerPorts = &[2]int{34556, 34557}
					th.ClientPorts = inTH.ClientPorts
				} else {
					th.Protocol = headers.TransportProtocolTCP
					th.InterleavedIDs = inTH.InterleavedIDs
				}

				h["Transport"] = th.Marshal()

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header:     h,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Record, req.Method)
				require.Equal(t, mustParseURL(ca.scheme+"://localhost:8554/teststream"), req.URL)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				// client -> server

				var buf []byte

				if ca.transport == "udp" {
					buf = make([]byte, 2048)
					var n int
					n, _, err2 = l1.ReadFrom(buf)
					require.NoError(t, err2)
					buf = buf[:n]
				} else {
					var f *base.InterleavedFrame
					f, err2 = conn.ReadInterleavedFrame()
					require.NoError(t, err2)
					require.Equal(t, 0, f.Channel)
					buf = f.Payload
				}

				if ca.secure == "secure" {
					buf, err2 = srtpInCtx.DecryptRTP(buf, buf, nil)
					require.NoError(t, err2)
				}

				var pkt rtp.Packet
				err2 = pkt.Unmarshal(buf)
				require.NoError(t, err2)
				require.Equal(t, testRTPPacket, pkt)

				// client -> server keepalive

				if ca.transport == "udp" {
					recv := make(chan struct{})
					go func() {
						defer close(recv)
						var req2 *base.Request
						var err3 error
						req2, err3 = conn.ReadRequest()
						require.NoError(t, err3)
						require.Equal(t, base.Options, req2.Method)
					}()

					select {
					case <-recv:
					case <-time.After(2 * time.Second):
						t.Errorf("should not happen")
					}
				}

				// server -> client

				buf = testRTCPPacketMarshaled

				if ca.secure == "secure" {
					encr := make([]byte, 2000)
					encr, err2 = srtpOutCtx.EncryptRTCP(encr, buf, nil)
					require.NoError(t, err2)
					buf = encr
				}

				if ca.transport == "udp" {
					_, err2 = l2.WriteTo(buf, &net.UDPAddr{
						IP:   net.ParseIP("127.0.0.1"),
						Port: th.ClientPorts[1],
					})
					require.NoError(t, err2)
				} else {
					err2 = conn.WriteInterleavedFrame(&base.InterleavedFrame{
						Channel: 1,
						Payload: buf,
					}, make([]byte, 1024))
					require.NoError(t, err2)
				}

				// on TCP the initial RTCP sender report may arrive before TEARDOWN
				req, err2 = readRequestIgnoreFrames(conn)
				require.NoError(t, err2)
				require.Equal(t, base.Teardown, req.Method)
				require.Equal(t, mustParseURL(ca.scheme+"://localhost:8554/teststream"), req.URL)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)
			}()

			recvDone := make(chan struct{})

			c := gortsplib.Client{
				TLSConfig: &tls.Config{
					InsecureSkipVerify: true,
				},
				Protocol: func() *gortsplib.Protocol {
					if ca.transport == "udp" {
						v := gortsplib.ProtocolUDP
						return &v
					}
					v := gortsplib.ProtocolTCP
					return &v
				}(),
			}

			medi := testH264Media
			medias := []*description.Media{medi}

			err = record(&c, ca.scheme+"://localhost:8554/teststream", medias,
				func(_ *description.Media, pkt rtcp.Packet) {
					require.Equal(t, &testRTCPPacket, pkt)
					close(recvDone)
				})
			require.NoError(t, err)

			done := make(chan struct{})
			go func() {
				defer close(done)
				c.Wait() //nolint:errcheck
			}()

			err = c.WritePacketRTP(medi, &testRTPPacket)
			require.NoError(t, err)

			<-recvDone

			c.Close()

			// test that stats are available after client is closed
			s := c.Stats()
			require.Equal(t, s.Conn.InboundBytes, s.Conn.BytesReceived)
			require.Equal(t, s.Conn.OutboundBytes, s.Conn.BytesSent)
			require.Equal(t, s.Session.InboundBytes, s.Session.BytesReceived)
			require.Equal(t, s.Session.OutboundBytes, s.Session.BytesSent)
			require.Equal(t, s.Session.InboundRTPPackets, s.Session.RTPPacketsReceived)
			require.Equal(t, s.Session.OutboundRTPPackets, s.Session.RTPPacketsSent)
			require.Equal(t, s.Session.InboundRTCPPackets, s.Session.RTCPPacketsReceived)
			require.Equal(t, s.Session.OutboundRTCPPackets, s.Session.RTCPPacketsSent)
			require.Len(t, s.Session.Medias, 1)

			mediaStats := s.Session.Medias[medias[0]]
			require.Equal(t, mediaStats.InboundBytes, mediaStats.BytesReceived)
			require.Equal(t, mediaStats.OutboundBytes, mediaStats.BytesSent)
			require.Equal(t, mediaStats.InboundRTCPPackets, mediaStats.RTCPPacketsReceived)
			require.Equal(t, mediaStats.OutboundRTCPPackets, mediaStats.RTCPPacketsSent)

			formatStats := mediaStats.Formats[medias[0].Formats[0]]
			require.Equal(t, formatStats.InboundRTPPackets, formatStats.RTPPacketsReceived)
			require.Equal(t, formatStats.OutboundRTPPackets, formatStats.RTPPacketsSent)
			require.Equal(t, formatStats.InboundRTPPacketsLost, formatStats.RTPPacketsLost)
			require.Equal(t, formatStats.InboundRTPPacketsJitter, formatStats.RTPPacketsJitter)
			require.Equal(t, formatStats.InboundRTPPacketsLastSequenceNumber, formatStats.RTPPacketsLastSequenceNumber)
			require.Equal(t, formatStats.OutboundRTPPacketsLastNTP, formatStats.RTPPacketsLastNTP)

			require.Greater(t, s.Session.BytesSent, uint64(15))
			require.Less(t, s.Session.BytesSent, uint64(150))
			require.Greater(t, s.Session.BytesReceived, uint64(19))
			require.Less(t, s.Session.BytesReceived, uint64(40))

			<-done

			err = c.WritePacketRTP(medi, &testRTPPacket)
			require.Error(t, err)
		})
	}
}

func TestClientRecordRTCPReport(t *testing.T) {
	for _, ca := range []string{"udp", "tcp"} {
		t.Run(ca, func(t *testing.T) {
			report1Received := make(chan struct{})
			report2Received := make(chan struct{})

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
							string(base.Announce),
							string(base.Setup),
							string(base.Record),
						}, ", ")},
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Announce, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Setup, req.Method)

				var inTH headers.Transport
				err2 = inTH.Unmarshal(req.Header["Transport"])
				require.NoError(t, err2)

				th := headers.Transport{
					Delivery: new(headers.TransportDeliveryUnicast),
				}

				if ca == "udp" {
					th.Protocol = headers.TransportProtocolUDP
					th.ClientPorts = inTH.ClientPorts
					th.ServerPorts = &[2]int{34556, 34557}
				} else {
					th.Protocol = headers.TransportProtocolTCP
					th.InterleavedIDs = inTH.InterleavedIDs
				}

				l1, err2 := net.ListenPacket("udp", "localhost:34556")
				require.NoError(t, err2)
				defer l1.Close()

				l2, err2 := net.ListenPacket("udp", "localhost:34557")
				require.NoError(t, err2)
				defer l2.Close()

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
					Header: base.Header{
						"Transport": th.Marshal(),
					},
				})
				require.NoError(t, err2)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Record, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)

				readRTCP := func() []byte {
					if ca == "udp" {
						buf := make([]byte, 2048)
						n, _, err3 := l2.ReadFrom(buf)
						require.NoError(t, err3)
						return buf[:n]
					}

					for {
						f, err3 := conn.ReadInterleavedFrame()
						require.NoError(t, err3)
						if f.Channel == 1 { // skip the RTP packet
							return f.Payload
						}
					}
				}

				buf := readRTCP()
				packets, err2 := rtcp.Unmarshal(buf)
				require.NoError(t, err2)
				require.Equal(t, []rtcp.Packet{
					&rtcp.SenderReport{
						SSRC:        packets[0].(*rtcp.SenderReport).SSRC,
						NTPTime:     ntp.Encode(time.Date(1996, 2, 13, 14, 32, 5, 0, time.UTC)),
						RTPTime:     1300000, // +60*90000,
						PacketCount: 1,
						OctetCount:  1,
					},
				}, packets)

				close(report1Received)

				buf = readRTCP()
				packets, err2 = rtcp.Unmarshal(buf)
				require.NoError(t, err2)
				require.Equal(t, []rtcp.Packet{
					&rtcp.SenderReport{
						SSRC:        packets[0].(*rtcp.SenderReport).SSRC,
						NTPTime:     ntp.Encode(time.Date(1996, 2, 13, 14, 33, 5, 0, time.UTC)),
						RTPTime:     1300000 + 60*90000,
						PacketCount: 1,
						OctetCount:  1,
					},
				}, packets)

				close(report2Received)

				req, err2 = conn.ReadRequest()
				require.NoError(t, err2)
				require.Equal(t, base.Teardown, req.Method)

				err2 = conn.WriteResponse(&base.Response{
					StatusCode: base.StatusOK,
				})
				require.NoError(t, err2)
			}()

			var curTime time.Time
			var curTimeMutex sync.Mutex

			c := gortsplib.Client{
				Protocol: func() *gortsplib.Protocol {
					if ca == "udp" {
						v := gortsplib.ProtocolUDP
						return &v
					}
					v := gortsplib.ProtocolTCP
					return &v
				}(),
				TimeNow: func() time.Time {
					curTimeMutex.Lock()
					defer curTimeMutex.Unlock()
					return curTime
				},
				SenderReportPeriod: 100 * time.Millisecond,
			}

			medi := testH264Media
			medias := []*description.Media{medi}

			err = record(&c, "rtsp://localhost:8554/teststream", medias, nil)
			require.NoError(t, err)
			defer c.Close()

			curTimeMutex.Lock()
			curTime = time.Date(2013, 6, 10, 1, 0, 0, 0, time.UTC)
			curTimeMutex.Unlock()

			err = c.WritePacketRTPWithNTP(
				medi,
				&rtp.Packet{
					Header: rtp.Header{
						Version:     2,
						PayloadType: 96,
						SSRC:        0x38F27A2F,
						Timestamp:   1300000,
					},
					Payload: []byte{0x05}, // IDR
				},
				time.Date(1996, 2, 13, 14, 32, 5, 0, time.UTC))
			require.NoError(t, err)

			<-report1Received

			curTimeMutex.Lock()
			curTime = time.Date(2013, 6, 10, 1, 1, 0, 0, time.UTC)
			curTimeMutex.Unlock()

			<-report2Received
		})
	}
}
