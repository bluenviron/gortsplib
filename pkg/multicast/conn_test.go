package multicast_test

import (
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bluenviron/gortsplib/v5/pkg/multicast"
	"github.com/bluenviron/gortsplib/v5/pkg/udpbufsize"
)

func TestWriteBuffer(t *testing.T) {
	t.Run("single", func(t *testing.T) {
		interfaces, err := net.Interfaces()
		require.NoError(t, err)
		var intf *net.Interface
		for _, candidate := range interfaces {
			if candidate.Flags&net.FlagMulticast != 0 {
				intf = &candidate
				break
			}
		}
		if intf == nil {
			t.Skip("no multicast-capable interfaces found")
		}

		conn, err := multicast.NewSingleConn(intf, "224.1.0.1:0", net.ListenPacket)
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck

		require.NoError(t, udpbufsize.SetWriteSize(conn, 10000))
		err = udpbufsize.SetWriteSize(conn, -1)
		require.ErrorContains(t, err, "unable to set UDP write buffer size")
	})

	t.Run("multi", func(t *testing.T) {
		conn, err := multicast.NewMultiConn("224.1.0.1:0", false, net.ListenPacket)
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck

		// Linux accepts 1 but clamps it to the minimum send buffer size.
		require.NoError(t, conn.SetWriteBuffer(1))
		require.NoError(t, udpbufsize.SetWriteSize(conn, 10000))
		err = udpbufsize.SetWriteSize(conn, 1)
		require.ErrorContains(t, err, "unable to set UDP write buffer size")
	})

	t.Run("multi read-only", func(t *testing.T) {
		conn, err := multicast.NewMultiConn("224.1.0.1:0", true, net.ListenPacket)
		require.NoError(t, err)
		defer conn.Close() //nolint:errcheck

		require.NoError(t, udpbufsize.SetWriteSize(conn, 1))
	})
}
