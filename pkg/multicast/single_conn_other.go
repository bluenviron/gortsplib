//go:build !linux

package multicast

import (
	"net"
	"strconv"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

func listenMulticastSocket(
	addr *net.UDPAddr,
	listenPacket func(network, address string) (net.PacketConn, error),
) (net.PacketConn, error) {
	if addr.IP.To4() != nil {
		return listenPacket("udp4", "224.0.0.0:"+strconv.Itoa(addr.Port))
	}

	// Passing a multicast address makes net.ListenPacket use a reusable
	// wildcard socket, allowing distinct groups to use the same port.
	return listenPacket("udp6", net.JoinHostPort(addr.IP.String(), strconv.Itoa(addr.Port)))
}

func joinMulticastGroup(conn net.PacketConn, addr *net.UDPAddr, intf *net.Interface) error {
	if addr.IP.To4() != nil {
		return ipv4.NewPacketConn(conn).JoinGroup(intf, addr)
	}

	return ipv6.NewPacketConn(conn).JoinGroup(intf, addr)
}

func setMulticastOutput(conn *net.UDPConn, ip net.IP, intf *net.Interface) error {
	if ip.To4() != nil {
		connIP := ipv4.NewPacketConn(conn)
		err := connIP.SetMulticastInterface(intf)
		if err != nil {
			return err
		}

		return connIP.SetMulticastTTL(multicastTTL)
	}

	connIP := ipv6.NewPacketConn(conn)
	err := connIP.SetMulticastInterface(intf)
	if err != nil {
		return err
	}

	return connIP.SetMulticastHopLimit(multicastTTL)
}

// NewSingleConn allocates a single-interface multicast connection.
func NewSingleConn(
	intf *net.Interface,
	address string,
	listenPacket func(network, address string) (net.PacketConn, error),
) (Conn, error) {
	addr, err := resolveMulticastAddr(address)
	if err != nil {
		return nil, err
	}

	tmp, err := listenMulticastSocket(addr, listenPacket)
	if err != nil {
		return nil, err
	}

	conn := tmp.(*net.UDPConn)
	err = joinMulticastGroup(conn, addr, intf)
	if err != nil {
		conn.Close() //nolint:errcheck
		return nil, err
	}

	err = setMulticastOutput(conn, addr.IP, intf)
	if err != nil {
		conn.Close() //nolint:errcheck
		return nil, err
	}

	var zone string
	if intf != nil {
		zone = intf.Name
	}

	return &singleConn{UDPConn: conn, zone: zone}, nil
}
