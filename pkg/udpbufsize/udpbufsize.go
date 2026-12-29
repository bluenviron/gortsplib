// Package udpbufsize contains functions to set the read and write buffer size of a UDP socket.
package udpbufsize

import "syscall"

// PacketConn is a packet connection.
type PacketConn interface {
	SyscallConn() (syscall.RawConn, error)
}

// SetReadSize sets the read buffer size of the UDP connection and checks that it was set correctly.
func SetReadSize(pc PacketConn, size int) error {
	rawConn, err := pc.SyscallConn()
	if err != nil {
		return err
	}

	return SetReadSizeRaw(rawConn, size)
}

// SetReadSizeRaw sets the read buffer size of the raw UDP connection and checks that it was set correctly.
func SetReadSizeRaw(rc syscall.RawConn, size int) error {
	var err2 error

	err := rc.Control(func(fd uintptr) {
		err2 = setReadSizeRawInControl(fd, size)
	})
	if err != nil {
		return err
	}

	return err2
}

// SetWriteSize sets the write buffer size of the UDP connection and checks that it was set correctly.
func SetWriteSize(pc PacketConn, size int) error {
	type writeSyscallConnsPriver interface {
		WriteSyscallConns() ([]syscall.RawConn, error)
	}

	if multi, ok := pc.(writeSyscallConnsPriver); ok {
		rawConns, err := multi.WriteSyscallConns()
		if err != nil {
			return err
		}

		for _, rawConn := range rawConns {
			err = SetWriteSizeRaw(rawConn, size)
			if err != nil {
				return err
			}
		}

		return nil
	}

	rawConn, err := pc.SyscallConn()
	if err != nil {
		return err
	}

	return SetWriteSizeRaw(rawConn, size)
}

// SetWriteSizeRaw sets the write buffer size of the raw UDP connection and checks that it was set correctly.
func SetWriteSizeRaw(rc syscall.RawConn, size int) error {
	var err2 error

	err := rc.Control(func(fd uintptr) {
		err2 = setWriteSizeRawInControl(fd, size)
	})
	if err != nil {
		return err
	}

	return err2
}
