package rtpmpeg1video_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmpeg1video"
)

func TestDecode(t *testing.T) {
	for _, ca := range cases {
		t.Run(ca.name, func(t *testing.T) {
			var d rtpmpeg1video.Decoder
			err := d.Init()
			require.NoError(t, err)

			var frame []byte

			for _, pkt := range ca.pkts {
				frame, err = d.Decode(pkt)
			}

			require.NoError(t, err)
			require.Equal(t, ca.frame, frame)
		})
	}
}

func TestDecodeErrorMissingPacket(t *testing.T) {
	var d rtpmpeg1video.Decoder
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
		Payload: []byte{0, 0, 0x10, 0, 0, 0, 1},
	})
	require.Equal(t, rtpmpeg1video.ErrMorePacketsNeeded, err)

	_, err = d.Decode(&rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			Marker:         false,
			PayloadType:    96,
			SequenceNumber: 17647,
			SSRC:           0x9dbb7812,
		},
		Payload: []byte{0, 0, 0x08, 0},
	})
	require.EqualError(t, err, "discarding frame since a RTP packet is missing")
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

		var d rtpmpeg1video.Decoder
		err = d.Init()
		require.NoError(t, err)

		for _, pkt := range packets {
			var frame []byte
			frame, err = d.Decode(pkt)
			if err != nil {
				continue
			}

			require.NotEmpty(t, frame)

			e := &rtpmpeg1video.Encoder{
				SSRC:                  new(uint32(12321)),
				InitialSequenceNumber: new(uint16(45432)),
			}
			err = e.Init()
			require.NoError(t, err)

			e.Encode(frame) //nolint:errcheck
		}
	})
}

func TestDecodeErrorEmptyContinuation(t *testing.T) {
	var d rtpmpeg1video.Decoder
	err := d.Init()
	require.NoError(t, err)

	_, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 1},
		Payload: []byte{0x00, 0x00, 0x10, 0x00, 1, 2, 3},
	})
	require.ErrorIs(t, err, rtpmpeg1video.ErrMorePacketsNeeded)

	_, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 2},
		Payload: []byte{0x00, 0x00, 0x00, 0x00},
	})
	require.EqualError(t, err, "empty fragment")
}

func TestDecodeErrorEmptySlice(t *testing.T) {
	var d rtpmpeg1video.Decoder
	err := d.Init()
	require.NoError(t, err)

	for i := range 3 {
		_, err = d.Decode(&rtp.Packet{
			Header:  rtp.Header{SequenceNumber: uint16(i)},
			Payload: []byte{0x00, 0x00, 0x18, 0x00},
		})
		require.EqualError(t, err, "empty slice")
	}
}

func TestDecodeEmptyFinalFragment(t *testing.T) {
	var d rtpmpeg1video.Decoder
	err := d.Init()
	require.NoError(t, err)

	_, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 1},
		Payload: []byte{0x00, 0x00, 0x10, 0x00, 1, 2, 3},
	})
	require.ErrorIs(t, err, rtpmpeg1video.ErrMorePacketsNeeded)

	_, err = d.Decode(&rtp.Packet{
		Header:  rtp.Header{SequenceNumber: 2},
		Payload: []byte{0x00, 0x00, 0x08, 0x00},
	})
	require.ErrorIs(t, err, rtpmpeg1video.ErrMorePacketsNeeded)
}
