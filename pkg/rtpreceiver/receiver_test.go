package rtpreceiver_test

import (
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/rtpreceiver"
)

func TestErrorInvalidPeriod(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate: 90000,
		LocalSSRC: 0x65f83afb,
	}
	err := rr.Initialize()
	require.EqualError(t, err, "invalid Period")
}

func TestBufferSize(t *testing.T) {
	for _, ca := range []struct {
		name       string
		bufferSize int
		invalid    bool
	}{
		{name: "default"},
		{name: "one", bufferSize: 1},
		{name: "power of two", bufferSize: 32},
		{name: "not a power of two", bufferSize: 48, invalid: true},
	} {
		t.Run(ca.name, func(t *testing.T) {
			rr := &rtpreceiver.Receiver{
				UnrealiableTransport: true,
				BufferSize:           ca.bufferSize,
				Period:               time.Second,
			}
			err := rr.Initialize()
			if err == nil {
				t.Cleanup(rr.Close)
			}

			if ca.invalid {
				require.EqualError(t, err, "BufferSize must be a power of two")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestErrorDifferentSSRC(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate: 90000,
		LocalSSRC: 0x65f83afb,
		Period:    500 * time.Millisecond,
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	rtpPkt := rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 945,
			Timestamp:      0xafb45733,
			SSRC:           1434523,
		},
		Payload: []byte("\x00\x00"),
	}
	ts := time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	rtpPkt = rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 945,
			Timestamp:      0xafb45733,
			SSRC:           754623214,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)
}

func TestStatsBeforeData(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate: 90000,
		LocalSSRC: 0x65f83afb,
		Period:    500 * time.Millisecond,
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	stats := rr.Stats()
	require.Nil(t, stats)
}

func TestStandard(t *testing.T) {
	for _, ca := range []string{
		"reliable",
		"unrealiable",
	} {
		t.Run(ca, func(t *testing.T) {
			pktGenerated := make(chan rtcp.Packet)

			rr := &rtpreceiver.Receiver{
				ClockRate:            90000,
				LocalSSRC:            0x65f83afb,
				UnrealiableTransport: ca == "unrealiable",
				Period:               500 * time.Millisecond,
				TimeNow: func() time.Time {
					return time.Date(2008, 0o5, 20, 22, 15, 22, 0, time.UTC)
				},
				WritePacketRTCP: func(pkt rtcp.Packet) {
					pktGenerated <- pkt
				},
			}
			err := rr.Initialize()
			require.NoError(t, err)
			defer rr.Close()

			rtpPkt := rtp.Packet{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 945,
					Timestamp:      0xafb45733,
					SSRC:           0xba9da416,
				},
				Payload: []byte("\x00\x00"),
			}
			ts := time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
			_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
			require.NoError(t, err)

			stats := rr.Stats()
			require.Equal(t, &rtpreceiver.Stats{
				Received:           1,
				LastRTP:            0xafb45733,
				LastSequenceNumber: 945,
				TotalReceived:      1,
				RemoteSSRC:         0xba9da416,
			}, stats)

			srPkt := rtcp.SenderReport{
				SSRC: 0xba9da416,
				NTPTime: func() uint64 {
					d := time.Date(2008, 5, 20, 22, 15, 20, 0, time.UTC)
					s := uint64(d.UnixNano()) + 2208988800*1000000000
					return (s/1000000000)<<32 | (s % 1000000000)
				}(),
				RTPTime:     0xafb45733,
				PacketCount: 714,
				OctetCount:  859127,
			}
			ts = time.Date(2008, 5, 20, 22, 15, 20, 0, time.UTC)
			rr.ProcessSenderReport(&srPkt, ts)

			stats = rr.Stats()
			require.Equal(t, &rtpreceiver.Stats{
				Received:           1,
				LastRTP:            0xafb45733,
				LastSequenceNumber: 945,
				LastNTP:            time.Date(2008, 5, 20, 22, 15, 20, 0, time.UTC).Local(),
				TotalReceived:      1,
				RemoteSSRC:         0xba9da416,
			}, stats)

			rtpPkt = rtp.Packet{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 946,
					Timestamp:      0xafb45733,
					SSRC:           0xba9da416,
				},
				Payload: []byte("\x00\x00"),
			}
			ts = time.Date(2008, 5, 20, 22, 15, 20, 0, time.UTC)
			_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
			require.NoError(t, err)

			rtpPkt = rtp.Packet{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 947,
					Timestamp:      0xafb45733 + 90000,
					SSRC:           0xba9da416,
				},
				Payload: []byte("\x00\x00"),
			}
			ts = time.Date(2008, 0o5, 20, 22, 15, 21, 0, time.UTC)
			_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
			require.NoError(t, err)

			pkt := <-pktGenerated
			require.Equal(t, &rtcp.ReceiverReport{
				SSRC: 0x65f83afb,
				Reports: []rtcp.ReceptionReport{
					{
						SSRC:               0xba9da416,
						LastSequenceNumber: 947,
						LastSenderReport:   3422027776,
						Delay:              2 * 65536,
					},
				},
			}, pkt)

			stats = rr.Stats()
			require.Equal(t, &rtpreceiver.Stats{
				Received:           3,
				LastRTP:            2947921603,
				LastSequenceNumber: 947,
				LastNTP:            time.Date(2008, 5, 20, 22, 15, 21, 0, time.UTC).Local(),
				TotalReceived:      3,
				RemoteSSRC:         0xba9da416,
			}, stats)
		})
	}
}

func TestNoPackets(t *testing.T) {
	pktGenerated := make(chan rtcp.Packet)

	rr := &rtpreceiver.Receiver{
		ClockRate: 90000,
		LocalSSRC: 0x65f83afb,
		Period:    500 * time.Millisecond,
		TimeNow: func() time.Time {
			return time.Date(2008, 0o5, 20, 22, 15, 22, 0, time.UTC)
		},
		WritePacketRTCP: func(pkt rtcp.Packet) {
			pktGenerated <- pkt
		},
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	rtpPkt := rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 945,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts := time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	<-pktGenerated

	// do not send any packet here

	<-pktGenerated
}

func TestZeroClockRate(t *testing.T) {
	pktGenerated := make(chan rtcp.Packet)

	rr := &rtpreceiver.Receiver{
		ClockRate: 0,
		LocalSSRC: 0x65f83afb,
		Period:    500 * time.Millisecond,
		TimeNow: func() time.Time {
			return time.Date(2008, 0o5, 20, 22, 15, 22, 0, time.UTC)
		},
		WritePacketRTCP: func(pkt rtcp.Packet) {
			pktGenerated <- pkt
		},
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	stats := rr.Stats()
	require.Nil(t, stats)

	rtpPkt := rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 945,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts := time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	stats = rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           1,
		LastRTP:            0xafb45733,
		LastSequenceNumber: 945,
		TotalReceived:      1,
		RemoteSSRC:         0xba9da416,
	}, stats)

	srPkt := rtcp.SenderReport{
		SSRC:        0xba9da416,
		NTPTime:     0xe363887a17ced916,
		RTPTime:     0xafb45733,
		PacketCount: 714,
		OctetCount:  859127,
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	rr.ProcessSenderReport(&srPkt, ts)

	stats = rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           1,
		LastRTP:            0xafb45733,
		LastSequenceNumber: 945,
		TotalReceived:      1,
		RemoteSSRC:         0xba9da416,
	}, stats)

	rtpPkt = rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 946,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	rtpPkt = rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 947,
			Timestamp:      0xafb45733 + 90000,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 21, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	select {
	case <-pktGenerated:
		t.Error("should not happen")
	case <-time.After(500 * time.Millisecond):
	}

	stats = rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           3,
		LastRTP:            2947921603,
		LastSequenceNumber: 947,
		TotalReceived:      3,
		RemoteSSRC:         0xba9da416,
	}, stats)
}

func TestSequenceNumberOverflow(t *testing.T) {
	rtcpGenerated := make(chan struct{})

	rr := &rtpreceiver.Receiver{
		ClockRate: 90000,
		LocalSSRC: 0x65f83afb,
		Period:    250 * time.Millisecond,
		TimeNow: func() time.Time {
			return time.Date(2008, 0o5, 20, 22, 15, 21, 0, time.UTC)
		},
		WritePacketRTCP: func(pkt rtcp.Packet) {
			require.Equal(t, &rtcp.ReceiverReport{
				SSRC: 0x65f83afb,
				Reports: []rtcp.ReceptionReport{
					{
						SSRC:               0xba9da416,
						LastSequenceNumber: 1 << 16,
						LastSenderReport:   0x887a17ce,
						Delay:              1 * 65536,
					},
				},
			}, pkt)
			close(rtcpGenerated)
		},
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	time.Sleep(400 * time.Millisecond)

	srPkt := rtcp.SenderReport{
		SSRC:        0xba9da416,
		NTPTime:     0xe363887a17ced916,
		RTPTime:     1287981738,
		PacketCount: 714,
		OctetCount:  859127,
	}
	ts := time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	rr.ProcessSenderReport(&srPkt, ts)

	rtpPkt := rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 0xffff,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	rtpPkt = rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 0x0000,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	<-rtcpGenerated
}

func TestJitter(t *testing.T) {
	rtcpGenerated := make(chan struct{})

	rr := &rtpreceiver.Receiver{
		ClockRate: 90000,
		LocalSSRC: 0x65f83afb,
		Period:    500 * time.Millisecond,
		TimeNow: func() time.Time {
			return time.Date(2008, 0o5, 20, 22, 15, 22, 0, time.UTC)
		},
		WritePacketRTCP: func(pkt rtcp.Packet) {
			require.Equal(t, &rtcp.ReceiverReport{
				SSRC: 0x65f83afb,
				Reports: []rtcp.ReceptionReport{
					{
						SSRC:               0xba9da416,
						LastSequenceNumber: 948,
						LastSenderReport:   0x887a17ce,
						Delay:              2 * 65536,
						Jitter:             45000 / 16,
					},
				},
			}, pkt)
			close(rtcpGenerated)
		},
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	srPkt := rtcp.SenderReport{
		SSRC:        0xba9da416,
		NTPTime:     0xe363887a17ced916,
		RTPTime:     0xafb45733,
		PacketCount: 714,
		OctetCount:  859127,
	}
	ts := time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	rr.ProcessSenderReport(&srPkt, ts)

	rtpPkt := rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 946,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	rtpPkt = rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 947,
			Timestamp:      0xafb45733 + 45000,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 21, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	rtpPkt = rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 948,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 22, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, false)
	require.NoError(t, err)

	<-rtcpGenerated
}

func TestReliablePacketsLost(t *testing.T) {
	done := make(chan struct{})

	rr := &rtpreceiver.Receiver{
		ClockRate: 90000,
		LocalSSRC: 0x65f83afb,
		Period:    500 * time.Millisecond,
		TimeNow: func() time.Time {
			return time.Date(2008, 0o5, 20, 22, 15, 21, 0, time.UTC)
		},
		WritePacketRTCP: func(pkt rtcp.Packet) {
			require.Equal(t, &rtcp.ReceiverReport{
				SSRC: 0x65f83afb,
				Reports: []rtcp.ReceptionReport{
					{
						SSRC:               0xba9da416,
						LastSequenceNumber: 0x0122,
						LastSenderReport:   0x887a17ce,
						FractionLost: func() uint8 {
							v := float64(1) / 3
							return uint8(v * 256)
						}(),
						TotalLost: 1,
						Delay:     1 * 65536,
					},
				},
			}, pkt)
			close(done)
		},
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	srPkt := rtcp.SenderReport{
		SSRC:        0xba9da416,
		NTPTime:     0xe363887a17ced916,
		RTPTime:     1287981738,
		PacketCount: 714,
		OctetCount:  859127,
	}
	ts := time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	rr.ProcessSenderReport(&srPkt, ts)

	rtpPkt := rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 288,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	rtpPkt = rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 290,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	<-done

	stats := rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           2,
		Lost:               1,
		LastRTP:            0xafb45733,
		LastSequenceNumber: 290,
		LastNTP:            time.Date(2020, 11, 21, 17, 44, 36, 869277776, time.UTC).Local(),
		TotalReceived:      2,
		TotalLost:          1,
		RemoteSSRC:         0xba9da416,
	}, stats)
}

func TestReliableOverflowAndPacketsLost(t *testing.T) {
	done := make(chan struct{})

	rr := &rtpreceiver.Receiver{
		ClockRate: 90000,
		LocalSSRC: 0x65f83afb,
		Period:    500 * time.Millisecond,
		TimeNow: func() time.Time {
			return time.Date(2008, 0o5, 20, 22, 15, 21, 0, time.UTC)
		},
		WritePacketRTCP: func(pkt rtcp.Packet) {
			require.Equal(t, &rtcp.ReceiverReport{
				SSRC: 0x65f83afb,
				Reports: []rtcp.ReceptionReport{
					{
						SSRC:               0xba9da416,
						LastSequenceNumber: 1<<16 | 0x0002,
						LastSenderReport:   0x887a17ce,
						FractionLost: func() uint8 {
							v := float64(2) / 4
							return uint8(v * 256)
						}(),
						TotalLost: 2,
						Delay:     1 * 65536,
					},
				},
			}, pkt)
			close(done)
		},
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	srPkt := rtcp.SenderReport{
		SSRC:        0xba9da416,
		NTPTime:     0xe363887a17ced916,
		RTPTime:     1287981738,
		PacketCount: 714,
		OctetCount:  859127,
	}
	ts := time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	rr.ProcessSenderReport(&srPkt, ts)

	rtpPkt := rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 0xffff,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	rtpPkt = rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 0x0002,
			Timestamp:      0xafb45733,
			SSRC:           0xba9da416,
		},
		Payload: []byte("\x00\x00"),
	}
	ts = time.Date(2008, 0o5, 20, 22, 15, 20, 0, time.UTC)
	_, _, err = rr.ProcessPacket(&rtpPkt, ts, true)
	require.NoError(t, err)

	<-done

	stats := rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           2,
		Lost:               2,
		LastRTP:            0xafb45733,
		LastSequenceNumber: 2,
		LastNTP:            time.Date(2020, 11, 21, 17, 44, 36, 869277776, time.UTC).Local(),
		TotalReceived:      2,
		TotalLost:          2,
		RemoteSSRC:         stats.RemoteSSRC,
	}, stats)
}

func TestUnrealiableReorder(t *testing.T) {
	sequence := []struct {
		in  *rtp.Packet
		out []*rtp.Packet
	}{
		{
			// first packet
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65530,
				},
			},
			[]*rtp.Packet{{
				Header: rtp.Header{
					SequenceNumber: 65530,
				},
			}},
		},
		{
			// late duplicate
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65529,
				},
			},
			[]*rtp.Packet(nil),
		},
		{
			// ok
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65531,
				},
			},
			[]*rtp.Packet{{
				Header: rtp.Header{
					SequenceNumber: 65531,
				},
			}},
		},
		{
			// duplicated
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65531,
				},
			},
			[]*rtp.Packet(nil),
		},
		{
			// gap
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65535,
				},
			},
			[]*rtp.Packet(nil),
		},
		{
			// unordered
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65533,
					PayloadType:    96,
				},
			},
			[]*rtp.Packet(nil),
		},
		{
			// unordered + duplicated
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65533,
					PayloadType:    97,
				},
			},
			[]*rtp.Packet(nil),
		},
		{
			// unordered
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65532,
				},
			},
			[]*rtp.Packet{
				{
					Header: rtp.Header{
						SequenceNumber: 65532,
					},
				},
				{
					Header: rtp.Header{
						SequenceNumber: 65533,
						PayloadType:    96,
					},
				},
			},
		},
		{
			// unordered
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 65534,
				},
			},
			[]*rtp.Packet{
				{
					Header: rtp.Header{
						SequenceNumber: 65534,
					},
				},
				{
					Header: rtp.Header{
						SequenceNumber: 65535,
					},
				},
			},
		},
		{
			// overflow + gap
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 1,
				},
			},
			[]*rtp.Packet(nil),
		},
		{
			// unordered
			&rtp.Packet{
				Header: rtp.Header{
					SequenceNumber: 0,
				},
			},
			[]*rtp.Packet{
				{
					Header: rtp.Header{
						SequenceNumber: 0,
					},
				},
				{
					Header: rtp.Header{
						SequenceNumber: 1,
					},
				},
			},
		},
	}

	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		LocalSSRC:            0x65f83afb,
		UnrealiableTransport: true,
		Period:               500 * time.Millisecond,
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	for sequenceNumber := uint16(65490); sequenceNumber < 65530; sequenceNumber++ {
		var out []*rtp.Packet
		var missing uint64
		out, missing, err = rr.ProcessPacket(&rtp.Packet{
			Header: rtp.Header{
				SequenceNumber: sequenceNumber,
			},
		}, time.Time{}, true)
		require.NoError(t, err)
		require.Equal(t, []*rtp.Packet{{
			Header: rtp.Header{
				SequenceNumber: sequenceNumber,
			},
		}}, out)
		require.Equal(t, uint64(0), missing)
	}

	for _, entry := range sequence {
		var out []*rtp.Packet
		var missing uint64
		out, missing, err = rr.ProcessPacket(entry.in, time.Time{}, true)
		require.NoError(t, err)
		require.Equal(t, entry.out, out)
		require.Equal(t, uint64(0), missing)
	}

	stats := rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           48,
		LastRTP:            0,
		LastSequenceNumber: 1,
		TotalReceived:      48,
	}, stats)
}

func TestUnrealiableBufferFull(t *testing.T) {
	rtcpReceived := make(chan struct{})

	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		LocalSSRC:            0x65f83afb,
		UnrealiableTransport: true,
		Period:               500 * time.Millisecond,
		WritePacketRTCP: func(p rtcp.Packet) {
			require.Equal(t, &rtcp.ReceiverReport{
				SSRC: 1710766843,
				Reports: []rtcp.ReceptionReport{{
					SSRC:               0,
					FractionLost:       95,
					TotalLost:          34,
					LastSequenceNumber: 1629,
					Jitter:             0,
					LastSenderReport:   0,
					Delay:              0,
				}},
			}, p)
			close(rtcpReceived)
		},
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	sn := uint16(1539)
	toMiss := uint64(34)

	var out []*rtp.Packet
	var missing uint64

	for range 26 {
		out, missing, err = rr.ProcessPacket(&rtp.Packet{
			Header: rtp.Header{
				SequenceNumber: sn,
			},
		}, time.Time{}, true)
		require.NoError(t, err)
		require.Equal(t, []*rtp.Packet{{
			Header: rtp.Header{
				SequenceNumber: sn,
			},
		}}, out)
		require.Equal(t, uint64(0), missing)
		sn++
	}

	var expected []*rtp.Packet

	for i := uint64(0); i < 64-toMiss; i++ {
		out, missing, err = rr.ProcessPacket(&rtp.Packet{
			Header: rtp.Header{
				SequenceNumber: sn + uint16(toMiss),
			},
		}, time.Time{}, true)
		require.NoError(t, err)
		require.Equal(t, []*rtp.Packet(nil), out)
		require.Equal(t, uint64(0), missing)

		expected = append(expected, &rtp.Packet{
			Header: rtp.Header{
				SequenceNumber: sn + uint16(toMiss),
			},
		})
		sn++
	}

	out, missing, err = rr.ProcessPacket(&rtp.Packet{
		Header: rtp.Header{
			SequenceNumber: sn + uint16(toMiss),
		},
	}, time.Time{}, true)
	require.NoError(t, err)

	require.Equal(t, toMiss, missing)
	expected = append(expected, &rtp.Packet{
		Header: rtp.Header{
			SequenceNumber: sn + uint16(toMiss),
		},
	})
	require.Equal(t, expected, out)

	<-rtcpReceived

	stats := rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           57,
		Lost:               34,
		LastRTP:            0,
		LastSequenceNumber: 1629,
		TotalReceived:      57,
		TotalLost:          34,
	}, stats)
}

func TestUnrealiableReset(t *testing.T) {
	rtcpGenerated := make(chan struct{})

	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		LocalSSRC:            0x65f83afb,
		UnrealiableTransport: true,
		Period:               500 * time.Millisecond,
		WritePacketRTCP: func(p rtcp.Packet) {
			require.Equal(t, &rtcp.ReceiverReport{
				SSRC: 1710766843,
				Reports: []rtcp.ReceptionReport{{
					SSRC:               0,
					LastSequenceNumber: 0x10000 + 40064,
				}},
			}, p)
			close(rtcpGenerated)
		},
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	_, _, err = rr.ProcessPacket(&rtp.Packet{
		Header: rtp.Header{
			SequenceNumber: 50000,
		},
	}, time.Time{}, true)
	require.NoError(t, err)

	sn := uint16(40000)

	for range 64 {
		var out []*rtp.Packet
		var missing uint64
		out, missing, err = rr.ProcessPacket(&rtp.Packet{
			Header: rtp.Header{
				SequenceNumber: sn,
			},
		}, time.Time{}, true)
		require.NoError(t, err)
		require.Equal(t, []*rtp.Packet(nil), out)
		require.Equal(t, uint64(0), missing)
		sn++
	}

	out, missing, err := rr.ProcessPacket(&rtp.Packet{
		Header: rtp.Header{
			SequenceNumber: sn,
		},
	}, time.Time{}, true)
	require.NoError(t, err)
	require.Equal(t, []*rtp.Packet{{
		Header: rtp.Header{
			SequenceNumber: sn,
		},
	}}, out)
	require.Equal(t, uint64(0), missing)

	<-rtcpGenerated

	stats := rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           2,
		LastRTP:            0,
		LastSequenceNumber: 40064,
		TotalReceived:      2,
	}, stats)
}

func TestUnrealiableCustomBufferSize(t *testing.T) {
	customSize := 128

	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		LocalSSRC:            0x65f83afb,
		UnrealiableTransport: true,
		BufferSize:           customSize,
		Period:               500 * time.Millisecond,
	}
	err := rr.Initialize()
	require.NoError(t, err)
	defer rr.Close()

	var out []*rtp.Packet
	var missing uint64

	for sequenceNumber := uint16(40); sequenceNumber <= 50; sequenceNumber++ {
		out, missing, err = rr.ProcessPacket(&rtp.Packet{
			Header: rtp.Header{
				SequenceNumber: sequenceNumber,
			},
		}, time.Time{}, true)
		require.NoError(t, err)
		require.Equal(t, []*rtp.Packet{{
			Header: rtp.Header{
				SequenceNumber: sequenceNumber,
			},
		}}, out)
		require.Equal(t, uint64(0), missing)
	}

	// At this point, expectedSeqNum == 51.
	// Now, send a packet with a gap larger than the custom buffer size.
	// For BufferSize = 128, let's send a packet with SequenceNumber = 51 + 130 = 181.
	nextSeq := uint16(181)
	out, missing, err = rr.ProcessPacket(&rtp.Packet{
		Header: rtp.Header{
			SequenceNumber: nextSeq,
		},
	}, time.Time{}, true)
	require.NoError(t, err)

	// Since there are no packets buffered, n remains 1.
	// relPos = 181 - 51 = 130; so missing should be 130
	require.Equal(t, uint64(130), missing)
	require.Equal(t, []*rtp.Packet{{
		Header: rtp.Header{
			SequenceNumber: nextSeq,
		},
	}}, out)

	stats := rr.Stats()
	require.Equal(t, &rtpreceiver.Stats{
		Received:           12,
		Lost:               130,
		LastSequenceNumber: 181,
		TotalReceived:      12,
		TotalLost:          130,
	}, stats)
}

func seqPkt(seq uint16) *rtp.Packet {
	return &rtp.Packet{
		Header:  rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: uint32(seq) * 10, SSRC: 0x65f83afb},
		Payload: []byte{1},
	}
}

func seqs(pkts []*rtp.Packet) []uint16 {
	ret := make([]uint16, 0, len(pkts))
	for _, p := range pkts {
		ret = append(ret, p.SequenceNumber)
	}
	return ret
}

func TestMaxReorderDelayInvalid(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		UnrealiableTransport: true,
		MaxReorderDelay:      -time.Second,
		Period:               time.Second,
	}
	require.EqualError(t, rr.Initialize(), "invalid MaxReorderDelay")
}

// without MaxReorderDelay, a lost packet stalls the stream until the buffer is full.
func TestUnrealiableLostPacketStallsWithoutMaxReorderDelay(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		UnrealiableTransport: true,
		BufferSize:           64,
		Period:               time.Second,
	}
	require.NoError(t, rr.Initialize())
	defer rr.Close()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rr.ProcessPacket2(seqPkt(1), now, true)

	for i := uint16(3); i < 30; i++ {
		now = now.Add(10 * time.Millisecond)
		pkts, _ := rr.ProcessPacket2(seqPkt(i), now, true)
		require.Empty(t, pkts)
	}
}

func TestMaxReorderDelayReleasesAfterDelay(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		UnrealiableTransport: true,
		BufferSize:           2048,
		MaxReorderDelay:      100 * time.Millisecond,
		Period:               time.Second,
	}
	require.NoError(t, rr.Initialize())
	defer rr.Close()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rr.ProcessPacket2(seqPkt(1), now, true)

	// packet 2 is missing. packet 3 is buffered at t=20ms.
	for i := uint16(3); i < 12; i++ {
		now = now.Add(10 * time.Millisecond)
		pkts, lost := rr.ProcessPacket2(seqPkt(i), now, true)
		require.Empty(t, pkts)
		require.Equal(t, uint64(0), lost)
	}

	// packet 3 was buffered at t=20ms. at t=120ms the gap is abandoned.
	now = time.Date(2026, 1, 1, 0, 0, 0, 120*1e6, time.UTC)
	pkts, lost := rr.ProcessPacket2(seqPkt(12), now, true)
	require.Equal(t, []uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, seqs(pkts))
	require.Equal(t, uint64(1), lost)

	st := rr.Stats()
	require.Equal(t, uint64(1), st.Lost)
	require.Equal(t, uint64(12), st.Received+st.Lost)
	require.Equal(t, uint16(12), st.LastSequenceNumber)

	// stream continues normally
	pkts, lost = rr.ProcessPacket2(seqPkt(13), now, true)
	require.Equal(t, []uint16{13}, seqs(pkts))
	require.Equal(t, uint64(0), lost)
}

// a retransmission that is late by more than the default buffer size
// is recovered, since the delay is bounded by time and not by packet count.
func TestMaxReorderDelayLateRetransmission(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		UnrealiableTransport: true,
		BufferSize:           2048,
		MaxReorderDelay:      200 * time.Millisecond,
		Period:               time.Second,
	}
	require.NoError(t, rr.Initialize())
	defer rr.Close()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rr.ProcessPacket2(seqPkt(1), now, true)

	var out []uint16
	for i := uint16(3); i <= 200; i++ { // 198 packets (> 64) after the gap
		now = now.Add(time.Millisecond)
		pkts, lost := rr.ProcessPacket2(seqPkt(i), now, true)
		require.Empty(t, pkts)
		require.Equal(t, uint64(0), lost)
	}

	pkts, lost := rr.ProcessPacket2(seqPkt(2), now, true)
	out = seqs(pkts)
	require.Equal(t, uint64(0), lost)
	require.Len(t, out, 199)
	for i, s := range out {
		require.Equal(t, uint16(i+2), s)
	}
	require.Equal(t, uint64(0), rr.Stats().Lost)
}

func TestMaxReorderDelayMultipleGaps(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		UnrealiableTransport: true,
		BufferSize:           64,
		MaxReorderDelay:      100 * time.Millisecond,
		Period:               time.Second,
	}
	require.NoError(t, rr.Initialize())
	defer rr.Close()

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rr.ProcessPacket2(seqPkt(1), t0, true)
	// gaps: 2, 4-5. packets 3 and 6 are waiting.
	rr.ProcessPacket2(seqPkt(3), t0.Add(10*time.Millisecond), true)
	rr.ProcessPacket2(seqPkt(6), t0.Add(20*time.Millisecond), true)

	// oldest waiting (3) expires at 110ms: 3 is released, then 6 is still
	// waiting behind 4-5 for its own 100ms (since it is the oldest remaining
	// only after 3 is gone, it has been waiting since 20ms, not expired yet).
	pkts, lost := rr.ProcessPacket2(seqPkt(7), t0.Add(115*time.Millisecond), true)
	require.Equal(t, []uint16{3}, seqs(pkts))
	require.Equal(t, uint64(1), lost)

	// at 125ms packet 6 has waited >100ms
	pkts, lost = rr.ProcessPacket2(seqPkt(8), t0.Add(125*time.Millisecond), true)
	require.Equal(t, []uint16{6, 7, 8}, seqs(pkts))
	require.Equal(t, uint64(2), lost)
	require.Equal(t, uint64(3), rr.Stats().Lost)
}

func TestMaxReorderDelaySequenceNumberOverflow(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		UnrealiableTransport: true,
		BufferSize:           64,
		MaxReorderDelay:      50 * time.Millisecond,
		Period:               time.Second,
	}
	require.NoError(t, rr.Initialize())
	defer rr.Close()

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rr.ProcessPacket2(seqPkt(0xFFFD), t0, true)
	// 0xFFFE missing
	rr.ProcessPacket2(seqPkt(0xFFFF), t0.Add(time.Millisecond), true)
	rr.ProcessPacket2(seqPkt(0), t0.Add(2*time.Millisecond), true)
	pkts, lost := rr.ProcessPacket2(seqPkt(1), t0.Add(60*time.Millisecond), true)
	require.Equal(t, []uint16{0xFFFF, 0, 1}, seqs(pkts))
	require.Equal(t, uint64(1), lost)
	require.Equal(t, uint16(1), rr.Stats().LastSequenceNumber)
}

// a gap that is abandoned must not be filled afterwards by a packet that arrives too late.
func TestMaxReorderDelayTooLatePacketDiscarded(t *testing.T) {
	rr := &rtpreceiver.Receiver{
		ClockRate:            90000,
		UnrealiableTransport: true,
		BufferSize:           64,
		MaxReorderDelay:      50 * time.Millisecond,
		Period:               time.Second,
	}
	require.NoError(t, rr.Initialize())
	defer rr.Close()

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rr.ProcessPacket2(seqPkt(1), t0, true)
	rr.ProcessPacket2(seqPkt(3), t0.Add(time.Millisecond), true)
	pkts, _ := rr.ProcessPacket2(seqPkt(4), t0.Add(60*time.Millisecond), true)
	require.Equal(t, []uint16{3, 4}, seqs(pkts))

	pkts, lost := rr.ProcessPacket2(seqPkt(2), t0.Add(70*time.Millisecond), true)
	require.Empty(t, pkts)
	require.Equal(t, uint64(0), lost)
	require.Equal(t, uint64(1), rr.Stats().Lost)
}
