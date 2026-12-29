package internal

import (
	"encoding/binary"
	"fmt"
)

// HeaderQuantizationTable is the RTP/JPEG quantization table header.
type HeaderQuantizationTable struct {
	MBZ       uint8
	Precision uint8
	Tables    [][]byte
}

// Unmarshal decodes the header and returns the number of bytes read.
func (h *HeaderQuantizationTable) Unmarshal(byts []byte) (int, error) {
	if len(byts) < 4 {
		return 0, fmt.Errorf("buffer is too short")
	}

	h.MBZ = byts[0]
	h.Precision = byts[1]
	if h.Precision != 0 {
		return 0, fmt.Errorf("precision %d is not supported", h.Precision)
	}

	length := int(binary.BigEndian.Uint16(byts[2:]))
	if length != 128 {
		return 0, fmt.Errorf("table length %d is not supported", length)
	}

	if (len(byts) - 4) < length {
		return 0, fmt.Errorf("buffer is too short")
	}

	tableCount := length / 64
	h.Tables = make([][]byte, tableCount)
	n := 0

	for i := range tableCount {
		h.Tables[i] = byts[4+n : 4+64+n]
		n += 64
	}

	return 4 + length, nil
}

// Marshal appends the header to byts.
func (h HeaderQuantizationTable) Marshal(byts []byte) []byte {
	byts = append(byts, h.MBZ)
	byts = append(byts, h.Precision)

	l := len(h.Tables) * 64
	byts = binary.BigEndian.AppendUint16(byts, uint16(l))

	for i := 0; i < len(h.Tables); i++ {
		byts = append(byts, h.Tables[i]...)
	}

	return byts
}
