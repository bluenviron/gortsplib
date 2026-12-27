package format_test //nolint:revive

import (
	"bytes"
	"strconv"
	"testing"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/pion/rtp"
	psdp "github.com/pion/sdp/v3"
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

func TestMPEG4AudioClockRate(t *testing.T) {
	for _, ca := range []struct {
		name       string
		rtpMap     string
		config     string
		clockRate  int
		auDuration uint32
	}{
		{"lc", "mpeg4-generic/44100/2", "121056e500", 44100, 1024},
		{"he-aac from ffmpeg", "mpeg4-generic/44100/2", "139056e5a0", 44100, 2048},
		{"he-aac, explicit sbr", "mpeg4-generic/44100/2", "2b920800", 44100, 2048},
		{"he-aac, core sample rate in rtpmap", "mpeg4-generic/22050/2", "2b920800", 22050, 1024},
		{"wrong rate in rtpmap", "mpeg4-generic/90000/2", "1210", 44100, 1024},
	} {
		t.Run(ca.name, func(t *testing.T) {
			forma, err := format.Unmarshal(&psdp.MediaDescription{
				MediaName: psdp.MediaName{Media: "audio"},
				Attributes: []psdp.Attribute{
					{Key: "rtpmap", Value: "96 " + ca.rtpMap},
					{Key: "fmtp", Value: "96 mode=AAC-hbr; sizelength=13; indexlength=3; " +
						"indexdeltalength=3; config=" + ca.config},
				},
			}, "96")
			require.NoError(t, err)
			require.Equal(t, ca.clockRate, forma.ClockRate())
			require.Equal(t, "mpeg4-generic/"+strconv.Itoa(ca.clockRate)+"/2", forma.RTPMap())

			enc, err := forma.(*format.MPEG4Audio).CreateEncoder()
			require.NoError(t, err)

			au := bytes.Repeat([]byte{0x01}, 1000)
			pkts, err := enc.Encode([][]byte{au, au})
			require.NoError(t, err)
			require.Len(t, pkts, 2)
			require.Equal(t, ca.auDuration, pkts[1].Timestamp)
		})
	}
}
