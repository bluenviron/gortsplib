package multicast

import (
	"fmt"
	"net"
)

// NewMultiConn allocates a multi-interface multicast connection.
func NewMultiConn(
	address string,
	readOnly bool,
	_ func(network, address string) (net.PacketConn, error),
) (Conn, error) {
	addr, err := resolveMulticastAddr(address)
	if err != nil {
		return nil, err
	}

	intfs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}

	var enabledInterfaces []*net.Interface //nolint:prealloc

	readConn, err := openMulticastSocket(addr, nil, false, func(sock int) error {
		for i := range intfs {
			intf := &intfs[i]
			if intf.Flags&net.FlagMulticast == 0 {
				continue
			}

			if err2 := joinMulticastGroup(sock, addr.IP, intf); err2 == nil {
				enabledInterfaces = append(enabledInterfaces, intf)
			}
		}

		if len(enabledInterfaces) == 0 {
			return fmt.Errorf("no multicast-capable interfaces found")
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	conn := &multiConn{conn: readConn}

	if !readOnly {
		addr.Port = readConn.LocalAddr().(*net.UDPAddr).Port
		conn.writers = make([]multiConnWriter, 0, len(enabledInterfaces))

		for _, intf := range enabledInterfaces {
			writeConn, err2 := openMulticastSocket(addr, intf, false, func(sock int) error {
				return setMulticastOutput(sock, addr.IP, intf)
			})
			if err2 != nil {
				conn.Close() //nolint:errcheck
				return nil, err2
			}

			conn.writers = append(conn.writers, multiConnWriter{conn: writeConn, zone: intf.Name})
		}
	}

	return conn, nil
}
