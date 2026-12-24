//go:build manual && linux

// Manual benchmark for the Linux synchronous + SO_TIMESTAMPNS prober. It is excluded
// from the default suite (it sends real ICMP). Run it to confirm the loopback RTT sits
// near native ping (sub-50µs avg) rather than carrying goroutine-wakeup overhead:
//
//	go test -tags manual -run TestICMPRTTLoopback -v ./internal/infrastructure/prober
//
// A kernel-timestamped recv lands avg ~0.02-0.04ms; a userspace fallback (no
// SO_TIMESTAMPNS) sits closer to ~0.05ms. Run as root too to exercise the raw path.

package prober

import (
	"context"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

func benchLoopback(t *testing.T, addr string) {
	t.Helper()

	p, err := New(compiled(t, probe.Spec{Addr: addr, Params: probe.Direct{}}), "row#1")
	if err != nil {
		t.Fatal(err)
	}

	const n = 50

	var samples []float64

	for range n {
		res := p.Send(t.Context())
		if !res.IsSuccess() {
			continue
		}

		samples = append(samples, res.RTT)

		pause(t, 10*time.Millisecond)
	}

	if len(samples) == 0 {
		t.Fatalf("%s: no successful probes", addr)
	}

	slices.Sort(samples)

	var tot float64
	for _, s := range samples {
		tot += s
	}

	pct := func(q float64) float64 { return samples[int(q*float64(len(samples)-1))] }
	privileged := useICMPPrivileged()
	t.Logf("%s [raw=%v] n=%d min=%.4f avg=%.4f p50=%.4f p90=%.4f p99=%.4f max=%.4f ms",
		addr, privileged, len(samples), samples[0], tot/float64(len(samples)),
		pct(0.5), pct(0.9), pct(0.99), samples[len(samples)-1])
}

func TestICMPRTTLoopback(t *testing.T) {
	t.Run("v4", func(t *testing.T) { benchLoopback(t, "127.0.0.1") })
	t.Run("v6", func(t *testing.T) { benchLoopback(t, "::1") })
}

// TestICMPSourceEgress exercises source= on the live socket: an interface name (the
// IP_PKTINFO egress path that replaced SO_BINDTODEVICE) and a source IP (the bind path).
// Both must succeed to 127.0.0.1 over loopback on the unprivileged datagram socket.
//
//	go test -tags manual -run TestICMPSourceEgress -v ./internal/infrastructure/prober
func TestICMPSourceEgress(t *testing.T) {
	cases := map[string]probe.Source{
		"interface=lo": probe.SourceInterface("lo"),
		"ip=127.0.0.1": probe.SourceAddr(netip.MustParseAddr("127.0.0.1")),
	}

	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			p, err := New(
				compiled(
					t,
					probe.Spec{
						Addr:   "127.0.0.1",
						Params: probe.Direct{Source: source},
					},
				), "row#1",
			)
			if err != nil {
				t.Fatal(err)
			}

			res := p.Send(t.Context())
			if !res.IsSuccess() {
				t.Fatalf("source=%s probe failed: %+v", source, res)
			}

			t.Logf("source=%s rtt=%.4fms", source, res.RTT)
		})
	}
}

// TestICMPCallerEndsTheWait verifies that the caller's cancellation and deadline interrupt
// the reply wait: a probe to an unreachable TEST-NET address must return shortly after
// either, not at the ~1s timeout, and as a probe that observed nothing rather than a loss.
//
//	go test -tags manual -run TestICMPCallerEndsTheWait -v ./internal/infrastructure/prober
func TestICMPCallerEndsTheWait(t *testing.T) {
	const wait = 100 * time.Millisecond

	for name, end := range map[string]func(context.Context) (context.Context, context.CancelFunc){
		"cancel": func(ctx context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(ctx)
			time.AfterFunc(wait, cancel)

			return ctx, cancel
		},
		"deadline": func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, wait)
		},
	} {
		t.Run(name, func(t *testing.T) {
			// TEST-NET-1 never replies.
			p, err := New(
				compiled(t, probe.Spec{Addr: "192.0.2.1", Params: probe.Direct{}}),
				"row#1",
			)
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := end(t.Context())
			defer cancel()

			start := time.Now()
			res := p.Send(ctx)
			elapsed := time.Since(start)

			if elapsed < wait/2 {
				t.Skipf("the echo could not be sent here: %+v after %v", res, elapsed)
			}

			if res.Code != probe.Unavailable || elapsed > 500*time.Millisecond {
				t.Fatalf("result %+v after %v, want code %v after ~%v",
					res, elapsed, probe.Unavailable, wait)
			}
		})
	}
}
