//go:build linux

package prober

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// AF_PACKET-based link transport. Sending a frame whose L2 destination is the
// gateway's MAC is what forces the next-hop; the kernel adds the Ethernet header
// for SOCK_DGRAM, so we hand it the L3 packet and the destination MAC.

const (
	// neighborResolveTimeout bounds how long resolveGateway waits for the kernel to
	// populate the neighbor cache (ARP or NDP) after a nudge.
	neighborResolveTimeout = 500 * time.Millisecond
	// neighborPollInterval is the neighbor-cache re-read cadence.
	neighborPollInterval = 50 * time.Millisecond
	// neighborKickPort is the (discard) UDP port we write to so the kernel resolves
	// the gateway; the datagram itself is irrelevant.
	neighborKickPort = "9"
)

// htons converts a uint16 from host to network byte order: the big-endian bytes of v,
// read back in the host's byte order (the identity on a big-endian host).
func htons(v uint16) uint16 {
	var b [2]byte

	binary.BigEndian.PutUint16(b[:], v)

	return binary.NativeEndian.Uint16(b[:])
}

type afpacketTransport struct{}

// newLinkTransport returns the Linux AF_PACKET transport. It is stateless: each
// send opens and closes its own socket, so concurrent probes never share an fd.
func newLinkTransport() (linkTransport, error) { return afpacketTransport{}, nil }

// send takes the send instant right before sendto, as the direct prober does
// (sendProbe), so opening the packet socket is not part of the RTT.
func (afpacketTransport) send(
	iface *net.Interface,
	dstMAC net.HardwareAddr,
	ethertype uint16,
	l3 []byte,
) (time.Time, error) {
	proto := int(htons(ethertype))

	fd, err := unix.Socket(
		unix.AF_PACKET,
		unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC,
		proto,
	)
	if err != nil {
		return time.Time{}, fmt.Errorf("open a packet socket: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()

	// sockaddr_ll carries at most 8 address bytes; a longer one would be sent truncated.
	var addr [8]byte

	n := len(dstMAC)
	if n > len(addr) {
		return time.Time{}, fmt.Errorf(
			"nexthop: link-layer address %s is longer than %d bytes",
			dstMAC,
			len(addr),
		)
	}

	copy(addr[:], dstMAC)

	halen := uint8(n)

	// The destination MAC and egress ifindex go on the Sendto sockaddr, not a
	// bind: with SOCK_DGRAM the kernel frames the L3 packet to this MAC out this
	// interface.
	ll := unix.SockaddrLinklayer{
		Protocol: htons(ethertype),
		Ifindex:  iface.Index,
		Halen:    halen,
		Addr:     addr,
	}

	sent := time.Now()

	err = unix.Sendto(fd, l3, 0, &ll)
	if err != nil {
		return time.Time{}, fmt.Errorf("send a link-layer frame: %w", err)
	}

	return sent, nil
}

// resolveGateway reads the gateway's MAC from the kernel neighbor cache (ARP for IPv4,
// NDP for IPv6), through a targeted netlink RTM_GETNEIGH query, which also tells the entry's NUD
// state. It prefers a REACHABLE entry: a merely STALE one can hold an outdated MAC (a
// gateway replaced, or an address moved, with no gratuitous ARP or NA), and because an
// AF_PACKET send bypasses the kernel neighbor subsystem nothing else would ever
// revalidate it. When the entry is not REACHABLE it kicks the kernel (a real datagram to
// the gateway) to drive NUD, letting the kernel's own ARP / NDP state machine own
// resolution rather than racing it, then polls for the refreshed entry, falling back to
// the stale MAC if revalidation does not complete in time. Recovery from a changed MAC is
// eventual, not immediate: the entry must traverse DELAY/PROBE (and FAILED, when the old
// MAC is gone), which spans a few failed rounds — during which the stale MAC is reused
// and the host correctly reads X — before the new MAC is learned.
func (afpacketTransport) resolveGateway(
	ctx context.Context,
	iface *net.Interface,
	nexthop net.IP,
) (net.HardwareAddr, error) {
	mac, err := resolveNeighbor(ctx,
		func(ctx context.Context) (net.HardwareAddr, nudState, error) {
			return neighLookup(ctx, iface.Index, nexthop)
		},
		func(ctx context.Context) error { return kickNeighbor(ctx, iface, nexthop) },
	)
	if err != nil {
		return nil, fmt.Errorf("nexthop: %s on %s: %w", nexthop, iface.Name, err)
	}

	return mac, nil
}

// errGatewayUnasked is a gateway the kernel was not seen asking by ARP or NDP, so nothing was
// observed of it.
var errGatewayUnasked = errors.New("nexthop: the kernel did not ask for the gateway's address")

// resolveNeighbor waits for revalidation within the neighbor budget. The gateway was silent
// only if the kernel was seen asking it in that time. A kick that succeeds does not say so:
// the datagram can leave without the kernel having to ask (a route of the gateway's own
// address through another router, a link that resolves nothing), and one to an IPv4 gateway
// is dropped without an error when the neighbor table is full. Nor does the state left at
// the end: FAILED can be from an earlier round, and the kernel can drop an entry it was
// asking about.
//
// Lookup errors observed no gateway and must not count as loss. A lookup the budget cuts off
// after the kick is not such an error.
func resolveNeighbor(
	ctx context.Context,
	lookup func(context.Context) (net.HardwareAddr, nudState, error),
	kick func(context.Context) error,
) (net.HardwareAddr, error) {
	ctx, cancel := context.WithTimeout(ctx, neighborResolveTimeout)
	defer cancel()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	mac, state, err := lookup(ctx)
	if err != nil || state.confirmed() {
		return mac, err
	}

	unasked := errors.Join(errGatewayUnasked, kick(ctx))

	return pollNeighbor(ctx, lookup, mac, state, unasked)
}

// pollNeighbor reads the gateway's entry until it is confirmed. If ctx ends first, the latest
// usable MAC serves while the kernel's NUD revalidation continues. Without one the gateway
// was silent if the kernel was seen asking it, whoever made it ask, and the outcome is unasked
// otherwise. mac and state are the reading from before the kick; the next one is right after
// it, before the question can be over.
func pollNeighbor(
	ctx context.Context,
	lookup func(context.Context) (net.HardwareAddr, nudState, error),
	mac net.HardwareAddr,
	state nudState,
	unasked error,
) (net.HardwareAddr, error) {
	unresolved := unasked

	ticker := time.NewTicker(neighborPollInterval)
	defer ticker.Stop()

	for {
		if state.asking() {
			unresolved = errGatewayUnresolved
		}

		nextMAC, nextState, err := lookup(ctx)
		awaitExpiry(ctx, err)

		if ctx.Err() != nil {
			if mac != nil {
				return mac, nil
			}

			return nil, unresolved
		}

		if err != nil || nextState.confirmed() {
			return nextMAC, err
		}

		mac, state = nextMAC, nextState

		select {
		case <-ctx.Done(): // the next lookup is cut off.
		case <-ticker.C:
		}
	}
}

// awaitExpiry waits for ctx to end when err is a timeout and ctx's deadline has passed, and
// returns at once otherwise. A socket given the same deadline can time out before the
// context's own timer fires.
func awaitExpiry(ctx context.Context, err error) {
	if deadline, ok := ctx.Deadline(); ok && isTimeout(err) && !time.Now().Before(deadline) {
		<-ctx.Done()
	}
}

// kickNeighbor nudges the kernel to resolve gw by writing a datagram toward it, so
// the neighbor entry (ARP for IPv4, NDP for IPv6) lands in the cache. The socket is
// bound to iface (SO_BINDTODEVICE) so the entry lands on the intended egress device —
// otherwise normal/policy routing could resolve gw on a different interface and the
// later cache lookup by interface would miss. A link-local gateway also needs the
// zone on the address, or the dial cannot pick the link. The only purpose is the side
// effect of triggering resolution, so an error means that the gateway was not asked: a
// firewall on this host that drops the datagram, for one, refuses the write.
func kickNeighbor(ctx context.Context, iface *net.Interface, gw net.IP) error {
	ctx, cancel := context.WithTimeout(ctx, neighborPollInterval)
	defer cancel()

	host := gw.String()
	if gw.IsLinkLocalUnicast() {
		host += "%" + iface.Name
	}

	dialer := net.Dialer{
		Timeout: neighborPollInterval,
		Control: func(_, _ string, c syscall.RawConn) error {
			var serr error

			cerr := c.Control(func(fd uintptr) {
				serr = unix.SetsockoptString(
					int(fd),
					unix.SOL_SOCKET,
					unix.SO_BINDTODEVICE,
					iface.Name,
				)
			})
			if cerr != nil {
				return cerr
			}

			if serr != nil {
				return fmt.Errorf("bind the socket to %s: %w", iface.Name, serr)
			}

			return nil
		},
	}

	c, err := dialer.DialContext(ctx, "udp", net.JoinHostPort(host, neighborKickPort))
	if err != nil {
		return fmt.Errorf("ask for the neighbor: %w", err)
	}
	defer func() { _ = c.Close() }()

	deadline, _ := ctx.Deadline()

	err = c.SetWriteDeadline(deadline)
	if err != nil {
		return fmt.Errorf("ask for the neighbor: %w", err)
	}

	stop := interruptOnDone(ctx, c.SetWriteDeadline)
	defer stop()

	// Only the side effect matters: the write makes the kernel resolve the neighbor.
	_, err = c.Write([]byte{0})
	if err != nil {
		return fmt.Errorf("ask for the neighbor: %w", err)
	}

	return nil
}

// nudState is the NUD state the kernel keeps for a neighbor, as it reports it; zero
// (NUD_NONE) also stands for an absent entry.
type nudState uint16

// confirmed reports whether the entry's MAC is known to be right.
func (s nudState) confirmed() bool { return s&(unix.NUD_REACHABLE|unix.NUD_PERMANENT) != 0 }

// usable reports whether the entry has a MAC, which may be outdated unless it is confirmed.
func (s nudState) usable() bool {
	return s.confirmed() || s&(unix.NUD_STALE|unix.NUD_DELAY|unix.NUD_PROBE) != 0
}

// asking reports whether the kernel is asking the neighbor, for its first MAC or again, and
// has no answer yet.
func (s nudState) asking() bool { return s&(unix.NUD_INCOMPLETE|unix.NUD_PROBE) != 0 }

// neighEntry reads one message as the gateway's entry: its state, with the MAC when the state
// has a usable one. A message that is not of family, on ifindex and about ip is no entry.
func neighEntry(
	m *syscall.NetlinkMessage,
	family, ifindex int,
	ip net.IP,
) (net.HardwareAddr, nudState) {
	nd, ok := neighbor(m)
	if !ok || int(nd.Family) != family || int(nd.Ifindex) != ifindex {
		return nil, unix.NUD_NONE
	}

	dst, mac := neighAddrs(m.Data[unix.SizeofNdMsg:])
	state := nudState(nd.State)

	switch {
	case !dst.Equal(ip):
		return nil, unix.NUD_NONE
	case !state.usable():
		return nil, state
	case len(mac) == 0: // a permanent entry on a link without addresses, such as a tun.
		return nil, unix.NUD_NONE
	default:
		return mac, state
	}
}

// neighbor decodes the struct ndmsg that heads a neighbor message; ok is false for
// another message type or a message too short to hold one.
func neighbor(m *syscall.NetlinkMessage) (unix.NdMsg, bool) {
	var nd unix.NdMsg

	if m.Header.Type != uint16(unix.RTM_NEWNEIGH) {
		return nd, false
	}

	_, err := binary.Decode(m.Data, binary.NativeEndian, &nd)

	return nd, err == nil
}

// neighAddrs walks the rtattrs of one neighbor message and returns the address it is about
// and its link-layer address. [syscall.ParseNetlinkRouteAttr] does not handle
// neighbor messages, so the attributes are walked by hand: each is a uint16 length,
// a uint16 type, the payload, then padding to a 4-byte boundary.
func neighAddrs(attrs []byte) (net.IP, net.HardwareAddr) {
	const rtaHdrLen = 4

	var (
		dst net.IP
		mac net.HardwareAddr
	)

	for len(attrs) >= rtaHdrLen {
		alen := int(binary.NativeEndian.Uint16(attrs[0:2]))
		atype := binary.NativeEndian.Uint16(attrs[2:4])

		if alen < rtaHdrLen || alen > len(attrs) {
			break
		}

		switch atype {
		case uint16(unix.NDA_DST):
			dst = net.IP(append([]byte(nil), attrs[rtaHdrLen:alen]...))
		case uint16(unix.NDA_LLADDR):
			mac = net.HardwareAddr(append([]byte(nil), attrs[rtaHdrLen:alen]...))
		default:
			// other neighbor attributes (probes, cache info, …) are not needed.
		}

		adv := rtaAlign(alen)
		if adv > len(attrs) {
			break
		}

		attrs = attrs[adv:]
	}

	return dst, mac
}

// rtaAlign rounds n up to the netlink rtattr alignment boundary (4 bytes).
func rtaAlign(n int) int {
	const align = 4

	return (n + align - 1) &^ (align - 1)
}
