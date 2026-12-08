// Package writebuffer contains a function to set the write buffer size of a UDP socket.
//
// Deprecated: use udpbufsize instead.
package writebuffer

import (
	"syscall"

	"github.com/bluenviron/gortsplib/v5/pkg/udpbufsize"
)

// PacketConn is a packet connection.
//
// Deprecated: use udpbufsize.PacketConn instead.
type PacketConn = udpbufsize.PacketConn

// SetWriteBuffer sets the write buffer size of the UDP connection and checks that it was set correctly.
//
// Deprecated: use udpbufsize.SetWriteSize instead.
func SetWriteBuffer(pc PacketConn, size int) error {
	return udpbufsize.SetWriteSize(pc, size)
}

// SetWriteBufferRaw sets the write buffer size of the raw UDP connection and checks that it was set correctly.
//
// Deprecated: use udpbufsize.SetWriteSizeRaw instead.
func SetWriteBufferRaw(rc syscall.RawConn, size int) error {
	return udpbufsize.SetWriteSizeRaw(rc, size)
}
