package base_test

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/base"
)

func mustParseURL(s string) *base.URL {
	u, err := base.ParseURL(s)
	if err != nil {
		panic(err)
	}
	return u
}

func TestParseURL(t *testing.T) {
	for _, ca := range []struct {
		name string
		enc  string
		u    *base.URL
	}{
		{
			"ipv6 stateless",
			`rtsp://user:pa%23ss@[fe80::a8f4:3219:f33e:a072%25wl0]:8554/prox%23ied`,
			&base.URL{
				Scheme: "rtsp",
				Host:   "[fe80::a8f4:3219:f33e:a072%wl0]:8554",
				Path:   "/prox#ied",
				User:   url.UserPassword("user", "pa#ss"),
			},
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			u, err := base.ParseURL(ca.enc)
			require.NoError(t, err)
			require.Equal(t, ca.u, u)
		})
	}
}

func TestURLParseErrors(t *testing.T) {
	for _, ca := range []struct {
		name string
		enc  string
		err  string
	}{
		{
			"invalid",
			"rtsp://[invalid",
			"parse \"rtsp://[invalid\": missing ']' in host",
		},
		{
			"unsupported scheme",
			"http://testing",
			"unsupported scheme",
		},
		{
			"uppercase scheme",
			"RTSP://testing",
			"unsupported scheme",
		},
		{
			"missing host",
			"rtsp:///path",
			"URLs without hostnames are not supported",
		},
		{
			"missing hostname with port",
			"rtsp://:8554/path",
			"URLs without hostnames are not supported",
		},
		{
			"missing slashes",
			"rtsp:testing",
			"unsupported scheme",
		},
		{
			"with fragment",
			"rtsp://localhost:8554/teststream#fragment",
			"URLs with fragments are not supported",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			_, err := base.ParseURL(ca.enc)
			require.EqualError(t, err, ca.err)
		})
	}
}

func TestURLRequestURI(t *testing.T) {
	for _, ca := range []struct {
		name string
		enc  string
		uri  string
	}{
		{
			"base",
			"rtsp://localhost:8554/test/stream",
			"/test/stream",
		},
		{
			"query",
			"rtsp://localhost:8554/test/stream?key=val",
			"/test/stream?key=val",
		},
		{
			"credentials",
			"rtsp://user:pass@localhost:8554/test/stream",
			"/test/stream",
		},
		{
			"escaped",
			"rtsp://localhost:8554/test/prox%23ied",
			"/test/prox%23ied",
		},
		{
			"no path",
			"rtsp://localhost:8554",
			"/",
		},
	} {
		t.Run(ca.name, func(t *testing.T) {
			require.Equal(t, ca.uri, mustParseURL(ca.enc).RequestURI())
		})
	}
}

func TestURLClone(t *testing.T) {
	u := mustParseURL("rtsp://localhost:8554/test/stream")
	u2 := u.Clone()
	u.Host = "otherhost"

	require.Equal(t, &base.URL{
		Scheme: "rtsp",
		Host:   "otherhost",
		Path:   "/test/stream",
	}, u)

	require.Equal(t, &base.URL{
		Scheme: "rtsp",
		Host:   "localhost:8554",
		Path:   "/test/stream",
	}, u2)
}

func TestURLCloneWithoutCredentials(t *testing.T) {
	u := mustParseURL("rtsp://user:pass@localhost:8554/test/stream")
	u2 := u.CloneWithoutCredentials()
	u.Host = "otherhost"

	require.Equal(t, &base.URL{
		Scheme: "rtsp",
		Host:   "otherhost",
		Path:   "/test/stream",
		User:   url.UserPassword("user", "pass"),
	}, u)

	require.Equal(t, &base.URL{
		Scheme: "rtsp",
		Host:   "localhost:8554",
		Path:   "/test/stream",
	}, u2)
}
