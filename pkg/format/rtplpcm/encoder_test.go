package rtplpcm_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtplpcm"
)

var cases = []struct {
	name    string
	samples []byte
	pkts    []*rtp.Packet
}{
	{
		"single",
		[]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 17645,
					SSRC:           0x9dbb7812,
				},
				Payload: []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
			},
		},
	},
	{
		"splitted",
		bytes.Repeat([]byte{0x41, 0x42, 0x43}, 400),
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 17645,
					SSRC:           0x9dbb7812,
				},
				Payload: bytes.Repeat([]byte{0x41, 0x42, 0x43}, 332),
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 17646,
					Timestamp:      166,
					SSRC:           0x9dbb7812,
				},
				Payload: bytes.Repeat([]byte{0x41, 0x42, 0x43}, 68),
			},
		},
	},
}

func TestEncode(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			e := &rtplpcm.Encoder{
				PayloadType:           96,
				SSRC:                  new(uint32(0x9dbb7812)),
				InitialSequenceNumber: new(uint16(0x44ed)),
				BitDepth:              24,
				ChannelCount:          2,
				PayloadMaxSize:        1000,
			}
			err := e.Init()
			require.NoError(t, err)

			pkts, err := e.Encode(ca.samples)
			require.NoError(t, err)
			require.Equal(t, ca.pkts, pkts)
		})
	}
}

func TestEncodeRandomInitialState(t *testing.T) {
	e := &rtplpcm.Encoder{
		PayloadType:  96,
		BitDepth:     24,
		ChannelCount: 2,
	}
	err := e.Init()
	require.NoError(t, err)
	require.NotEqual(t, nil, e.SSRC)
	require.NotEqual(t, nil, e.InitialSequenceNumber)
}

func TestEncoderInitInvalidConfiguration(t *testing.T) {
	for _, ca := range []struct {
		name           string
		bitDepth       int
		channelCount   int
		payloadMaxSize int
		wantError      string
	}{
		{"zero bit depth", 0, 2, 0, "invalid bit depth"},
		{"non-byte-aligned bit depth", 12, 2, 0, "invalid bit depth"},
		{"zero channels", 16, 0, 0, "invalid channel count"},
		{"negative channels", 16, -1, 0, "invalid channel count"},
		{"negative payload size", 16, 2, -1, "cannot fit one sample frame"},
		{"frame larger than payload", 24, 2, 5, "cannot fit one sample frame"},
		{"frame size would overflow", 16, math.MaxInt, 0, "cannot fit one sample frame"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			e := &rtplpcm.Encoder{
				BitDepth:       ca.bitDepth,
				ChannelCount:   ca.channelCount,
				PayloadMaxSize: ca.payloadMaxSize,
			}
			require.ErrorContains(t, e.Init(), ca.wantError)
		})
	}
}

func TestEncodeSampleFrameExactlyFits(t *testing.T) {
	e := &rtplpcm.Encoder{
		BitDepth:       24,
		ChannelCount:   2,
		PayloadMaxSize: 6,
	}
	require.NoError(t, e.Init())

	samples := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	pkts, err := e.Encode(samples)
	require.NoError(t, err)
	require.Len(t, pkts, 2)
	require.Equal(t, samples[:6], pkts[0].Payload)
	require.Equal(t, samples[6:], pkts[1].Payload)
}
