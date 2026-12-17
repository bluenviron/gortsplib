package internal_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmjpeg/internal"
)

var casesQuantizationTable = []struct {
	name string
	enc  []byte
	dec  internal.HeaderQuantizationTable
}{
	{
		"base",
		append([]byte{0x1, 0x0, 0x0, 0x80}, bytes.Repeat([]byte{0x01, 0x02, 0x03, 0x04}, 128/4)...),
		internal.HeaderQuantizationTable{
			MBZ:       1,
			Precision: 0,
			Tables: [][]byte{
				bytes.Repeat([]byte{0x01, 0x02, 0x03, 0x04}, 64/4),
				bytes.Repeat([]byte{0x01, 0x02, 0x03, 0x04}, 64/4),
			},
		},
	},
}

func TestHeaderQuantizationTableUnmarshal(t *testing.T) {
	for _, ca := range casesQuantizationTable {
		t.Run(ca.name, func(t *testing.T) {
			var h internal.HeaderQuantizationTable
			_, err := h.Unmarshal(ca.enc)
			require.NoError(t, err)
			require.Equal(t, ca.dec, h)
		})
	}
}

func TestHeaderQuantizationTableUnmarshalErrors(t *testing.T) {
	for _, length := range []int{64, 192, 256} {
		var h internal.HeaderQuantizationTable
		var header [4]byte
		binary.BigEndian.PutUint16(header[2:], uint16(length))
		_, err := h.Unmarshal(header[:])
		require.ErrorContains(t, err, "table length")
	}

	var h internal.HeaderQuantizationTable
	_, err := h.Unmarshal(append([]byte{0, 0, 0, 128}, bytes.Repeat([]byte{1}, 127)...))
	require.ErrorContains(t, err, "buffer is too short")
}

func TestHeaderQuantizationTableMarshal(t *testing.T) {
	for _, ca := range casesQuantizationTable {
		t.Run(ca.name, func(t *testing.T) {
			buf := ca.dec.Marshal(nil)
			require.Equal(t, ca.enc, buf)
		})
	}
}
