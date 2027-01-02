package prober

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// dialFunc opens a connection as [net.Dialer.DialContext] does.
type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// tcpPinger opens and closes one ordinary TCP connection per probe, with a TLS handshake on
// it for probe=tls. No external command or raw socket is needed. Only the connection (and the
// handshake) going through confirms a response.
type tcpPinger struct {
	dest    probe.Destination
	port    string
	network string        // LookupNetIP network, fixed by Compile.
	timeout time.Duration // the wait for the connection, apart from the name lookup.
	connect dialFunc      // what the probe times: the connection, and the handshake on it if any.
	route   dialFunc      // a plain dial, for the route check.
}

func newTCPPinger(dest probe.Destination, params probe.TCP) *tcpPinger {
	var dialer net.Dialer

	return &tcpPinger{
		dest:    dest,
		port:    params.Port.String(),
		network: resolveNetwork(params.Family),
		timeout: params.Timeout.Duration(),
		connect: dialer.DialContext,
		route:   dialer.DialContext,
	}
}

func (p *tcpPinger) Send(ctx context.Context) probe.Result {
	addr, err := resolveProbeAddress(ctx, p.dest, p.port, p.network, p.timeout)
	if err != nil {
		return probe.UnavailableResult()
	}

	wait, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	start := time.Now()
	conn, err := p.connect(wait, "tcp", addr)
	rtt := float64(time.Since(start).Microseconds()) / usPerMs

	if err == nil {
		discard(conn.Close())
	}

	// Not under wait, which may run out right after a notice that came late in it.
	return tcpDialResult(err, rtt, func() bool { return p.routeFails(ctx, addr) })
}

// routeFails reports whether this host itself cannot route to addr. A UDP connect looks
// the route up without sending anything, so it fails for this host's own unreachable or
// prohibit route, and succeeds when the notice came from a neighbor or a router.
func (p *tcpPinger) routeFails(ctx context.Context, addr string) bool {
	conn, err := p.route(ctx, "udp", addr)
	if err != nil {
		return true
	}

	discard(conn.Close())

	return false
}

// tcpDialResult classifies a dial. DNS failures are handled before dialing.
// Local socket failures did not observe the target, and a TLS handshake that failed rather
// than ran out (a certificate refused, a peer that does not speak TLS, a reset) is not the
// answer the probe asks for, nor the target's silence.
// ECONNREFUSED alone cannot distinguish a TCP RST from ICMP port-unreachable or
// local rejection, so a refusal is unavailable rather than evidence of a response.
// routeFails is asked only after a notice that the host cannot be reached, which this
// host's own route raises as well as the network.
func tcpDialResult(err error, rtt float64, routeFails func() bool) probe.Result {
	if err == nil {
		return probe.SuccessResult(rtt)
	}

	if tcpTimedOut(err) || (tcpUnreachable(err) && !routeFails()) {
		return probe.FailedResult()
	}

	return probe.UnavailableResult()
}

// tcpTimedOut reports a connection the target never answered within the timeout, which
// counts as loss.
func tcpTimedOut(err error) bool {
	var netErr net.Error

	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errTCPTimeout) ||
		(errors.As(err, &netErr) && netErr.Timeout())
}

// tcpUnreachable reports a notice that the host cannot be reached, which counts as loss
// as it does for the other methods unless this host's own route raised it: a neighbor
// that never answered ARP/NDP, a router's host or address unreachable, IPv4's
// administratively prohibited. A live host rejecting with icmp-host-prohibited is the
// same errno, and counts as loss like one that drops the SYN. Not here: ENETUNREACH,
// which this host's own missing route returns too, so a router's net unreachable cannot
// be told from a local failure; and EACCES, which Linux returns for IPv6's
// administratively prohibited as for a local refusal.
func tcpUnreachable(err error) bool {
	return errors.Is(err, errTCPHostUnreach) || errors.Is(err, errTCPHostDown)
}
