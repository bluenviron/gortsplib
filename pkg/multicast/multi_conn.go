package multicast

import (
	"net"
	"syscall"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/udpbufsize"
)

type multiConnWriter struct {
	conn *net.UDPConn
	zone string
}

// multiConn is a multicast connection that works in parallel on all interfaces.
type multiConn struct {
	conn    Conn
	writers []multiConnWriter
}

// Close implements Conn.
func (c *multiConn) Close() error {
	for _, writer := range c.writers {
		writer.conn.Close() //nolint:errcheck
	}
	c.conn.Close() //nolint:errcheck
	return nil
}

// LocalAddr implements Conn.
func (c *multiConn) LocalAddr() net.Addr {
	return c.conn.LocalAddr()
}

// SetDeadline implements Conn.
func (c *multiConn) SetDeadline(t time.Time) error {
	err1 := c.SetReadDeadline(t)
	err2 := c.SetWriteDeadline(t)

	if err1 != nil {
		return err1
	}
	return err2
}

// SetReadDeadline implements Conn.
func (c *multiConn) SetReadDeadline(t time.Time) error {
	return c.conn.SetReadDeadline(t)
}

// SetWriteDeadline implements Conn.
func (c *multiConn) SetWriteDeadline(t time.Time) error {
	var err error
	for _, writer := range c.writers {
		err2 := writer.conn.SetWriteDeadline(t)
		if err == nil {
			err = err2
		}
	}
	return err
}

// ReadFrom implements Conn.
func (c *multiConn) ReadFrom(p []byte) (int, net.Addr, error) {
	return c.conn.ReadFrom(p)
}

// WriteTo implements Conn.
func (c *multiConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	udpAddr := addr.(*net.UDPAddr)

	var n int
	var err error

	for _, writer := range c.writers {
		var err2 error
		n, err2 = writer.conn.WriteToUDP(b, addMulticastZone(udpAddr, writer.zone))
		if err == nil {
			err = err2
		}
	}

	return n, err
}

// SetReadBuffer implements Conn.
func (c *multiConn) SetReadBuffer(bytes int) error {
	return c.conn.SetReadBuffer(bytes)
}

// SetWriteBuffer implements Conn.
func (c *multiConn) SetWriteBuffer(bytes int) error {
	for _, writer := range c.writers {
		err := udpbufsize.SetWriteSize(writer.conn, bytes)
		if err != nil {
			return err
		}
	}
	return nil
}

// SetReadDeadline implements Conn.
func (c *multiConn) SyscallConn() (syscall.RawConn, error) {
	return c.conn.SyscallConn()
}
