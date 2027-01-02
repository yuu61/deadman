//go:build manual

// These tests perform real QUIC handshakes over the network and are excluded from
// the default suite. Run them explicitly to verify the QUIC probe works on the host:
//
//	go test -tags manual -run TestQUIC -v ./internal/infrastructure/prober

package prober

import (
	"net"
	"net/netip"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// TestQUICReachable handshakes against public HTTP/3 endpoints and expects at least
// one to succeed (a single endpoint being down must not fail the sanity check). It
// exercises both the hostname-SNI path and the bare-IP-with-explicit-sni path.
func TestQUICReachable(t *testing.T) {
	targets := []struct {
		name   string
		addr   string
		params probe.QUIC
	}{
		{"dns.google", "dns.google", probe.QUIC{}},
		{"cloudflare", "1.1.1.1", probe.QUIC{SNI: "cloudflare-dns.com"}},
	}

	anyOK := false

	for _, tg := range targets {
		p, err := New(
			compiled(t, probe.Spec{Addr: tg.addr, Params: tg.params}), "row#1",
		)
		if err != nil {
			t.Fatalf("%s: New error: %v", tg.name, err)
		}

		res := p.Send(t.Context())
		if res.IsSuccess() {
			anyOK = true

			t.Logf("%s: rtt=%.3fms", tg.name, res.RTT)
		} else {
			t.Logf(
				"%s: unreachable (code=%d) — may be a local network restriction",
				tg.name,
				res.Code,
			)
		}
	}

	if !anyOK {
		t.Error("no public QUIC endpoint reachable; check network/UDP 443 egress")
	}
}

// TestQUICReachableIPv6 confirms the dial works over IPv6. quic-go's DialAddr binds its
// UDP socket with [net.ListenUDP] on [net.IPv4zero]; because IPv4zero is the
// wildcard, Go opens a dual-stack [::] socket that reaches IPv6 too, so an IPv6 literal
// (or resolve_family=ipv6) target dials fine. Skips when the host has no IPv6 egress.
func TestQUICReachableIPv6(t *testing.T) {
	// Cloudflare DNS over an IPv6 literal, with the SNI a real h3 front-end expects.
	p, err := New(compiled(t, probe.Spec{
		Addr:   "2606:4700:4700::1111",
		Params: probe.QUIC{SNI: "cloudflare-dns.com"},
	}), "row#1")
	if err != nil {
		t.Fatal(err)
	}

	res := p.Send(t.Context())
	if !res.IsSuccess() {
		t.Skipf(
			"IPv6 QUIC endpoint unreachable (code=%d) — likely no IPv6 egress on this host",
			res.Code,
		)
	}

	t.Logf("IPv6 literal dial: rtt=%.3fms", res.RTT)
}

// TestQUICUnreachable dials a peer that never answers and expects target loss at the
// default timeout — not a hang, not a success and not an unknown result. The peer is a UDP
// socket on this host that nobody reads: an address outside it could be refused by the
// local route, which is rightly unknown.
func TestQUICUnreachable(t *testing.T) {
	var lc net.ListenConfig

	silent, err := lc.ListenPacket(t.Context(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { discard(silent.Close()) }()

	addr, err := netip.ParseAddrPort(silent.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}

	p, err := New(compiled(t, probe.Spec{
		Addr: addr.Addr().String(), Params: probe.QUIC{Port: probe.PortNumber(int(addr.Port()))},
	}), "row#1")
	if err != nil {
		t.Fatal(err)
	}

	const timeout = 5 * time.Second

	start := time.Now()
	res := p.Send(t.Context())
	elapsed := time.Since(start)

	if res.Code != probe.Failed {
		t.Fatalf("silent peer = %+v after %v, want loss", res, elapsed)
	}

	t.Logf("unreachable failed as expected in %v", elapsed)

	if elapsed > timeout+2*time.Second {
		t.Errorf("probe overran its timeout: %v (%v)", elapsed, timeout)
	}
}

// TestQUICNoLeak guards the design's central risk: Send dials a fresh quic.Transport
// and UDP socket on every probe, and deadman runs it on a loop forever. It verifies
// that CloseWithError reclaims the per-probe goroutines (and, on Linux, file
// descriptors) so continuous operation does not leak. The success path is the hot
// path, so the loop runs against a real endpoint.
func TestQUICNoLeak(t *testing.T) {
	p, err := New(compiled(t, probe.Spec{
		Addr: "1.1.1.1", Params: probe.QUIC{SNI: "cloudflare-dns.com"},
	}), "row#1")
	if err != nil {
		t.Fatal(err)
	}

	// The first successful dial initializes one-time runtime state, so the baseline is
	// taken after it rather than before.
	if res := p.Send(t.Context()); !res.IsSuccess() {
		t.Skip("endpoint unreachable; cannot run the success-path leak check")
	}

	stable := func() (int, int) {
		runtime.GC()
		pause(t, 100*time.Millisecond)

		return runtime.NumGoroutine(), openFDs()
	}

	baseG, baseFD := stable()

	const iterations = 30

	for i := range iterations {
		if res := p.Send(t.Context()); !res.IsSuccess() {
			t.Skipf("endpoint became unreachable at iter %d; leak check inconclusive", i)
		}
	}

	afterG, afterFD := stable()

	t.Logf(
		"goroutines %d -> %d; fds %d -> %d over %d probes",
		baseG,
		afterG,
		baseFD,
		afterFD,
		iterations,
	)

	// A per-probe leak would grow roughly linearly with iterations; allow small slack
	// for runtime/GC scheduling jitter.
	if afterG-baseG > 3 {
		t.Errorf("goroutine leak: grew by %d over %d probes", afterG-baseG, iterations)
	}

	if baseFD > 0 && afterFD-baseFD > 3 {
		t.Errorf("fd leak: grew by %d over %d probes", afterFD-baseFD, iterations)
	}
}

// openFDs returns the number of open file descriptors on Linux (via /proc/self/fd), or
// 0 elsewhere — the caller then skips the fd assertion.
func openFDs() int {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return 0
	}

	return len(entries)
}
