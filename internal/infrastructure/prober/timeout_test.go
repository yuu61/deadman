package prober

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// A slow name lookup takes no time from the wait for the target's answer, which would turn
// the resolver's slowness into the target's loss: the wait is the row's timeout in full, and
// no longer. The ICMP probes' tests are their own, as they need an ICMP socket.
func TestWaitForTheAnswerStartsAfterTheLookup(t *testing.T) {
	const (
		lookup  = 300 * time.Millisecond
		timeout = 200 * time.Millisecond
	)

	wait := probe.TimeoutAfter(timeout)

	silent, _ := silentUDP(t)

	address, err := netip.ParseAddrPort(silent)
	if err != nil {
		t.Fatal(err)
	}

	port := probe.PortNumber(int(address.Port()))

	for _, params := range []probe.Params{
		probe.TCP{Port: port, Timeout: wait},
		probe.TLS{Port: port, Timeout: wait, Family: probe.FamilyIPv4},
		probe.QUIC{Port: port, Timeout: wait, Family: probe.FamilyIPv4},
	} {
		plan := compiled(t, probe.Spec{Addr: "slow-lookup.example.invalid.", Params: params})

		t.Run(plan.Method().String(), func(t *testing.T) {
			useProbeDNS(
				t,
				[]netip.Addr{address.Addr()},
				func(context.Context) error {
					<-time.After(lookup)

					return nil
				},
			)

			p, err := New(plan, "row#1")
			if err != nil {
				t.Fatal(err)
			}

			if tcp, ok := p.(*tcpPinger); ok {
				tcp.connect = func(ctx context.Context, _, _ string) (net.Conn, error) {
					<-ctx.Done()

					return nil, ctx.Err()
				}
			}

			start := time.Now()
			result := p.Send(t.Context())
			elapsed := time.Since(start)

			if result.Code != probe.Failed || elapsed < lookup+timeout {
				t.Errorf("result %+v after %v; want a loss after the lookup plus a full %v wait",
					result, elapsed, timeout)
			}

			if elapsed > 2*time.Second {
				t.Errorf("gave up after %v, want %v", elapsed, lookup+timeout)
			}
		})
	}
}

// A resolver that never answers is given up on by itself: after a second in a row that waits
// shorter for its target, and after as long as the row waits for it in one that waits longer.
func TestLookupHasItsOwnBudget(t *testing.T) {
	release := make(chan struct{})
	original := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			<-release

			return nil, context.Canceled
		},
	}

	t.Cleanup(func() {
		close(release)

		net.DefaultResolver = original
	})

	// In parallel within the group, which ends before the resolver is put back.
	t.Run("rows", func(t *testing.T) {
		for timeout, want := range map[time.Duration]time.Duration{
			200 * time.Millisecond: time.Second,
			2 * time.Second:        2 * time.Second,
		} {
			for name, params := range map[string]probe.LocalParams{
				"direct": probe.Direct{Timeout: probe.TimeoutAfter(timeout)},
				"tcp": probe.TCP{
					Port: probe.PortNumber(443), Timeout: probe.TimeoutAfter(timeout),
				},
				"quic": probe.QUIC{Timeout: probe.TimeoutAfter(timeout)},
			} {
				t.Run(name+"/"+timeout.String(), func(t *testing.T) {
					t.Parallel()

					p, err := New(compiled(t, probe.Spec{
						Addr: "silent-resolver.example.invalid.", Params: params,
					}), "row#1")
					if err != nil {
						t.Fatal(err)
					}

					start := time.Now()
					result := p.Send(t.Context())

					if got := time.Since(start); got < want || got > want+900*time.Millisecond {
						t.Errorf("gave up after %v, want %v", got, want)
					}

					assertUnobservedProbe(t, result, probe.Unavailable)
				})
			}
		}
	})
}

// Each method waits as long as its row says.
func TestPingerTakesThePlansTimeout(t *testing.T) {
	const timeout = 2500 * time.Millisecond

	wait := probe.TimeoutAfter(timeout)

	for _, params := range []probe.LocalParams{
		probe.Direct{Timeout: wait},
		probe.Nexthop{Gateway: netip.MustParseAddr("192.0.2.254"), Timeout: wait},
		probe.TCP{Port: probe.PortNumber(443), Timeout: wait},
		probe.TLS{Timeout: wait},
		probe.QUIC{Timeout: wait},
	} {
		plan := compiled(t, probe.Spec{Addr: "192.0.2.1", Params: params})

		pinger, err := build(plan, "row#1")
		if err != nil {
			t.Logf("%s cannot be built on this OS: %v", plan.Method(), err)

			continue
		}

		var got time.Duration

		switch p := pinger.(type) {
		case *icmpPinger:
			got = p.timeout
		case *nexthopPinger:
			got = p.timeout
		case *tcpPinger:
			got = p.timeout
		case *quicPinger:
			got = p.timeout
		default:
			t.Fatalf("unexpected adapter %T", p)
		}

		if got != timeout {
			t.Errorf("%s: timeout = %v, want %v", plan.Method(), got, timeout)
		}
	}
}
