package prober

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"github.com/yuu61/deadman/internal/domain/probe"
)

const (
	ipv4IHLMask     = 0x0f
	ipv4IHLWordSize = 4
)

// echoKind is an address family's echo: the IP protocol number icmp.ParseMessage takes, and
// the ICMP types of the request and of its reply.
type echoKind struct {
	proto       int
	requestType icmp.Type
	replyType   icmp.Type
}

var (
	echoKindV4 = echoKind{ianaProtocolICMP, ipv4.ICMPTypeEcho, ipv4.ICMPTypeEchoReply}
	echoKindV6 = echoKind{ianaProtocolICMPv6, ipv6.ICMPTypeEchoRequest, ipv6.ICMPTypeEchoReply}
)

func echoKindOf(ip net.IP) echoKind {
	if ip.To4() != nil {
		return echoKindV4
	}

	return echoKindV6
}

// nativeEchoConn is an ICMP socket of one family, v4 or v6, that sends out the interface
// ifIndex (0 leaves the choice to the routes). Its IPv4 reader also handles Darwin's
// IP_STRIPHDR behavior.
type nativeEchoConn struct {
	net.PacketConn

	v4      *ipv4.PacketConn
	v6      *ipv6.PacketConn
	ifIndex int
}

func (c *nativeEchoConn) ReadFrom(buffer []byte) (int, net.Addr, error) {
	var (
		n    int
		from net.Addr
		err  error
	)

	if c.v4 != nil {
		n, _, from, err = c.v4.ReadFrom(buffer)
	} else {
		n, _, from, err = c.v6.ReadFrom(buffer)
	}

	if err != nil {
		return n, from, fmt.Errorf("read native ICMP echo: %w", err)
	}

	if c.v4 != nil {
		data := stripNativeIPv4Header(buffer[:n])
		n = copy(buffer, data)
	}

	return n, from, nil
}

// Darwin's ICMP datagram socket retains the IPv4 header even through x/net/ipv4.
// Other readers already remove it, so strip only when the version and IHL agree.
func stripNativeIPv4Header(data []byte) []byte {
	if len(data) < ipv4.HeaderLen || data[0]>>4 != ipv4.Version {
		return data
	}

	headerLen := int(data[0]&ipv4IHLMask) * ipv4IHLWordSize
	if headerLen < ipv4.HeaderLen || headerLen > len(data) {
		return data
	}

	return data[headerLen:]
}

func (c *nativeEchoConn) WriteTo(data []byte, dest net.Addr) (int, error) {
	var (
		n   int
		err error
	)

	if c.v4 != nil {
		n, err = c.v4.WriteTo(data, &ipv4.ControlMessage{IfIndex: c.ifIndex}, dest)
	} else {
		n, err = c.v6.WriteTo(data, &ipv6.ControlMessage{IfIndex: c.ifIndex}, dest)
	}

	if err != nil {
		return n, fmt.Errorf("write native ICMP echo: %w", err)
	}

	return n, nil
}

// sendNativeEcho sends one echo on a socket of its own and times its reply in user space:
// the direct probe of every OS but Linux, whose Send reads the kernel's receive timestamp
// (icmp_linux.go). Linux builds it too, for the tests.
func (p *icmpPinger) sendNativeEcho(ctx context.Context) probe.Result {
	dest, err := p.resolveNativeEcho(ctx)
	if err != nil {
		return probe.UnavailableResult()
	}

	// The reply wait starts after the lookup, so the lookup's time is not taken from it.
	ctx, cancel := startReplyWait(ctx)
	defer cancel()

	conn, err := p.listenNativeEcho(dest)
	if err != nil {
		return probe.UnavailableResult()
	}
	defer conn.Close()

	err = conn.SetDeadline(probeDeadline(ctx))
	if err != nil {
		return probe.UnavailableResult()
	}

	stop := interruptOnDone(ctx, conn.SetDeadline)
	defer stop()

	kind := echoKindOf(dest.IP)
	id, payload := nextProbeID(), echoPayload(p.echo.Size.Bytes())
	message := icmp.Message{Type: kind.requestType, Body: &icmp.Echo{ID: id, Seq: 1, Data: payload}}

	data, err := message.Marshal(nil)
	if err != nil || ctx.Err() != nil {
		return probe.UnavailableResult()
	}

	peer := p.nativeEchoPeer(dest)

	var target net.Addr = &peer
	if !p.privileged {
		target = &net.UDPAddr{IP: peer.IP, Zone: peer.Zone}
	}

	start, err := writeNativeEcho(ctx, conn, data, target)
	if err != nil {
		return probe.UnavailableResult()
	}

	return p.receiveNativeEcho(ctx, conn, peer.IP, id, payload, start, kind)
}

// resolveNativeEcho resolves a name within the caller's lifetime and its own resolveTimeout,
// apart from the reply wait, and preserves a literal's zone.
func (p *icmpPinger) resolveNativeEcho(ctx context.Context) (*net.IPAddr, error) {
	err := ctx.Err()
	if err != nil {
		return nil, err
	}

	if a, ok := p.dest.IP(); ok {
		// x/net resolves the zone again as it sends, and drops one it cannot.
		_, err = scopeID(a.Zone())
		if err != nil {
			return nil, err
		}

		return &net.IPAddr{IP: net.IP(a.AsSlice()), Zone: a.Zone()}, nil
	}

	name, _ := p.dest.Name()

	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()

	// The resolver's first address, as on Linux (icmp_linux.go) and in the other methods.
	chosen, err := lookupFirst(ctx, p.network, name)
	if err != nil {
		return nil, err
	}

	return &net.IPAddr{IP: net.IP(chosen.AsSlice())}, nil
}

// nativeEchoInterface is the index of the interface source= names, 0 without one.
func nativeEchoInterface(source probe.Source) (int, error) {
	name, ok := source.Interface()
	if !ok {
		return 0, nil
	}

	iface, err := net.InterfaceByName(name)
	if err != nil {
		return 0, fmt.Errorf("ICMP source interface: %w", err)
	}

	return iface.Index, nil
}

// sendRetryInterval spaces the retries of an echo that finds the output queue full.
const sendRetryInterval = time.Millisecond

// writeNativeEcho sends the echo and returns the instant of the successful send. A full
// output queue is transient congestion of this host, so it is retried until ctx ends, as
// Linux's Send does.
func writeNativeEcho(
	ctx context.Context,
	conn net.PacketConn,
	data []byte,
	target net.Addr,
) (time.Time, error) {
	for {
		start := time.Now()

		_, err := conn.WriteTo(data, target)
		if !errors.Is(err, errSendQueueFull) {
			return start, err
		}

		select {
		case <-ctx.Done():
			return start, ctx.Err()
		case <-time.After(sendRetryInterval):
		}
	}
}

func (p *icmpPinger) nativeEchoPeer(dest *net.IPAddr) net.IPAddr {
	peer := *dest
	if peer.Zone == "" && peer.IP.IsLinkLocalUnicast() {
		if source, ok := p.source.Addr(); ok {
			peer.Zone = source.Zone()
		} else if name, hasName := p.source.Interface(); hasName {
			peer.Zone = name
		}
	}

	return peer
}

// receiveNativeEcho waits for the probe's own reply. A raw socket also receives other rows'
// replies; Windows reports one that does not fit the buffer as an error where the other
// OSes truncate it. The buffer always holds the probe's own reply (echoReceiveSize), so
// that error is skipped as every foreign reply is.
func (p *icmpPinger) receiveNativeEcho(
	ctx context.Context,
	conn net.PacketConn,
	peer net.IP,
	id int,
	payload []byte,
	start time.Time,
	kind echoKind,
) probe.Result {
	buffer := make([]byte, echoReceiveSize(len(payload)))
	for {
		n, from, err := conn.ReadFrom(buffer)
		received := time.Now()

		if errors.Is(err, errMessageTooLarge) {
			continue
		}

		if err != nil {
			return unansweredResult(ctx, err)
		}

		if nativeEchoReply(buffer[:n], from, peer, id, payload, p.privileged, kind) {
			return probe.SuccessResult(float64(received.Sub(start).Microseconds()) / usPerMs)
		}
	}
}

func nativeEchoReply(
	data []byte,
	from net.Addr,
	peer net.IP,
	id int,
	payload []byte,
	privileged bool,
	kind echoKind,
) bool {
	if !addrIP(from).Equal(peer) {
		return false
	}

	message, err := icmp.ParseMessage(kind.proto, data)
	if err != nil || message.Type != kind.replyType {
		return false
	}

	echo, ok := message.Body.(*icmp.Echo)

	return ok && (!privileged || echo.ID == id) && echo.Seq == 1 &&
		bytes.Equal(echo.Data, payload)
}
