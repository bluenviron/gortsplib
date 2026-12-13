package rtph265

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/pion/rtp"
)

// ErrMorePacketsNeeded is returned when more packets are needed.
var ErrMorePacketsNeeded = errors.New("need more packets")

// ErrNonStartingPacketAndNoPrevious is returned when we received a non-starting
// packet of a fragmented NALU and we didn't received anything before.
// It's normal to receive this when decoding a stream that has been already
// running for some time.
var ErrNonStartingPacketAndNoPrevious = errors.New(
	"received a non-starting fragment without any previous starting fragment")

func joinFragments(fragments [][]byte, size int) []byte {
	ret := make([]byte, size)
	n := 0
	for _, p := range fragments {
		n += copy(ret[n:], p)
	}
	return ret
}

// Even though fragments must contain only
// one NAL unit, some vendors put multiple anyway.
func splitNALUs(b []byte) [][]byte {
	startCode := []byte{0x00, 0x00, 0x01}
	nalus := make([][]byte, 0, 1)

	for len(b) > 0 {
		idx := bytes.Index(b, startCode)
		if idx == -1 {
			nalus = append(nalus, b)
			break
		}

		sz := 3
		if idx > 0 && b[idx-1] == 0x00 {
			idx--
			sz++
		}

		if idx == 0 {
			b = b[sz:]
			continue
		}

		nalus = append(nalus, b[:idx])
		b = b[idx+sz:]
	}

	return nalus
}

func auSize(au [][]byte) int {
	s := 0
	for _, nalu := range au {
		s += len(nalu)
	}
	return s
}

func auIsOnlySEI(au [][]byte) bool {
	for _, nalu := range au {
		typ := h265.NALUType((nalu[0] >> 1) & 0b111111)
		if typ != h265.NALUType_PREFIX_SEI_NUT && typ != h265.NALUType_SUFFIX_SEI_NUT {
			return false
		}
	}

	return true
}

// Decoder is a RTP/H265 decoder.
// Specification: RFC7798
type Decoder struct {
	// indicates that NALUs have an additional field that specifies the decoding order.
	MaxDONDiff int

	firstPacketReceived bool
	fragments           [][]byte
	fragmentsSize       int
	fragmentNextSeqNum  uint16

	// for Decode()
	frameBuffer          [][]byte
	frameBufferLen       int
	frameBufferSize      int
	frameBufferTimestamp uint32
	lastNonSEITimestamp  uint32
	lastNonSEIReceived   bool
}

// Init initializes the decoder.
func (d *Decoder) Init() error {
	if d.MaxDONDiff != 0 {
		return fmt.Errorf("MaxDONDiff != 0 is not supported (yet)")
	}
	return nil
}

func (d *Decoder) resetFragments() {
	d.fragments = d.fragments[:0]
	d.fragmentsSize = 0
}

func (d *Decoder) decodeNALUs(pkt *rtp.Packet) ([][]byte, error) {
	if len(pkt.Payload) < 2 {
		d.resetFragments()
		return nil, fmt.Errorf("payload is too short")
	}

	typ := h265.NALUType((pkt.Payload[0] >> 1) & 0b111111)
	var nalus [][]byte

	switch typ {
	case h265.NALUType_AggregationUnit:
		d.resetFragments()

		payload := pkt.Payload[2:]

		for {
			if len(payload) < 2 {
				return nil, fmt.Errorf("invalid aggregation unit (invalid size)")
			}

			size := uint16(payload[0])<<8 | uint16(payload[1])
			payload = payload[2:]

			if size == 0 || int(size) > len(payload) {
				return nil, fmt.Errorf("invalid aggregation unit (invalid size)")
			}

			nalus = append(nalus, payload[:size])
			payload = payload[size:]

			if len(payload) == 0 {
				break
			}
		}

		d.firstPacketReceived = true

	case h265.NALUType_FragmentationUnit:
		if len(pkt.Payload) < 3 {
			d.resetFragments()
			return nil, fmt.Errorf("payload is too short")
		}

		start := pkt.Payload[2] >> 7
		end := (pkt.Payload[2] >> 6) & 0x01

		if start == 1 {
			d.resetFragments()

			if end != 0 {
				return nil, fmt.Errorf("invalid fragmentation unit (can't contain both a start and end bit)")
			}

			typ := pkt.Payload[2] & 0b111111
			head := uint16(pkt.Payload[0]&0b10000001)<<8 | uint16(typ)<<9 | uint16(pkt.Payload[1])
			d.fragmentsSize = len(pkt.Payload[1:])
			d.fragments = append(d.fragments, []byte{byte(head >> 8), byte(head)}, pkt.Payload[3:])
			d.fragmentNextSeqNum = pkt.SequenceNumber + 1
			d.firstPacketReceived = true

			return nil, ErrMorePacketsNeeded
		}

		if d.fragmentsSize == 0 {
			if !d.firstPacketReceived {
				return nil, ErrNonStartingPacketAndNoPrevious
			}

			return nil, fmt.Errorf("invalid fragmentation unit (non-starting)")
		}

		if pkt.SequenceNumber != d.fragmentNextSeqNum {
			d.resetFragments()
			return nil, fmt.Errorf("discarding frame since a RTP packet is missing")
		}

		if len(pkt.Payload) == 3 {
			d.resetFragments()
			return nil, fmt.Errorf("invalid fragmentation unit (empty fragment)")
		}

		d.fragmentsSize += len(pkt.Payload[3:])

		if d.frameBufferSize+d.fragmentsSize > h265.MaxAccessUnitSize {
			errSize := d.frameBufferSize + d.fragmentsSize
			d.resetFragments()
			d.resetFrameBuffer()
			return nil, fmt.Errorf("NALU size (%d) is too big, maximum is %d",
				errSize, h265.MaxAccessUnitSize)
		}

		d.fragments = append(d.fragments, pkt.Payload[3:])
		d.fragmentNextSeqNum++

		if end != 1 {
			return nil, ErrMorePacketsNeeded
		}

		nalus = splitNALUs(joinFragments(d.fragments, d.fragmentsSize))
		d.resetFragments()

	case h265.NALUType_PACI:
		d.resetFragments()
		return nil, fmt.Errorf("PACI packets are not supported (yet)")

	default:
		d.resetFragments()
		nalus = [][]byte{pkt.Payload}
	}

	if len(nalus) == 0 {
		return nil, fmt.Errorf("fragmented NALU doesn't contain any NALU")
	}

	return nalus, nil
}

// Decode decodes an access unit from a RTP packet.
// On success, the access unit contains at least one NALU, each with at least one byte.
//
// Deprecated: use Decode2, that also returns the RTP timestamp of the access unit.
func (d *Decoder) Decode(pkt *rtp.Packet) ([][]byte, error) {
	au, _, err := d.Decode2(pkt)
	return au, err
}

// Decode2 decodes an access unit from a RTP packet.
// It also returns the RTP timestamp of the access unit, that can be different
// from the timestamp of the input packet.
// On success, the access unit contains at least one NALU, each with at least one byte.
func (d *Decoder) Decode2(pkt *rtp.Packet) ([][]byte, uint32, error) {
	nalus, err := d.decodeNALUs(pkt)
	if err != nil {
		return nil, 0, err
	}
	l := len(nalus)

	var ret [][]byte
	var retTimestamp uint32

	// support splitting access units by timestamp.
	// (some cameras do not use the Marker field, like the Raythink PD464T)
	if d.frameBuffer != nil && pkt.Timestamp != d.frameBufferTimestamp {
		ret = d.frameBuffer
		retTimestamp = d.frameBufferTimestamp
		d.resetFrameBuffer()

		err = d.addToFrameBuffer(nalus, l, pkt.Timestamp)
		if err != nil {
			return nil, 0, err
		}
	} else {
		err = d.addToFrameBuffer(nalus, l, pkt.Timestamp)
		if err != nil {
			return nil, 0, err
		}

		if !pkt.Marker {
			return nil, 0, ErrMorePacketsNeeded
		}

		ret = d.frameBuffer
		retTimestamp = d.frameBufferTimestamp
		d.resetFrameBuffer()
	}

	// Drop trailing SEI-only access units, since they are supposed to lead access units.
	// These cause problems in downstream components (DTS extractor, recorder).
	if auIsOnlySEI(ret) {
		if d.lastNonSEIReceived && retTimestamp == d.lastNonSEITimestamp {
			return nil, 0, ErrMorePacketsNeeded
		}
		d.lastNonSEIReceived = false
	} else {
		d.lastNonSEITimestamp = retTimestamp
		d.lastNonSEIReceived = true
	}

	return ret, retTimestamp, nil
}

func (d *Decoder) resetFrameBuffer() {
	d.frameBuffer = nil // do not reuse frameBuffer to avoid race conditions
	d.frameBufferLen = 0
	d.frameBufferSize = 0
}

func (d *Decoder) addToFrameBuffer(nalus [][]byte, l int, ts uint32) error {
	if (d.frameBufferLen + l) > h265.MaxNALUsPerAccessUnit {
		errCount := d.frameBufferLen + l
		d.resetFrameBuffer()
		return fmt.Errorf("NALU count (%d) exceeds maximum allowed (%d)",
			errCount, h265.MaxNALUsPerAccessUnit)
	}

	addSize := auSize(nalus)

	if (d.frameBufferSize + addSize) > h265.MaxAccessUnitSize {
		errSize := d.frameBufferSize + addSize
		d.resetFrameBuffer()
		return fmt.Errorf("access unit size (%d) is too big, maximum is %d",
			errSize, h265.MaxAccessUnitSize)
	}

	d.frameBuffer = append(d.frameBuffer, nalus...)
	d.frameBufferLen += l
	d.frameBufferSize += addSize
	d.frameBufferTimestamp = ts
	return nil
}
