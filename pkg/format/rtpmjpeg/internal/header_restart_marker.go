package internal

import (
	"encoding/binary"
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

	h.Interval = binary.BigEndian.Uint16(byts)
	if h.Interval == 0 {
		return 0, fmt.Errorf("restart interval must not be zero")
	}

	h.Count = binary.BigEndian.Uint16(byts[2:])
	return 4, nil
}

// Marshal appends the header to byts.
func (h HeaderRestartMarker) Marshal(byts []byte) []byte {
	byts = binary.BigEndian.AppendUint16(byts, h.Interval)
	return binary.BigEndian.AppendUint16(byts, h.Count)
}
