package rtpmpeg4audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmpeg4audio"
)

func TestDecode(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			d := &rtpmpeg4audio.Decoder{
				SizeLength:       ca.sizeLength,
				IndexLength:      ca.indexLength,
				IndexDeltaLength: ca.indexDeltaLength,
			}
			err := d.Init()
			require.NoError(t, err)

			var aus [][]byte

			for _, pkt := range ca.pkts {
				clone := pkt.Clone()

				var addAUs [][]byte
				addAUs, err = d.Decode(pkt)

				// test input integrity
				require.Equal(t, clone, pkt)

				if errors.Is(err, rtpmpeg4audio.ErrMorePacketsNeeded) {
					continue
				}

				require.NoError(t, err)
				aus = append(aus, addAUs...)
			}

			require.Equal(t, ca.aus, aus)
		})
	}
}

func TestDecodeFragmented(t *testing.T) {
	d := &rtpmpeg4audio.Decoder{
		SizeLength:       13,
		IndexLength:      3,
		IndexDeltaLength: 3,
	}
	err := d.Init()
	require.NoError(t, err)

	_, err = d.Decode(&rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			PayloadType:    96,
			SequenceNumber: 100,
			Timestamp:      90000,
			SSRC:           0x9dbb7812,
		},
		Payload: []byte{0x00, 0x10, 0x00, 0x50, 0, 1, 2, 3},
	})
	require.Equal(t, rtpmpeg4audio.ErrMorePacketsNeeded, err)

	aus, err := d.Decode(&rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 101,
			Timestamp:      90000,
			SSRC:           0x9dbb7812,
		},
		Payload: []byte{0x00, 0x10, 0x00, 0x50, 4, 5, 6, 7, 8, 9},
	})
	require.NoError(t, err)
	require.Equal(t, [][]byte{{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}}, aus)
}

func TestDecodeADTS(t *testing.T) {
	d := &rtpmpeg4audio.Decoder{
		SizeLength:       13,
		IndexLength:      3,
		IndexDeltaLength: 3,
	}
	err := d.Init()
	require.NoError(t, err)

	for range 2 {
		var aus [][]byte
		aus, err = d.Decode(&rtp.Packet{
			Header: rtp.Header{
				Version:        2,
				Marker:         true,
				PayloadType:    96,
				SequenceNumber: 17645,
				SSRC:           0x9dbb7812,
			},
			Payload: []byte{
				0x00, 0x10, 0x00, 0x09 << 3,
				0xff, 0xf1, 0x4c, 0x80, 0x1, 0x3f, 0xfc, 0xaa, 0xbb,
			},
		})
		require.NoError(t, err)
		require.Equal(t, [][]byte{{0xaa, 0xbb}}, aus)
	}
}

func TestDecodeErrorMissingPacket(t *testing.T) {
	d := &rtpmpeg4audio.Decoder{
		SizeLength:       13,
		IndexLength:      3,
		IndexDeltaLength: 3,
	}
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
		Payload: mergeBytes(
			[]byte{0x0, 0x10, 0x3b, 0x00},
			bytes.Repeat([]byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07}, 182),
		),
	})
	require.Equal(t, rtpmpeg4audio.ErrMorePacketsNeeded, err)

	_, err = d.Decode(&rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         false,
			PayloadType:    96,
			SequenceNumber: 17647,
			SSRC:           0x9dbb7812,
		},
		Payload: mergeBytes(
			[]byte{0x00, 0x10, 0x3b, 0x00},
			bytes.Repeat([]byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07}, 182),
		),
	})
	require.EqualError(t, err, "discarding frame since a RTP packet is missing")
}

func TestDecodeErrorCompletePacketTrailingData(t *testing.T) {
	d := &rtpmpeg4audio.Decoder{
		SizeLength:       13,
		IndexLength:      3,
		IndexDeltaLength: 3,
	}
	err := d.Init()
	require.NoError(t, err)

	_, err = d.Decode(&rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         true,
			PayloadType:    96,
			SequenceNumber: 100,
			Timestamp:      90000,
			SSRC:           0x9dbb7812,
		},
		Payload: []byte{0x00, 0x10, 0x00, 0x20, 0, 1, 2, 3, 4},
	})
	require.EqualError(t, err, "payload has invalid size")
}

func TestDecodeErrorHugeAUSize(t *testing.T) {
	for _, marker := range []bool{true, false} {
		d := &rtpmpeg4audio.Decoder{
			SizeLength: 64,
		}
		err := d.Init()
		require.NoError(t, err)

		_, err = d.Decode(&rtp.Packet{
			Header: rtp.Header{
				Version:        2,
				Marker:         marker,
				PayloadType:    96,
				SequenceNumber: 100,
				Timestamp:      90000,
				SSRC:           0x9dbb7812,
			},
			Payload: []byte{0x00, 0x40, 0x80, 0, 0, 0, 0, 0, 0, 0},
		})
		require.EqualError(t, err, "access unit size (9223372036854775808) is too big, maximum is 5120")
	}
}

func TestDecodeInit(t *testing.T) {
	d := &rtpmpeg4audio.Decoder{}
	err := d.Init()
	require.EqualError(t, err, "invalid AU-size length")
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

	f.Fuzz(func(t *testing.T, buf []byte) {
		packets, err := unserializePackets(buf)
		if err != nil {
			t.Skip()
			return
		}

		d := &rtpmpeg4audio.Decoder{
			SizeLength:       13,
			IndexLength:      3,
			IndexDeltaLength: 3,
		}
		err = d.Init()
		require.NoError(t, err)

		for _, pkt := range packets {
			var aus [][]byte
			aus, err = d.Decode(pkt)
			if err != nil {
				continue
			}

			require.NotEmpty(t, aus)

			for _, au := range aus {
				require.NotEmpty(t, au)
			}

			e := &rtpmpeg4audio.Encoder{
				SizeLength:            13,
				IndexLength:           3,
				IndexDeltaLength:      3,
				SSRC:                  new(uint32(12321)),
				InitialSequenceNumber: new(uint16(45432)),
			}
			err = e.Init()
			require.NoError(t, err)

			e.Encode(aus) //nolint:errcheck
		}
	})
}
