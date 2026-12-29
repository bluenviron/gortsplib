package rtptime_test

import (
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/rtptime"
)

type dummyTrack struct {
	clockRate    int
	ptsEqualsDTS bool
}

func (t *dummyTrack) ClockRate() int {
	return t.clockRate
}

func (t *dummyTrack) PTSEqualsDTS(*rtp.Packet) bool {
	return t.ptsEqualsDTS
}

func TestGlobalDecoder(t *testing.T) {
	now := time.Date(2008, time.May, 20, 22, 15, 20, 0, time.UTC)
	g := &rtptime.GlobalDecoder{
		TimeNow: func() time.Time { return now },
	}
	g.Initialize()

	t1 := &dummyTrack{clockRate: 90000}
	t2 := &dummyTrack{clockRate: 48000, ptsEqualsDTS: true}

	_, ok := g.Decode(t1, &rtp.Packet{})
	require.False(t, ok)

	t1.ptsEqualsDTS = true
	pts, ok := g.Decode(t1, &rtp.Packet{Header: rtp.Header{Timestamp: 22500}})
	require.True(t, ok)
	require.Equal(t, int64(0), pts)

	now = now.Add(2 * time.Second)

	pts, ok = g.Decode(t1, &rtp.Packet{Header: rtp.Header{Timestamp: 22500 + 90000}})
	require.True(t, ok)
	require.Equal(t, int64(90000), pts)

	now = now.Add(4 * time.Second)

	pts, ok = g.Decode(t2, &rtp.Packet{Header: rtp.Header{Timestamp: 33100}})
	require.True(t, ok)
	require.Equal(t, int64(240000), pts)

	pts, ok = g.Decode(t2, &rtp.Packet{Header: rtp.Header{Timestamp: 33100 + 48000}})
	require.True(t, ok)
	require.Equal(t, int64(288000), pts)
}

func TestGlobalDecoderInvalidClockRate(t *testing.T) {
	g := &rtptime.GlobalDecoder{}
	g.Initialize()

	tr := &dummyTrack{clockRate: 0, ptsEqualsDTS: true}

	_, ok := g.Decode(tr, &rtp.Packet{Header: rtp.Header{Timestamp: 90000}})
	require.False(t, ok)
}
