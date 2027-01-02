package prober

import (
	"fmt"
	"math"
	"net"
	"strconv"
)

// scopeID resolves an IPv6 zone to the interface index a socket address takes, 0 for no
// zone. A name comes before a number, as in getaddrinfo and the net package, and a written
// 0 is the default zone (RFC 4007), the same as none.
//
// A zone that names no interface is an error. The net package and x/net send to one as
// though no zone were written, which leaves the interface to the routes: the answer, or the
// loss, is then another link's.
func scopeID(zone string) (uint32, error) {
	if zone == "" {
		return 0, nil
	}

	iface, err := net.InterfaceByName(zone)
	if err == nil && iface.Index > 0 && iface.Index <= math.MaxInt32 {
		return uint32(iface.Index), nil
	}

	number, err := strconv.ParseUint(zone, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("no interface for the IPv6 zone %q", zone)
	}

	return uint32(number), nil
}
