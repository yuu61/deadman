package prober

import (
	"context"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
)

func tcpWithParams(t *testing.T, address string, params probe.TCP) *tcpPinger {
	t.Helper()

	p, err := New(compiled(t, probe.Spec{Addr: address, Params: params}), "tcp")
	if err != nil {
		t.Fatal(err)
	}

	tcp, ok := p.(*tcpPinger)
	if !ok {
		t.Fatalf("unexpected pinger %T", p)
	}

	return tcp
}

func tcpForHostname(t *testing.T, listener net.Listener, family probe.Family) *tcpPinger {
	t.Helper()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	number, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}

	return tcpWithParams(
		t,
		"monitor.example.invalid.",
		probe.TCP{Port: probe.PortNumber(number), Family: family},
	)
}

func TestTCPHostnameConnectsInCompiledFamily(t *testing.T) {
	for _, c := range []struct {
		family probe.Family
		host   string
	}{
		{probe.FamilyUnknown, "127.0.0.1"},
		{probe.FamilyIPv4, "127.0.0.1"},
		{probe.FamilyIPv6, "::1"},
	} {
		t.Run(c.family.String(), func(t *testing.T) {
			listener := listenTCP(t, c.host)
			useProbeDNS(
				t,
				[]netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")},
				nil,
			)
			p := tcpForHostname(t, listener, c.family)

			if result := p.Send(t.Context()); result.Code != probe.Success {
				t.Fatalf("hostname connection = %+v", result)
			}

			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}

			discard(conn.Close())
		})
	}
}

func TestTCPDNSFailureDoesNotDialOrInventLoss(t *testing.T) {
	useProbeDNS(t, nil, nil)
	p := tcpWithParams(t, "monitor.example.invalid.", probe.TCP{Port: probe.PortNumber(53)})
	p.connect = func(context.Context, string, string) (net.Conn, error) {
		t.Error("dial attempted after a DNS failure")

		return nil, context.DeadlineExceeded
	}

	assertUnobservedProbe(t, p.Send(t.Context()), probe.Unavailable)
}

func TestTCPDNSLatencyIsOutsideRTT(t *testing.T) {
	listener := listenTCP(t, "127.0.0.1")

	const lookupDelay = 500 * time.Millisecond

	useProbeDNS(t, []netip.Addr{netip.MustParseAddr("127.0.0.1")}, func(ctx context.Context) error {
		timer := time.NewTimer(lookupDelay)
		defer timer.Stop()

		select {
		case <-timer.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	p := tcpForHostname(t, listener, probe.FamilyIPv4)

	start := time.Now()
	result := p.Send(t.Context())
	elapsed := time.Since(start)

	if result.Code != probe.Success {
		t.Fatalf("hostname connection = %+v", result)
	}

	// Leave half the injected DNS delay as scheduling slack, rather than requiring
	// an absolute loopback RTT on a potentially busy test runner.
	rtt := time.Duration(result.RTT * float64(time.Millisecond))
	if elapsed < lookupDelay || rtt >= elapsed-lookupDelay/2 {
		t.Fatalf("DNS entered RTT: elapsed=%v, RTT=%v, DNS delay=%v", elapsed, rtt, lookupDelay)
	}
}

func TestCancelEndsATCPDial(t *testing.T) {
	p := tcpWithParams(t, "127.0.0.1", probe.TCP{Port: probe.PortNumber(53)})
	started, release := make(chan struct{}), make(chan struct{})

	t.Cleanup(func() { close(release) })

	p.connect = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != "127.0.0.1:53" {
			t.Errorf("dial = %s/%s", network, address)
		}

		close(started)

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return nil, context.Canceled
		}
	}

	assertCancelEndsSend(t, p.Send, started)
}

func assertTCPTimeout(t *testing.T, result probe.Result) {
	t.Helper()

	if result.Code != probe.Failed || result.RTT != 0 {
		t.Fatalf("unanswered connection = %+v, want loss without RTT", result)
	}

	target := monitor.NewTarget("tcp", "target", "127.0.0.1")
	target.Consume(result)

	if got := target.Snapshot(); got.State != monitor.Down || got.Snt != 1 || got.Loss != 1 {
		t.Fatalf("TCP timeout was not counted as loss: %+v", got)
	}
}

// A notice that comes as the wait runs out is still the network's: the route check does not
// share the wait.
func TestTCPRouteCheckOutlivesTheWait(t *testing.T) {
	p := tcpWithParams(t, "192.0.2.1", probe.TCP{
		Port: probe.PortNumber(443), Timeout: probe.TimeoutAfter(10 * time.Millisecond),
	})
	p.connect = func(ctx context.Context, network, _ string) (net.Conn, error) {
		<-ctx.Done()

		return nil, &net.OpError{
			Op: "dial", Net: network, Err: os.NewSyscallError("connect", errTCPHostUnreach),
		}
	}
	p.route = func(ctx context.Context, _, _ string) (net.Conn, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		client, server := net.Pipe()
		discard(server.Close())

		return client, nil
	}

	assertTCPTimeout(t, p.Send(t.Context()))
}

// An unreachable notice counts as loss when this host can route to the target, and is
// unobserved when the UDP route lookup fails too: then nothing left this host.
func TestTCPUnreachableChecksThisHostsRoute(t *testing.T) {
	for _, c := range []struct {
		name     string
		routeErr error
		want     probe.ResultCode
	}{
		{"network_notice", nil, probe.Failed},
		{"local_route", os.NewSyscallError("connect", errTCPHostUnreach), probe.Unavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := tcpWithParams(t, "192.0.2.1", probe.TCP{Port: probe.PortNumber(443)})

			var networks []string

			p.connect = func(_ context.Context, network, address string) (net.Conn, error) {
				networks = append(networks, network+"/"+address)

				return nil, &net.OpError{
					Op: "dial", Net: network,
					Err: os.NewSyscallError("connect", errTCPHostUnreach),
				}
			}
			p.route = func(_ context.Context, network, address string) (net.Conn, error) {
				networks = append(networks, network+"/"+address)

				if c.routeErr != nil {
					return nil, &net.OpError{Op: "dial", Net: network, Err: c.routeErr}
				}

				client, server := net.Pipe()
				discard(server.Close())

				return client, nil
			}

			if got := p.Send(t.Context()); got.Code != c.want {
				t.Fatalf("Send = %+v, want %v", got, c.want)
			}

			if !slices.Equal(networks, []string{"tcp/192.0.2.1:443", "udp/192.0.2.1:443"}) {
				t.Errorf("dialed %v, want tcp then the udp route check", networks)
			}
		})
	}
}
