package prober

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// bindIPv4Egress makes the socket send out the interface index. XNU reads the IP_PKTINFO
// control message of a UDP socket alone: on an ICMP one it drops the message without an
// error, and the routes pick the egress. IPv6 honors its message, so it needs no binding.
func bindIPv4Egress(fd, index int) error {
	err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_BOUND_IF, index)
	if err != nil {
		return fmt.Errorf("bind ICMP egress: %w", err)
	}

	return nil
}
