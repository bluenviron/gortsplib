package rtph265_test

import (
	"bytes"
	"strconv"
	"testing"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph265"
)

func mergeBytes(vals ...[]byte) []byte {
	size := 0
	for _, v := range vals {
		size += len(v)
	}
	res := make([]byte, size)

	pos := 0
	for _, v := range vals {
		n := copy(res[pos:], v)
		pos += n
	}

	return res
}

var cases = []struct {
	name string
	au   [][]byte
	pkts []*rtp.Packet
}{
	{
		"single",
		[][]byte{{0x01, 0x02, 0x03, 0x04, 0x05}},
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 17645,
					SSRC:           0x9dbb7812,
				},
				Payload: []byte{0x01, 0x02, 0x03, 0x04, 0x05},
			},
		},
	},
	{
		"aggregated",
		[][]byte{
			{0x07, 0x57},
			{0x08, 0x66},
			{0x09, 0x75},
		},
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 17645,
					SSRC:           0x9dbb7812,
				},
				Payload: []byte{
					0x60, 0x65, 0x00, 0x02, 0x07, 0x57, 0x00, 0x02,
					0x08, 0x66, 0x00, 0x02, 0x09, 0x75,
				},
			},
		},
	},
	{
		"fragmented",
		[][]byte{
			bytes.Repeat([]byte{0x01, 0x02, 0x03, 0x04}, 375),
		},
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 17645,
					SSRC:           0x9dbb7812,
				},
				Payload: mergeBytes(
					[]byte{0x63, 0x02, 0x80, 0x03, 0x04},
					bytes.Repeat([]byte{0x01, 0x02, 0x03, 0x04}, 248),
					[]byte{0x01, 0x02, 0x03},
				),
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 17646,
					SSRC:           0x9dbb7812,
				},
				Payload: mergeBytes(
					[]byte{0x63, 0x02, 0x40, 0x04},
					bytes.Repeat([]byte{0x01, 0x02, 0x03, 0x04}, 125),
				),
			},
		},
	},
	{
		"fragmented to the limit",
		[][]byte{bytes.Repeat([]byte{1}, 1996)},
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 17645,
					SSRC:           0x9dbb7812,
				},
				Payload: mergeBytes(
					[]byte{0x63, 0x01, 0x80},
					bytes.Repeat([]byte{1}, 997),
				),
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 17646,
					SSRC:           0x9dbb7812,
				},
				Payload: mergeBytes(
					[]byte{0x63, 0x01, 0x40},
					bytes.Repeat([]byte{1}, 997),
				),
			},
		},
	},
}

func TestEncode(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			e := &rtph265.Encoder{
				PayloadType:           96,
				SSRC:                  new(uint32(0x9dbb7812)),
				InitialSequenceNumber: new(uint16(0x44ed)),
				PayloadMaxSize:        1000,
			}
			err := e.Init()
			require.NoError(t, err)

			pkts, err := e.Encode(ca.au)
			require.NoError(t, err)
			require.Equal(t, ca.pkts, pkts)
		})
	}
}

func TestEncodeRandomInitialState(t *testing.T) {
	e := &rtph265.Encoder{
		PayloadType: 96,
	}
	err := e.Init()
	require.NoError(t, err)
	require.NotEqual(t, nil, e.SSRC)
	require.NotEqual(t, nil, e.InitialSequenceNumber)
}

func BenchmarkEncodeFragmented(b *testing.B) {
	for _, size := range []int{2000, 20000, 200000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			nalu := bytes.Repeat([]byte{0x26, 0x01, 0x02, 0x03}, size/4)
			au := [][]byte{nalu}

			e := &rtph265.Encoder{
				PayloadType: 96,
			}
			err := e.Init()
			require.NoError(b, err)

			b.ReportAllocs()
			b.SetBytes(int64(size))
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				_, err = e.Encode(au)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestEncodeFragmentedPayloadsAreIndependent(t *testing.T) {
	for _, size := range []int{1500, 2 * 1448, 2*1448 + 1, 50000} {
		nalu := append([]byte{0x26, 0x01}, bytes.Repeat([]byte{0xaa}, size-2)...)

		e := &rtph265.Encoder{PayloadType: 96, PayloadMaxSize: 1450}
		err := e.Init()
		require.NoError(t, err)

		pkts, err := e.Encode([][]byte{nalu})
		require.NoError(t, err)
		require.Greater(t, len(pkts), 1)

		var before [][]byte
		for _, pkt := range pkts {
			before = append(before, append([]byte(nil), pkt.Payload...))
		}

		for _, pkt := range pkts {
			_ = append(pkt.Payload, 0xff, 0xff, 0xff)
		}

		for i, pkt := range pkts {
			require.Equal(t, before[i], pkt.Payload)
		}
	}
}
