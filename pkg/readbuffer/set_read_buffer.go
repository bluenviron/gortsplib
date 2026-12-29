// Package readbuffer contains a function to set the read buffer size of a UDP socket.
//
// Deprecated: use udpbufsize instead.
package readbuffer

import (
	"syscall"

	"github.com/bluenviron/gortsplib/v5/pkg/udpbufsize"
)

// PacketConn is a packet connection.
//
// Deprecated: use udpbufsize.PacketConn instead.
type PacketConn = udpbufsize.PacketConn

// SetReadBuffer sets the read buffer size of the UDP connection and checks that it was set correctly.
//
// Deprecated: use udpbufsize.SetReadSize instead.
func SetReadBuffer(pc PacketConn, size int) error {
	return udpbufsize.SetReadSize(pc, size)
}

// SetReadBufferRaw sets the read buffer size of the raw UDP connection and checks that it was set correctly.
//
// Deprecated: use udpbufsize.SetReadSizeRaw instead.
func SetReadBufferRaw(rc syscall.RawConn, size int) error {
	return udpbufsize.SetReadSizeRaw(rc, size)
}
