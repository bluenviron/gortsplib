package udpbufsize_test

import (
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/udpbufsize"
)

func TestSetReadBuffer(t *testing.T) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	require.NoError(t, err)
	defer pc.Close() //nolint:errcheck

	err = udpbufsize.SetReadSize(pc, 10000)
	require.NoError(t, err)
}

func TestSetReadBufferRaw(t *testing.T) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	require.NoError(t, err)
	defer pc.Close() //nolint:errcheck

	rawConn, err := pc.SyscallConn()
	require.NoError(t, err)

	err = udpbufsize.SetReadSizeRaw(rawConn, 10000)
	require.NoError(t, err)
}

func TestSetReadBufferClosed(t *testing.T) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	require.NoError(t, err)
	require.NoError(t, pc.Close())

	err = udpbufsize.SetReadSize(pc, 10000)
	require.Error(t, err)
}

func TestSetWriteBuffer(t *testing.T) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	require.NoError(t, err)
	defer pc.Close() //nolint:errcheck

	err = udpbufsize.SetWriteSize(pc, 10000)
	require.NoError(t, err)
}

func TestSetWriteBufferRaw(t *testing.T) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	require.NoError(t, err)
	defer pc.Close() //nolint:errcheck

	rawConn, err := pc.SyscallConn()
	require.NoError(t, err)

	err = udpbufsize.SetWriteSizeRaw(rawConn, 10000)
	require.NoError(t, err)
}

func TestSetWriteBufferClosed(t *testing.T) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	require.NoError(t, err)
	require.NoError(t, pc.Close())

	err = udpbufsize.SetWriteSize(pc, 10000)
	require.Error(t, err)
}
