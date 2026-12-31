package rtplpcm

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"

	"github.com/pion/rtp"
)

const (
	rtpVersion            = 2
	defaultPayloadMaxSize = 1450 // 1500 (UDP MTU) - 20 (IP header) - 8 (UDP header) - 12 (RTP header) - 10 (SRTP overhead)
)

func randUint32() (uint32, error) {
	var b [4]byte
	_, err := rand.Read(b[:])
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b[:]), nil
}

// Encoder is a RTP/LPCM encoder.
// Specification: RFC3190
type Encoder struct {
	// payload type of packets.
	PayloadType uint8

	// bit depth.
	BitDepth int

	// channel count.
	ChannelCount int

	// SSRC of packets (optional).
	// It defaults to a random value.
	SSRC *uint32

	// initial sequence number of packets (optional).
	// It defaults to a random value.
	InitialSequenceNumber *uint16

	// maximum size of packet payloads (optional).
	// It defaults to 1450.
	PayloadMaxSize int

	sequenceNumber uint16
	sampleSize     int
	maxPayloadSize int
}

// Init initializes the encoder.
func (e *Encoder) Init() error {
	if e.BitDepth <= 0 || (e.BitDepth%8) != 0 {
		return fmt.Errorf("invalid bit depth: %d", e.BitDepth)
	}

	if e.ChannelCount <= 0 {
		return fmt.Errorf("invalid channel count: %d", e.ChannelCount)
	}

	if e.PayloadMaxSize == 0 {
		e.PayloadMaxSize = defaultPayloadMaxSize
	}

	bytesPerSample := e.BitDepth / 8
	if e.ChannelCount > e.PayloadMaxSize/bytesPerSample {
		return fmt.Errorf("maximum payload size (%d) cannot fit one sample frame", e.PayloadMaxSize)
	}

	if e.SSRC == nil {
		v, err := randUint32()
		if err != nil {
			return err
		}
		e.SSRC = &v
	}

	if e.InitialSequenceNumber == nil {
		v, err := randUint32()
		if err != nil {
			return err
		}
		e.InitialSequenceNumber = new(uint16(v))
	}

	e.sequenceNumber = *e.InitialSequenceNumber
	e.sampleSize = bytesPerSample * e.ChannelCount
	e.maxPayloadSize = (e.PayloadMaxSize / e.sampleSize) * e.sampleSize
	return nil
}

func (e *Encoder) packetCount(slen int) int {
	n := (slen / e.maxPayloadSize)
	if (slen % e.maxPayloadSize) != 0 {
		n++
	}
	return n
}

// Encode encodes audio samples into RTP packets.
// Samples must contain at least 1 byte.
// The method might panic otherwise.
func (e *Encoder) Encode(samples []byte) ([]*rtp.Packet, error) {
	slen := len(samples)
	packetCount := e.packetCount(slen)
	ret := make([]*rtp.Packet, packetCount)
	pos := 0
	payloadSize := e.maxPayloadSize
	timestamp := uint32(0)

	for i := range ret {
		if payloadSize > len(samples[pos:]) {
			payloadSize = len(samples[pos:])
		}

		ret[i] = &rtp.Packet{
			Header: rtp.Header{
				Version:        rtpVersion,
				PayloadType:    e.PayloadType,
				SequenceNumber: e.sequenceNumber,
				Timestamp:      timestamp,
				SSRC:           *e.SSRC,
				Marker:         false,
			},
			Payload: samples[pos : pos+payloadSize],
		}

		e.sequenceNumber++
		pos += payloadSize
		timestamp += uint32(payloadSize / e.sampleSize)
	}

	return ret, nil
}
