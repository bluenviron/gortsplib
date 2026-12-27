// Package multicast contains multicast connections.
package multicast

import (
	"fmt"
	"net"
	"syscall"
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
