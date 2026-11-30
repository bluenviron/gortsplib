package internal

import (
	"fmt"
)

// HeaderRestartMarker is the RTP/JPEG restart marker header.
type HeaderRestartMarker struct {
	Interval uint16
	Count    uint16
}

// Unmarshal decodes the header and returns the number of bytes read.
func (h *HeaderRestartMarker) Unmarshal(byts []byte) (int, error) {
	if len(byts) < 4 {
		return 0, fmt.Errorf("buffer is too short")
	}

	h.Interval = uint16(byts[0])<<8 | uint16(byts[1])
	if h.Interval == 0 {
		return 0, fmt.Errorf("restart interval must not be zero")
	}

	h.Count = uint16(byts[2])<<8 | uint16(byts[3])
	return 4, nil
}

// Marshal appends the header to byts.
func (h HeaderRestartMarker) Marshal(byts []byte) []byte {
	byts = append(byts, []byte{byte(h.Interval >> 8), byte(h.Interval)}...)
	byts = append(byts, []byte{byte(h.Count >> 8), byte(h.Count)}...)
	return byts
}
