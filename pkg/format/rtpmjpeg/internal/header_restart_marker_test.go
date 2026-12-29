package internal_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtpmjpeg/internal"
)

var casesRestartMarker = []struct {
	name string
	enc  []byte
	dec  internal.HeaderRestartMarker
}{
	{
		"base",
		[]byte{
			0x4, 0xd2, 0xff, 0xff,
		},
		internal.HeaderRestartMarker{
			Interval: 1234,
			Count:    0xffff,
		},
	},
}

func TestHeaderRestartMarkerUnmarshal(t *testing.T) {
	for _, ca := range casesRestartMarker {
		t.Run(ca.name, func(t *testing.T) {
			var h internal.HeaderRestartMarker
			_, err := h.Unmarshal(ca.enc)
			require.NoError(t, err)
			require.Equal(t, ca.dec, h)
		})
	}
}

func TestHeaderRestartMarkerUnmarshalErrors(t *testing.T) {
	for _, ca := range []struct {
		name    string
		enc     []byte
		message string
	}{
		{"truncated", []byte{0, 7, 0xff}, "buffer is too short"},
		{"zero interval", []byte{0, 0, 0xff, 0xff}, "restart interval must not be zero"},
	} {
		t.Run(ca.name, func(t *testing.T) {
			var h internal.HeaderRestartMarker
			_, err := h.Unmarshal(ca.enc)
			require.ErrorContains(t, err, ca.message)
		})
	}
}

func TestHeaderRestartMarkerMarshal(t *testing.T) {
	for _, ca := range casesRestartMarker {
		t.Run(ca.name, func(t *testing.T) {
			buf := ca.dec.Marshal(nil)
			require.Equal(t, ca.enc, buf)
		})
	}
}
