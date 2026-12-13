package rtpklv

import (
	"errors"
	"fmt"

	"github.com/pion/rtp"
)

const (
	maxUnitSize = 1 * 1024 * 1024
)

// ErrMorePacketsNeeded is returned when more packets are needed to complete a KLV unit.
var ErrMorePacketsNeeded = errors.New("need more packets")

// ErrNonStartingPacketAndNoPrevious is returned when we received a non-starting
// packet of a fragmented KLV unit and we didn't receive anything before.
// It's normal to receive this when decoding a stream that has been already
// running for some time.
var ErrNonStartingPacketAndNoPrevious = errors.New(
	"received a non-starting fragment without any previous starting fragment")

// Decoder is a RTP/KLV decoder.
// Specification: RFC6597
type Decoder struct {
	// buffer for accumulating KLV unit data across multiple packets
	buffer []byte
	// expected total size of the current KLV unit being assembled
	expectedSize int
	// timestamp of the current KLV unit being assembled
	currentTimestamp uint32
	// whether we're currently assembling a KLV unit
	assembling bool
	// sequence number expected in the next packet
	nextSeqNum uint16
	// whether we've received the first packet
	firstPacketReceived bool
}

// Init initializes the decoder.
func (d *Decoder) Init() error {
	d.reset()
	return nil
}

// reset clears the decoder state.
func (d *Decoder) reset() {
	d.buffer = nil // do not reuse buffer to avoid race conditions
	d.expectedSize = 0
	d.currentTimestamp = 0
	d.assembling = false
}

// parseKLVLength parses the KLV length field according to SMPTE ST 336.
// Returns the length value and the number of bytes consumed for the length field.
func parseKLVLength(data []byte) (uint, uint, error) {
	firstByte := data[0]

	// Short form: if bit 7 is 0, the length is in the lower 7 bits
	if (firstByte & 0x80) == 0 {
		return uint(firstByte & 0x7f), 1, nil
	}

	// Long form: bit 7 is 1, lower 7 bits indicate number of subsequent length bytes
	lengthBytes := uint(firstByte & 0x7f)
	if lengthBytes == 0 || lengthBytes > 8 {
		return 0, 0, fmt.Errorf("invalid length field: %d bytes", lengthBytes)
	}

	totalLengthSize := 1 + lengthBytes
	if int(totalLengthSize) > len(data) {
		return 0, 0, fmt.Errorf("insufficient data for length field")
	}

	// Parse the length value from the subsequent bytes
	var lengthValue uint
	for i := range lengthBytes {
		lengthValue = (lengthValue << 8) | uint(data[1+i])
	}

	return lengthValue, totalLengthSize, nil
}

// isKLVStart checks if the payload starts with a KLV Universal Label Key.
// KLV Universal Label Keys start with the 4-byte prefix: 0x060e2b34
func isKLVStart(payload []byte) bool {
	if len(payload) < 4 {
		return false
	}
	return payload[0] == 0x06 && payload[1] == 0x0e && payload[2] == 0x2b && payload[3] == 0x34
}

// isContinuation checks whether the packet continues the unit being assembled.
// A continuation fragment can legitimately begin with the KLV Universal Label
// prefix (for instance a nested key), therefore continuity must be checked
// before looking at the payload.
func (d *Decoder) isContinuation(pkt *rtp.Packet) bool {
	return d.assembling &&
		pkt.SequenceNumber == d.nextSeqNum &&
		pkt.Timestamp == d.currentTimestamp
}

// Decode decodes a KLV unit from RTP packets.
// It returns the complete KLV unit when all packets have been received,
// or ErrMorePacketsNeeded if more packets are needed.
// On success, the KLV unit contains at least one byte.
func (d *Decoder) Decode(pkt *rtp.Packet) ([]byte, error) {
	switch {
	case d.isContinuation(pkt):
		newSize := len(d.buffer) + len(pkt.Payload)
		if newSize > maxUnitSize {
			d.reset()
			return nil, fmt.Errorf("KLV unit size (%d) is too big, maximum is %d", newSize, maxUnitSize)
		}

		d.buffer = append(d.buffer, pkt.Payload...)

	case isKLVStart(pkt.Payload):
		if d.assembling && pkt.Timestamp == d.currentTimestamp {
			d.reset()
			return nil, fmt.Errorf("discarding KLV unit since a RTP packet is missing")
		}

		d.reset()
		d.firstPacketReceived = true
		d.currentTimestamp = pkt.Timestamp
		d.assembling = true
		d.buffer = append(d.buffer[:0], pkt.Payload...)

		// Try to determine the expected size if we have enough data
		if len(pkt.Payload) >= 17 { // 16 bytes for Universal Label Key + at least 1 byte for length
			valueLength, lengthSize, err := parseKLVLength(pkt.Payload[16:])
			if err == nil {
				if valueLength > maxUnitSize-16-lengthSize {
					d.reset()
					return nil, fmt.Errorf("KLV unit size is too big, maximum is %d", maxUnitSize)
				}
				d.expectedSize = 16 + int(lengthSize) + int(valueLength)
			}
		}

	default:
		if !d.assembling {
			if !d.firstPacketReceived {
				return nil, ErrNonStartingPacketAndNoPrevious
			}

			return nil, fmt.Errorf("received a non-starting packet without previous packets")
		}

		err := fmt.Errorf("RTP timestamp differs from previous packet")
		if pkt.SequenceNumber != d.nextSeqNum {
			err = fmt.Errorf("discarding KLV unit since a RTP packet is missing")
		}

		d.reset()
		return nil, err
	}

	d.nextSeqNum = pkt.SequenceNumber + 1

	if pkt.Marker {
		result := d.buffer
		d.reset()
		return result, nil
	}

	// If we know the expected size and have reached it, return the complete unit
	if d.expectedSize > 0 && len(d.buffer) >= d.expectedSize {
		result := d.buffer[:d.expectedSize]
		d.reset()
		return result, nil
	}

	return nil, ErrMorePacketsNeeded
}
