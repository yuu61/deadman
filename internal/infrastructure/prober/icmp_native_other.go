//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package prober

import (
	"fmt"
	"net"

	"golang.org/x/net/icmp"
)

// listenNativeEcho opens an ICMP socket with the system's default buffers. Windows sends
// its direct probes on it; Linux has its own Send (icmp_linux.go), and only its tests do.
func (p *icmpPinger) listenNativeEcho(dest *net.IPAddr) (*nativeEchoConn, error) {
	index, err := nativeEchoInterface(p.source)
	if err != nil {
		return nil, err
	}

	raw, datagram, source := "ip6:ipv6-icmp", "udp6", "::"
	if dest.IP.To4() != nil {
		raw, datagram, source = "ip4:icmp", "udp4", "0.0.0.0"
	}

	network := datagram
	if p.privileged {
		network = raw
	}

	if addr, ok := p.source.Addr(); ok {
		// The net package resolves the zone again as it binds, and drops one it cannot.
		_, err = scopeID(addr.Zone())
		if err != nil {
			return nil, err
		}

		source = addr.String()
	}

	conn, err := icmp.ListenPacket(network, source)
	if err != nil {
		return nil, fmt.Errorf("open ICMP socket: %w", err)
	}

	return &nativeEchoConn{
		PacketConn: conn,
		v4:         conn.IPv4PacketConn(),
		v6:         conn.IPv6PacketConn(),
		ifIndex:    index,
	}, nil
}
