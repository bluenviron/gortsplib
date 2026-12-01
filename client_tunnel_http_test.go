package gortsplib

import (
	"errors"
	"io"
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/base"
)

type clientTunnelHTTPWriteConn struct {
	net.Conn
	written []byte
	n       int
	err     error
}

func (c *clientTunnelHTTPWriteConn) Write(p []byte) (int, error) {
	c.written = append(c.written, p[:c.n]...)
	return c.n, c.err
}

func TestClientTunnelHTTPWriteCount(t *testing.T) {
	writeErr := errors.New("write failed")

	for _, ca := range []struct {
		name        string
		wireBytes   int
		wireErr     error
		expectedN   int
		expectedErr error
	}{
		{"complete write", 8, nil, 4, nil},
		{"complete write with error", 8, writeErr, 4, writeErr},
		{"incomplete padded block", 7, writeErr, 3, writeErr},
		{"short write without error", 2, nil, 0, io.ErrShortWrite},
	} {
		t.Run(ca.name, func(t *testing.T) {
			w := &clientTunnelHTTPWriteConn{n: ca.wireBytes, err: ca.wireErr}
			c := &clientTunnelHTTP{writeChan: w}
			n, err := c.Write([]byte("abcd"))
			require.ErrorIs(t, err, ca.expectedErr)
			require.Equal(t, ca.expectedN, n)
			require.Equal(t, "YWJjZA=="[:ca.wireBytes], string(w.written))
		})
	}
}

func TestClientTunnelHTTPRequestURL(t *testing.T) {
	for _, testCase := range []struct {
		name           string
		streamURL      *base.URL
		expectedTarget string
	}{
		{
			name:           "nil url",
			streamURL:      nil,
			expectedTarget: "/",
		},
		{
			name:           "empty path",
			streamURL:      mustParseURL("rtsp://localhost:8554"),
			expectedTarget: "/",
		},
		{
			name:           "path with query",
			streamURL:      mustParseURL("rtsp://localhost:8554/teststream?param=value"),
			expectedTarget: "/teststream?param=value",
		},
		{
			name:           "leading double slash",
			streamURL:      mustParseURL("rtsp://localhost:8554//teststream"),
			expectedTarget: "//teststream",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.expectedTarget, clientTunnelHTTPRequestURL(testCase.streamURL).RequestURI())
		})
	}
}
