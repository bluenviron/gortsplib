package gortsplib

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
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

func readClientTunnelHTTPHeader(t *testing.T, c net.Conn) string {
	t.Helper()

	var buf []byte
	b := make([]byte, 1)
	for !strings.HasSuffix(string(buf), "\r\n\r\n") {
		_, err := c.Read(b)
		require.NoError(t, err)
		buf = append(buf, b[0])
	}
	return string(buf)
}

func TestClientTunnelHTTPSessionCookieLowercase(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	serverDone := make(chan struct{})
	defer func() { <-serverDone }()

	go func() {
		defer close(serverDone)

		nconn1, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn1.Close()

		// LIVE555 accepts the session cookie only in lowercase.
		require.Contains(t, readClientTunnelHTTPHeader(t, nconn1), "\r\nx-sessioncookie: ")

		_, err2 = nconn1.Write([]byte("HTTP/1.1 200 OK\r\n" +
			"Content-Type: application/x-rtsp-tunnelled\r\n\r\n"))
		require.NoError(t, err2)

		nconn2, err2 := l.Accept()
		require.NoError(t, err2)
		defer nconn2.Close()

		require.Contains(t, readClientTunnelHTTPHeader(t, nconn2), "\r\nx-sessioncookie: ")
	}()

	c, err := newClientTunnelHTTP(context.Background(), l.Addr().String(), false, nil,
		(&net.Dialer{}).DialContext, nil, nil, func(*http.Request) {})
	require.NoError(t, err)
	c.Close()
}
