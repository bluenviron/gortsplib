// Package multicast contains multicast connections.
package multicast

import (
	"fmt"
	"net"
	"syscall"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/udpbufsize"
)

const (
	// same as GStreamer's rtspsrc
	multicastTTL = 16
)

func resolveMulticastAddr(address string) (*net.UDPAddr, error) {
	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, err
	}

	if !addr.IP.IsMulticast() {
		return nil, fmt.Errorf("not a multicast address: %s", address)
	}

	return addr, nil
}

func addMulticastZone(addr *net.UDPAddr, zone string) *net.UDPAddr {
	if zone != "" && addr.IP.To4() == nil && addr.IP.IsMulticast() {
		scopedAddr := *addr
		scopedAddr.Zone = zone
		return &scopedAddr
	}
	return addr
}

// Conn is a multicast connection.
type Conn interface {
	net.PacketConn
	SetReadBuffer(int) error
	SetWriteBuffer(int) error
	SyscallConn() (syscall.RawConn, error)
}

// singleConn is a multicast connection that works on a single interface.
type singleConn struct {
	*net.UDPConn
	zone string
}

// SetWriteBuffer implements Conn.
func (c *singleConn) SetWriteBuffer(bytes int) error {
	return udpbufsize.SetWriteSize(c.UDPConn, bytes)
}

// WriteTo implements Conn.
func (c *singleConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	udpAddr := addMulticastZone(addr.(*net.UDPAddr), c.zone)
	return c.UDPConn.WriteToUDP(b, udpAddr)
}

type multiConnWriter struct {
	conn *net.UDPConn
	zone string
}

// multiConn is a multicast connection that works in parallel on all interfaces.
type multiConn struct {
	Conn
	writers []multiConnWriter
}

// Close implements Conn.
func (c *multiConn) Close() error {
	for _, writer := range c.writers {
		writer.conn.Close() //nolint:errcheck
	}
	c.Conn.Close() //nolint:errcheck
	return nil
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

// SetDeadline implements Conn.
func (c *multiConn) SetDeadline(t time.Time) error {
	err := c.SetReadDeadline(t)
	writeErr := c.SetWriteDeadline(t)
	if err != nil {
		return err
	}
	return writeErr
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
