package internal_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmjpeg/internal"
)

var casesJPEG = []struct {
	name string
	enc  []byte
	dec  internal.HeaderJPEG
}{
	{
		"base",
		[]byte{
			0x0, 0x0, 0x0, 0x0, 0x1, 0xff, 0x8, 0x4,
		},
		internal.HeaderJPEG{
			TypeSpecific: 0,
			Type:         1,
			Quantization: 255,
			Width:        64,
			Height:       32,
		},
	},
	{
		"fragment offset",
		[]byte{0, 0xfe, 0x12, 0x34, 1, 255, 8, 4},
		internal.HeaderJPEG{FragmentOffset: 0xfe1234, Type: 1, Quantization: 255, Width: 64, Height: 32},
	},
	{
		"restart type 64",
		[]byte{0, 0, 0, 0, 64, 255, 8, 4},
		internal.HeaderJPEG{Type: 64, Quantization: 255, Width: 64, Height: 32},
	},
	{
		"restart type 65",
		[]byte{0, 0, 0, 0, 65, 255, 8, 4},
		internal.HeaderJPEG{Type: 65, Quantization: 255, Width: 64, Height: 32},
	},
}

func TestHeaderJPEGUnmarshal(t *testing.T) {
	for _, ca := range casesJPEG {
		t.Run(ca.name, func(t *testing.T) {
			var h internal.HeaderJPEG
			_, err := h.Unmarshal(ca.enc)
			require.NoError(t, err)
			require.Equal(t, ca.dec, h)
		})
	}
}

func TestHeaderJPEGUnmarshalErrors(t *testing.T) {
	// RFC 2435 reserves quantization values 100-127; 0 is invalid and
	// 128-255 signal an inline table. Every reserved/invalid value must be
	// rejected instead of falling through to makeQuantizationTables, where a
	// value in 100-127 yields a negative scale and a corrupt table.
	for _, q := range []uint8{0, 100, 126, 127} {
		var h internal.HeaderJPEG
		_, err := h.Unmarshal([]byte{0, 0, 0, 0, 1, q, 8, 8})
		require.Error(t, err, "quantization %d must be rejected", q)
	}
}

func TestHeaderJPEGUnmarshalUnsupportedTypes(t *testing.T) {
	for _, typ := range []uint8{2, 63, 66, 127, 128} {
		var h internal.HeaderJPEG
		_, err := h.Unmarshal([]byte{0, 0, 0, 0, typ, 255, 8, 4})
		require.ErrorContains(t, err, "not supported")
	}
}

func TestHeaderJPEGMarshal(t *testing.T) {
	for _, ca := range casesJPEG {
		t.Run(ca.name, func(t *testing.T) {
			buf := ca.dec.Marshal(nil)
			require.Equal(t, ca.enc, buf)
		})
	}
}
