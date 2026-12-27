package multicast

import (
	"net"
	"syscall"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/udpbufsize"
)

// singleConn is a multicast connection that works on a single interface.
type singleConn struct {
	conn *net.UDPConn
	zone string
}

// Close implements Conn.
func (c *singleConn) Close() error {
	return c.conn.Close()
}

// LocalAddr implements Conn.
func (c *singleConn) LocalAddr() net.Addr {
	return c.conn.LocalAddr()
}

// SetDeadline implements Conn.
func (c *singleConn) SetDeadline(t time.Time) error {
	return c.conn.SetDeadline(t)
}

// SetReadDeadline implements Conn.
func (c *singleConn) SetReadDeadline(t time.Time) error {
	return c.conn.SetReadDeadline(t)
}

// SetWriteDeadline implements Conn.
func (c *singleConn) SetWriteDeadline(t time.Time) error {
	return c.conn.SetWriteDeadline(t)
}

// ReadFrom implements Conn.
func (c *singleConn) ReadFrom(b []byte) (int, net.Addr, error) {
	return c.conn.ReadFrom(b)
}

// WriteTo implements Conn.
func (c *singleConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	udpAddr := addMulticastZone(addr.(*net.UDPAddr), c.zone)
	return c.conn.WriteToUDP(b, udpAddr)
}

// SetReadBuffer implements Conn.
func (c *singleConn) SetReadBuffer(bytes int) error {
	return c.conn.SetReadBuffer(bytes)
}

// SetWriteBuffer implements Conn.
func (c *singleConn) SetWriteBuffer(bytes int) error {
	return udpbufsize.SetWriteSize(c.conn, bytes)
}

// SetWriteDeadline implements Conn.
func (c *singleConn) SyscallConn() (syscall.RawConn, error) {
	return c.conn.SyscallConn()
}
