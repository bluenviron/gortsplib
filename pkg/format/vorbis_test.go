package format_test //nolint:revive

import (
	"testing"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
)

func TestVorbisAttributes(t *testing.T) {
	format := &format.Vorbis{
		PayloadTyp:    96,
		SampleRate:    48000,
		ChannelCount:  2,
		Configuration: []byte{0x01, 0x02, 0x03, 0x04},
	}
	require.Equal(t, "Vorbis", format.Codec())
	require.Equal(t, 48000, format.ClockRate())
	require.Equal(t, true, format.PTSEqualsDTS(&rtp.Packet{}))
}

func TestVorbisUnmarshalConfiguration(t *testing.T) {
	_, err := unmarshalFormatWithAttributes("audio", "VORBIS/44100/2", "")
	require.EqualError(t, err, "config is missing")

	_, err = unmarshalFormatWithAttributes("audio", "VORBIS/44100/2", "configuration=")
	require.ErrorContains(t, err, "invalid config")
}
