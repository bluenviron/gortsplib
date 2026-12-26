package multicast

import (
	"fmt"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// https://cs.opensource.google/go/x/net/+/refs/tags/v0.15.0:ipv4/sys_asmreq.go;l=51
func setIPMreqInterface(mreq *syscall.IPMreq, intf *net.Interface) error {
	addrs, err := intf.Addrs()
	if err != nil {
		return err
	}

	for _, addr := range addrs {
		switch addr := addr.(type) {
		case *net.IPAddr:
			if ip := addr.IP.To4(); ip != nil {
				copy(mreq.Interface[:], ip)
				return nil
			}
		case *net.IPNet:
			if ip := addr.IP.To4(); ip != nil {
				copy(mreq.Interface[:], ip)
				return nil
			}
		}
	}

	return fmt.Errorf("no such interface")
}

func openMulticastSocket(
	addr *net.UDPAddr,
	intf *net.Interface,
	bindDevice bool,
	configure func(int) error,
) (*net.UDPConn, error) {
	var family int
	var bindAddr syscall.Sockaddr

	if ip := addr.IP.To4(); ip != nil {
		family = syscall.AF_INET
		bindAddr = &syscall.SockaddrInet4{Port: addr.Port, Addr: [4]byte(ip)}
	} else {
		family = syscall.AF_INET6
		sa := &syscall.SockaddrInet6{Port: addr.Port}
		// An IPv6 multicast group can require a zone when binding. Bind to
		// the wildcard address when receiving on multiple interfaces.
		if intf != nil {
			sa.Addr = [16]byte(addr.IP.To16())
			sa.ZoneId = uint32(intf.Index)
		}
		bindAddr = sa
	}

	sock, err := syscall.Socket(family, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, syscall.IPPROTO_UDP)
	if err != nil {
		return nil, err
	}

	file := os.NewFile(uintptr(sock), "")
	defer file.Close() //nolint:errcheck

	err = syscall.SetsockoptInt(sock, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	if err != nil {
		return nil, err
	}

	if family == syscall.AF_INET6 {
		err = syscall.SetsockoptInt(sock, syscall.IPPROTO_IPV6, syscall.IPV6_V6ONLY, 1)
		if err != nil {
			return nil, err
		}

		// Only receive groups joined by this socket, not by other sockets
		// sharing this port.
		err = syscall.SetsockoptInt(sock, syscall.IPPROTO_IPV6, unix.IPV6_MULTICAST_ALL, 0)
		if err != nil {
			return nil, err
		}
	}

	if bindDevice {
		err = syscall.SetsockoptString(sock, syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, intf.Name)
		if err != nil {
			return nil, err
		}
	}

	err = syscall.Bind(sock, bindAddr)
	if err != nil {
		return nil, err
	}

	err = configure(sock)
	if err != nil {
		return nil, err
	}

	conn, err := net.FilePacketConn(file)
	if err != nil {
		return nil, err
	}

	return conn.(*net.UDPConn), nil
}

func joinMulticastGroup(sock int, ip net.IP, intf *net.Interface) error {
	if ip4 := ip.To4(); ip4 != nil {
		mreq := syscall.IPMreq{Multiaddr: [4]byte(ip4)}
		err := setIPMreqInterface(&mreq, intf)
		if err != nil {
			return err
		}

		return syscall.SetsockoptIPMreq(sock, syscall.IPPROTO_IP, syscall.IP_ADD_MEMBERSHIP, &mreq)
	}

	mreq := syscall.IPv6Mreq{Multiaddr: [16]byte(ip.To16()), Interface: uint32(intf.Index)}
	return syscall.SetsockoptIPv6Mreq(sock, syscall.IPPROTO_IPV6, syscall.IPV6_JOIN_GROUP, &mreq)
}

func setMulticastOutput(sock int, ip net.IP, intf *net.Interface) error {
	if ip.To4() != nil {
		err := syscall.SetsockoptIPMreqn(sock, syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF,
			&syscall.IPMreqn{Ifindex: int32(intf.Index)})
		if err != nil {
			return err
		}

		return syscall.SetsockoptInt(sock, syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, multicastTTL)
	}

	err := syscall.SetsockoptInt(sock, syscall.IPPROTO_IPV6, syscall.IPV6_MULTICAST_IF, intf.Index)
	if err != nil {
		return err
	}

	return syscall.SetsockoptInt(sock, syscall.IPPROTO_IPV6, syscall.IPV6_MULTICAST_HOPS, multicastTTL)
}

// NewSingleConn allocates a single-interface multicast connection.
func NewSingleConn(
	intf *net.Interface,
	address string,
	_ func(network, address string) (net.PacketConn, error),
) (Conn, error) {
	addr, err := resolveMulticastAddr(address)
	if err != nil {
		return nil, err
	}

	conn, err := openMulticastSocket(addr, intf, true, func(sock int) error {
		err2 := joinMulticastGroup(sock, addr.IP, intf)
		if err2 != nil {
			return err2
		}

		return setMulticastOutput(sock, addr.IP, intf)
	})
	if err != nil {
		return nil, err
	}

	return &singleConn{conn: conn, zone: intf.Name}, nil
}
