package format_test //nolint:revive

import (
	"testing"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/format"
)

func TestMPEG4AudioAttributes(t *testing.T) {
	format := &format.MPEG4Audio{
		PayloadTyp: 96,
		Config: &mpeg4audio.AudioSpecificConfig{
			Type:          mpeg4audio.ObjectTypeAACLC,
			SampleRate:    48000,
			ChannelConfig: 2,
			ChannelCount:  2, //nolint:staticcheck
		},
		SizeLength:       13,
		IndexLength:      3,
		IndexDeltaLength: 3,
	}
	require.Equal(t, "MPEG-4 Audio", format.Codec())
	require.Equal(t, 48000, format.ClockRate())
	require.Equal(t, true, format.PTSEqualsDTS(&rtp.Packet{}))
}

func TestMPEG4AudioDecEncoder(t *testing.T) {
	format := &format.MPEG4Audio{
		PayloadTyp: 96,
		Config: &mpeg4audio.AudioSpecificConfig{
			Type:          mpeg4audio.ObjectTypeAACLC,
			SampleRate:    48000,
			ChannelConfig: 2,
			ChannelCount:  2, //nolint:staticcheck
		},
		SizeLength:       13,
		IndexLength:      3,
		IndexDeltaLength: 3,
	}

	enc, err := format.CreateEncoder()
	require.NoError(t, err)

	pkts, err := enc.Encode([][]byte{{0x01, 0x02, 0x03, 0x04}})
	require.NoError(t, err)
	require.Equal(t, format.PayloadType(), pkts[0].PayloadType)

	dec, err := format.CreateDecoder()
	require.NoError(t, err)

	byts, err := dec.Decode(pkts[0])
	require.NoError(t, err)
	require.Equal(t, [][]byte{{0x01, 0x02, 0x03, 0x04}}, byts)
}

func TestMPEG4AudioUnmarshalAULengths(t *testing.T) {
	const rtpmap = "mpeg4-generic/48000/2"

	// The AU index fields can be omitted, and channel layout can be signaled separately by a PCE.
	f, err := unmarshalFormatWithAttributes("audio", rtpmap, "config=1180; sizelength=64")
	require.NoError(t, err)
	audio := f.(*format.MPEG4Audio)
	require.Equal(t, 64, audio.SizeLength)
	require.Zero(t, audio.IndexLength)
	require.Zero(t, audio.IndexDeltaLength)
	require.Zero(t, audio.Config.ChannelConfig)

	_, err = unmarshalFormatWithAttributes("audio", rtpmap, "config=1190; sizelength=65")
	require.ErrorContains(t, err, "invalid AAC SizeLength")

	_, err = unmarshalFormatWithAttributes("audio", rtpmap, "config=1190; sizelength=13; indexlength=65")
	require.ErrorContains(t, err, "invalid AAC IndexLength")

	_, err = unmarshalFormatWithAttributes("audio", rtpmap, "config=1190; sizelength=13; indexdeltalength=65")
	require.ErrorContains(t, err, "invalid AAC IndexDeltaLength")
}
