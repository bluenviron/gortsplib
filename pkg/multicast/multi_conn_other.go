//go:build !linux

package multicast

import (
	"fmt"
	"net"
)

// NewMultiConn allocates a multi-interface multicast connection.
func NewMultiConn(
	address string,
	readOnly bool,
	listenPacket func(network, address string) (net.PacketConn, error),
) (Conn, error) {
	addr, err := resolveMulticastAddr(address)
	if err != nil {
		return nil, err
	}

	intfs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}

	tmp, err := listenMulticastSocket(addr, listenPacket)
	if err != nil {
		return nil, err
	}

	conn := &multiConn{conn: tmp.(Conn)}
	var enabledInterfaces []*net.Interface //nolint:prealloc

	for i := range intfs {
		intf := &intfs[i]
		if intf.Flags&net.FlagMulticast == 0 {
			continue
		}

		if err2 := joinMulticastGroup(conn.conn, addr, intf); err2 == nil {
			enabledInterfaces = append(enabledInterfaces, intf)
		}
	}

	if len(enabledInterfaces) == 0 {
		conn.Close() //nolint:errcheck
		return nil, fmt.Errorf("no multicast-capable interfaces found")
	}

	if !readOnly {
		addr.Port = conn.LocalAddr().(*net.UDPAddr).Port
		conn.writers = make([]multiConnWriter, 0, len(enabledInterfaces))

		for _, intf := range enabledInterfaces {
			tmp, err = listenMulticastSocket(addr, listenPacket)
			if err != nil {
				conn.Close() //nolint:errcheck
				return nil, err
			}

			writeConn := tmp.(*net.UDPConn)
			err = setMulticastOutput(writeConn, addr.IP, intf)
			if err != nil {
				writeConn.Close() //nolint:errcheck
				conn.Close()      //nolint:errcheck
				return nil, err
			}

			conn.writers = append(conn.writers, multiConnWriter{conn: writeConn, zone: intf.Name})
		}
	}

	return conn, nil
}
