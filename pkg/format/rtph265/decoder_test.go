package rtph265_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph265"
)

func TestDecode(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			var d rtph265.Decoder
			err := d.Init()
			require.NoError(t, err)

			var au [][]byte

			for _, pkt := range ca.pkts {
				clone := pkt.Clone()

				var addNALUs [][]byte
				addNALUs, err = d.Decode(pkt)

				// test input integrity
				require.Equal(t, clone, pkt)

				if errors.Is(err, rtph265.ErrMorePacketsNeeded) {
					continue
				}

				require.NoError(t, err)
				au = append(au, addNALUs...)
			}

			require.Equal(t, ca.au, au)
		})
	}
}

var casesDecodeOnly = []struct {
	name string
	pkts []*rtp.Packet
	au   [][]byte
}{
	{
		"issue gortsplib/989 (Amatek AR-N3222F, multiple NALUs in FU, basic)",
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 54972,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x01, 0xa0, 0x0c, 0x01, 0xff, 0xff, 0x01,
					0x60, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00,
					0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x96, 0xac,
					0x09, 0x00, 0x00, 0x00, 0x01, 0x42, 0x01, 0x01,
					0x01, 0x60, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03,
				},
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 54973,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x01, 0x20, 0x00, 0x00, 0x03, 0x00, 0x00,
					0x03, 0x00, 0x96, 0xa0, 0x02, 0x80, 0x80, 0x2d,
					0x1f, 0xe2, 0xab, 0x4e, 0xe8, 0x92, 0xee, 0x68,
					0x08, 0x00, 0x83, 0xd6, 0x00, 0x0c, 0xdf, 0xe6,
					0x00, 0x40, 0x00, 0x00, 0x00, 0x01, 0x44, 0x01,
				},
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 54974,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x01, 0x60, 0xc0, 0x72, 0xf0, 0x1b, 0x24,
				},
			},
		},
		[][]byte{
			{
				0x40, 0x01, 0x0c, 0x01, 0xff, 0xff, 0x01, 0x60,
				0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x00,
				0x03, 0x00, 0x00, 0x03, 0x00, 0x96, 0xac, 0x09,
			},
			{
				0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03,
				0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x00,
				0x03, 0x00, 0x96, 0xa0, 0x02, 0x80, 0x80, 0x2d,
				0x1f, 0xe2, 0xab, 0x4e, 0xe8, 0x92, 0xee, 0x68,
				0x08, 0x00, 0x83, 0xd6, 0x00, 0x0c, 0xdf, 0xe6,
				0x00, 0x40,
			},
			{
				0x44, 0x01, 0xc0, 0x72, 0xf0, 0x1b, 0x24,
			},
		},
	},
	{
		"issue gortsplib/989 (Amatek AR-N3222F, multiple NALUs in FU, leading start code)",
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 54972,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x00, 0x80, 0x00, 0x01, 0x40, 0x01, 0x0c,
					0x01, 0xff, 0xff, 0x01, 0x60, 0x00, 0x00, 0x03,
					0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x00,
					0x03, 0x00, 0x96, 0xac, 0x09, 0x00, 0x00, 0x00,
					0x01, 0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00,
				},
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 54973,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00,
					0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x96, 0xa0,
					0x02, 0x80, 0x80, 0x2d, 0x1f, 0xe2, 0xab, 0x4e,
					0xe8, 0x92, 0xee, 0x68, 0x08, 0x00, 0x83, 0xd6,
					0x00, 0x0c, 0xdf, 0xe6, 0x00, 0x40, 0x00, 0x00,
				},
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 54974,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x00, 0x40, 0x00, 0x01, 0x44, 0x01, 0xc0,
					0x72, 0xf0, 0x1b, 0x24,
				},
			},
		},
		[][]byte{
			{
				0x40, 0x01, 0x0c, 0x01, 0xff, 0xff, 0x01, 0x60,
				0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x00,
				0x03, 0x00, 0x00, 0x03, 0x00, 0x96, 0xac, 0x09,
			},
			{
				0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03,
				0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x00,
				0x03, 0x00, 0x96, 0xa0, 0x02, 0x80, 0x80, 0x2d,
				0x1f, 0xe2, 0xab, 0x4e, 0xe8, 0x92, 0xee, 0x68,
				0x08, 0x00, 0x83, 0xd6, 0x00, 0x0c, 0xdf, 0xe6,
				0x00, 0x40,
			},
			{
				0x44, 0x01, 0xc0, 0x72, 0xf0, 0x1b, 0x24,
			},
		},
	},
	{
		"issue gortsplib/989 (Amatek AR-N3222F, multiple NALUs in FU, leading and trailing start codes)",
		[]*rtp.Packet{
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 54972,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x00, 0x80, 0x00, 0x01, 0x40, 0x01, 0x0c,
					0x01, 0xff, 0xff, 0x01, 0x60, 0x00, 0x00, 0x03,
					0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x00,
					0x03, 0x00, 0x96, 0xac, 0x09, 0x00, 0x00, 0x00,
					0x01, 0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00,
				},
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         false,
					PayloadType:    96,
					SequenceNumber: 54973,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00,
					0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x96, 0xa0,
					0x02, 0x80, 0x80, 0x2d, 0x1f, 0xe2, 0xab, 0x4e,
					0xe8, 0x92, 0xee, 0x68, 0x08, 0x00, 0x83, 0xd6,
					0x00, 0x0c, 0xdf, 0xe6, 0x00, 0x40, 0x00, 0x00,
				},
			},
			{
				Header: rtp.Header{
					Version:        2,
					Marker:         true,
					PayloadType:    96,
					SequenceNumber: 54974,
					SSRC:           0xda182e65,
				},
				Payload: []byte{
					0x62, 0x00, 0x40, 0x00, 0x01, 0x44, 0x01, 0xc0,
					0x72, 0xf0, 0x1b, 0x24, 0x00, 0x00, 0x01,
				},
			},
		},
		[][]byte{
			{
				0x40, 0x01, 0x0c, 0x01, 0xff, 0xff, 0x01, 0x60,
				0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x00,
				0x03, 0x00, 0x00, 0x03, 0x00, 0x96, 0xac, 0x09,
			},
			{
				0x42, 0x01, 0x01, 0x01, 0x60, 0x00, 0x00, 0x03,
				0x00, 0x00, 0x03, 0x00, 0x00, 0x03, 0x00, 0x00,
				0x03, 0x00, 0x96, 0xa0, 0x02, 0x80, 0x80, 0x2d,
				0x1f, 0xe2, 0xab, 0x4e, 0xe8, 0x92, 0xee, 0x68,
				0x08, 0x00, 0x83, 0xd6, 0x00, 0x0c, 0xdf, 0xe6,
				0x00, 0x40,
			},
			{
				0x44, 0x01, 0xc0, 0x72, 0xf0, 0x1b, 0x24,
			},
		},
	},
}

func TestDecodeOnly(t *testing.T) {
	for _, ca := range casesDecodeOnly {
		t.Run(ca.name, func(t *testing.T) {
			var d rtph265.Decoder
			err := d.Init()
			require.NoError(t, err)

			var au [][]byte

			for i, pkt := range ca.pkts {
				au, err = d.Decode(pkt)

				if i != len(ca.pkts)-1 {
					require.ErrorIs(t, err, rtph265.ErrMorePacketsNeeded)
				} else {
					require.NoError(t, err)
				}
			}

			require.Equal(t, ca.au, au)
		})
	}
}

func TestDecodeErrorNALUSize(t *testing.T) {
	var d rtph265.Decoder
	err := d.Init()
	require.NoError(t, err)

	size := 0
	i := uint16(0)

	for size < h265.MaxAccessUnitSize {
		flags := byte(0)
		if size == 0 {
			flags = 0b10000000
		}

		_, err = d.Decode(&rtp.Packet{
			Header: rtp.Header{
				Version:        2,
				Marker:         false,
				PayloadType:    96,
				SequenceNumber: 17645 + i,
				Timestamp:      2289527317,
				SSRC:           0x9dbb7812,
			},
			Payload: append(
				[]byte{byte(h265.NALUType_FragmentationUnit << 1), 0, flags},
				bytes.Repeat([]byte{1, 2, 3, 4}, 1400/4)...,
			),
		})

		size += 1400
		i++
	}

	require.EqualError(t, err, "NALU size (8388802) is too big, maximum is 8388608")
}

func TestDecodeErrorNALUSizeDiscardsBufferedAU(t *testing.T) {
	var d rtph265.Decoder
	err := d.Init()
	require.NoError(t, err)

	_, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{Timestamp: 1},
		Payload: []byte{byte(h265.NALUType_TRAIL_R << 1), 0x01, 0x88},
	})
	require.ErrorIs(t, err, rtph265.ErrMorePacketsNeeded)

	seq := uint16(1)

	for i := 0; ; i++ {
		flags := byte(0)
		if i == 0 {
			flags = 0b10000000
		}

		_, err = d.Decode(&rtp.Packet{
			Header: rtp.Header{SequenceNumber: seq, Timestamp: 1},
			Payload: append(
				[]byte{byte(h265.NALUType_FragmentationUnit << 1), 0, flags},
				bytes.Repeat([]byte{1}, 1400)...,
			),
		})
		seq++

		if !errors.Is(err, rtph265.ErrMorePacketsNeeded) {
			require.ErrorContains(t, err, "is too big")
			break
		}
	}

	au, err := d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: seq, Timestamp: 1, Marker: true},
		Payload: []byte{byte(h265.NALUType_TRAIL_R << 1), 0x01, 0x99},
	})
	require.NoError(t, err)
	require.Equal(t, [][]byte{{byte(h265.NALUType_TRAIL_R << 1), 0x01, 0x99}}, au)
}

func TestDecodeErrorNALUCount(t *testing.T) {
	var d rtph265.Decoder
	err := d.Init()
	require.NoError(t, err)

	for i := 0; i <= h265.MaxNALUsPerAccessUnit; i++ {
		_, err = d.Decode(&rtp.Packet{
			Header: rtp.Header{
				Version:        2,
				Marker:         false,
				PayloadType:    96,
				SequenceNumber: 17645,
				Timestamp:      2289527317,
				SSRC:           0x9dbb7812,
			},
			Payload: []byte{1, 2, 3, 4},
		})
	}

	require.EqualError(t, err, "NALU count (22) exceeds maximum allowed (21)")
}

func TestDecodeErrorEmptyFU(t *testing.T) {
	var d rtph265.Decoder
	err := d.Init()
	require.NoError(t, err)

	au, err := d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 1},
		Payload: []byte{0x62, 0x00, 0x80, 0x01},
	})
	require.Nil(t, au)
	require.ErrorIs(t, err, rtph265.ErrMorePacketsNeeded)

	au, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 2, Marker: true},
		Payload: []byte{0x62, 0x00, 0x40},
	})
	require.Nil(t, au)
	require.EqualError(t, err, "invalid fragmentation unit (empty fragment)")

	au, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{Marker: true},
		Payload: []byte{0x26, 0x01, 0x88},
	})
	require.NoError(t, err)
	require.Equal(t, [][]byte{{0x26, 0x01, 0x88}}, au)
}

func TestDecodeErrorEmptyFUPreservesBufferedAU(t *testing.T) {
	var d rtph265.Decoder
	err := d.Init()
	require.NoError(t, err)

	au, err := d.Decode(&rtp.Packet{
		Payload: []byte{0x26, 0x01, 0x88},
	})
	require.Nil(t, au)
	require.ErrorIs(t, err, rtph265.ErrMorePacketsNeeded)

	au, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 1},
		Payload: []byte{0x62, 0x00, 0x80, 0x01},
	})
	require.Nil(t, au)
	require.ErrorIs(t, err, rtph265.ErrMorePacketsNeeded)

	au, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 2, Marker: true},
		Payload: []byte{0x62, 0x00, 0x40},
	})
	require.Nil(t, au)
	require.EqualError(t, err, "invalid fragmentation unit (empty fragment)")

	au, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{Marker: true},
		Payload: []byte{0x02, 0x01, 0x99},
	})
	require.NoError(t, err)
	require.Equal(t, [][]byte{{0x26, 0x01, 0x88}, {0x02, 0x01, 0x99}}, au)
}

func TestDecodeErrorMissingPacket(t *testing.T) {
	var d rtph265.Decoder
	err := d.Init()
	require.NoError(t, err)

	_, err = d.Decode(&rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         false,
			PayloadType:    96,
			SequenceNumber: 17645,
			SSRC:           0x9dbb7812,
		},
		Payload: []byte{0x63, 0x02, 0x80, 0x03, 0x04},
	})
	require.Equal(t, rtph265.ErrMorePacketsNeeded, err)

	_, err = d.Decode(&rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         false,
			PayloadType:    96,
			SequenceNumber: 17647,
			SSRC:           0x9dbb7812,
		},
		Payload: []byte{0x63, 0x02, 0x00, 0x04},
	})
	require.EqualError(t, err, "discarding frame since a RTP packet is missing")
}

func TestDecodeTrailingSEI(t *testing.T) {
	picture := []byte{0x26, 0x01, 0x88}
	prefix := []byte{0x4e, 0x01, 0x05}
	suffix := []byte{0x50, 0x01, 0x05}
	nonIDR := []byte{0x02, 0x01, 0x9a}

	tests := []struct {
		name     string
		packets  []*rtp.Packet
		outcomes [][][]byte
		waiting  []bool
	}{
		{
			name: "trailing prefix and suffix SEIs",
			packets: []*rtp.Packet{
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: picture},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: prefix},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: suffix},
				{Header: rtp.Header{Marker: true, Timestamp: 200}, Payload: nonIDR},
			},
			outcomes: [][][]byte{{picture}, nil, nil, {nonIDR}},
			waiting:  []bool{false, true, true, false},
		},
		{
			name: "different timestamp",
			packets: []*rtp.Packet{
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: picture},
				{Header: rtp.Header{Marker: true, Timestamp: 200}, Payload: prefix},
				{Header: rtp.Header{Marker: true, Timestamp: 200}, Payload: suffix},
			},
			outcomes: [][][]byte{{picture}, {prefix}, {suffix}},
			waiting:  []bool{false, false, false},
		},
		{
			name: "no previous picture",
			packets: []*rtp.Packet{
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: prefix},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: suffix},
			},
			outcomes: [][][]byte{{prefix}, {suffix}},
			waiting:  []bool{false, false},
		},
		{
			name: "SEI before first picture at same timestamp",
			packets: []*rtp.Packet{
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: prefix},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: picture},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: prefix},
			},
			outcomes: [][][]byte{{prefix}, {picture}, nil},
			waiting:  []bool{false, false, true},
		},
		{
			name: "non-SEI AU precedes SEI",
			packets: []*rtp.Packet{
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: picture},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: []byte{0x46, 0x01, 0x10}},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: prefix},
			},
			outcomes: [][][]byte{{picture}, {{0x46, 0x01, 0x10}}, nil},
			waiting:  []bool{false, false, true},
		},
		{
			name: "mixed picture and SEI",
			packets: []*rtp.Packet{
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: picture},
				{Header: rtp.Header{Timestamp: 100}, Payload: prefix},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: nonIDR},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: prefix},
			},
			outcomes: [][][]byte{{picture}, nil, {prefix, nonIDR}, nil},
			waiting:  []bool{false, true, false, true},
		},
		{
			name: "aggregated SEIs",
			packets: []*rtp.Packet{
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: picture},
				{Header: rtp.Header{Marker: true, Timestamp: 100}, Payload: []byte{0x60, 0x01, 0, 3, 0x4e, 1, 5, 0, 3, 0x50, 1, 5}},
			},
			outcomes: [][][]byte{{picture}, nil},
			waiting:  []bool{false, true},
		},
	}

	for _, ca := range tests {
		t.Run(ca.name, func(t *testing.T) {
			var d rtph265.Decoder
			require.NoError(t, d.Init())

			for i, pkt := range ca.packets {
				au, err := d.Decode(pkt)
				if ca.waiting[i] {
					require.ErrorIs(t, err, rtph265.ErrMorePacketsNeeded)
				} else {
					require.NoError(t, err)
				}
				require.Equal(t, ca.outcomes[i], au)
			}
		})
	}
}

func serializePackets(packets []*rtp.Packet) ([]byte, error) {
	var buf []byte

	for _, pkt := range packets {
		buf2, err := pkt.Marshal()
		if err != nil {
			return nil, err
		}

		tmp := make([]byte, 4)
		binary.LittleEndian.PutUint32(tmp, uint32(len(buf2)))
		buf = append(buf, tmp...)
		buf = append(buf, buf2...)
	}

	return buf, nil
}

func unserializePackets(data []byte) ([]*rtp.Packet, error) {
	var packets []*rtp.Packet
	buf := data

	for {
		if len(buf) < 4 {
			return nil, errors.New("not enough bits")
		}

		size := binary.LittleEndian.Uint32(buf[:4])
		buf = buf[4:]

		if uint32(len(buf)) < size {
			return nil, errors.New("not enough bits")
		}

		var pkt rtp.Packet
		err := pkt.Unmarshal(buf[:size])
		if err != nil {
			return nil, err
		}

		packets = append(packets, &pkt)
		buf = buf[size:]

		if len(buf) == 0 {
			break
		}
	}

	return packets, nil
}

func FuzzDecoder(f *testing.F) {
	for _, ca := range cases {
		buf, err := serializePackets(ca.pkts)
		if err != nil {
			panic(err)
		}
		f.Add(buf)
	}

	for _, ca := range casesDecodeOnly {
		buf, err := serializePackets(ca.pkts)
		if err != nil {
			panic(err)
		}
		f.Add(buf)
	}

	f.Add([]byte{
		0x11, 0x00, 0x00, 0x00, 0x80, 0x60, 0x03, 0xe8,
		0x00, 0x00, 0x04, 0xd2, 0x12, 0x34, 0x56, 0x78,
		0x62, 0x00, 0x81, 0x01, 0x02, 0x10, 0x00, 0x00,
		0x00, 0x80, 0x60, 0x03, 0xe9, 0x00, 0x00, 0x04,
		0xd2, 0x12, 0x34, 0x56, 0x78, 0x02, 0x01, 0xaa,
		0xbb, 0x11, 0x00, 0x00, 0x00, 0x80, 0x60, 0x03,
		0xea, 0x00, 0x00, 0x04, 0xd2, 0x12, 0x34, 0x56,
		0x78, 0x62, 0x00, 0x01, 0x03, 0x04,
	})

	buf, err := serializePackets([]*rtp.Packet{
		{Header: rtp.Header{SequenceNumber: 1}, Payload: []byte{0x62, 0x00, 0x80, 0x01}},
		{Header: rtp.Header{SequenceNumber: 2, Marker: true}, Payload: []byte{0x62, 0x00, 0x40}},
	})
	if err != nil {
		panic(err)
	}
	f.Add(buf)

	f.Fuzz(func(t *testing.T, buf []byte) {
		packets, err2 := unserializePackets(buf)
		if err2 != nil {
			t.Skip()
			return
		}

		var d rtph265.Decoder
		err2 = d.Init()
		require.NoError(t, err2)

		for _, pkt := range packets {
			var au [][]byte
			au, err2 = d.Decode(pkt)
			if err2 != nil {
				continue
			}

			require.NotEmpty(t, au)

			for _, nalu := range au {
				require.NotEmpty(t, nalu)
			}

			e := &rtph265.Encoder{
				SSRC:                  new(uint32(12321)),
				InitialSequenceNumber: new(uint16(45432)),
			}
			err2 = e.Init()
			require.NoError(t, err2)

			e.Encode(au) //nolint:errcheck
		}
	})
}

func TestDecodeSplitByTimestampWithoutMarker(t *testing.T) {
	var d rtph265.Decoder
	err := d.Init()
	require.NoError(t, err)

	for i := range 3 * h265.MaxNALUsPerAccessUnit {
		nalu := []byte{0x02, 0x01, byte(i)}

		au, err2 := d.Decode(&rtp.Packet{
			Header: rtp.Header{
				Version:        2,
				Marker:         false,
				PayloadType:    96,
				SequenceNumber: uint16(i),
				Timestamp:      uint32(1000 + i*3600),
				SSRC:           0x9dbb7812,
			},
			Payload: nalu,
		})

		if i == 0 {
			require.Equal(t, rtph265.ErrMorePacketsNeeded, err2)
			continue
		}

		require.NoError(t, err2)
		require.Equal(t, [][]byte{{0x02, 0x01, byte(i - 1)}}, au)
	}
}

func TestDecodeErrorEmptyContinuationFU(t *testing.T) {
	d := &rtph265.Decoder{}
	err := d.Init()
	require.NoError(t, err)

	_, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 1},
		Payload: []byte{0x62, 0x01, 0x93, 0x11},
	})
	require.ErrorIs(t, err, rtph265.ErrMorePacketsNeeded)

	_, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 2},
		Payload: []byte{0x62, 0x01, 0x13},
	})
	require.EqualError(t, err, "invalid fragmentation unit (empty fragment)")

	_, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 3},
		Payload: []byte{0x62, 0x01, 0x13, 0x22},
	})
	require.EqualError(t, err, "invalid fragmentation unit (non-starting)")
}

func TestDecode2TimestampOfPreviousAccessUnit(t *testing.T) {
	d := &rtph265.Decoder{}
	err := d.Init()
	require.NoError(t, err)

	_, _, err = d.Decode2(&rtp.Packet{
		Header:  rtp.Header{Version: 2, SequenceNumber: 1, Timestamp: 1000},
		Payload: []byte{0x02, 0x01, 0x01},
	})
	require.Equal(t, rtph265.ErrMorePacketsNeeded, err)

	au, ts, err := d.Decode2(&rtp.Packet{
		Header:  rtp.Header{Version: 2, SequenceNumber: 2, Timestamp: 2000, Marker: true},
		Payload: []byte{0x02, 0x01, 0x02},
	})
	require.NoError(t, err)
	require.Equal(t, [][]byte{{0x02, 0x01, 0x01}}, au)
	require.Equal(t, uint32(1000), ts)
}
