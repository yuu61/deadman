package prober

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
)

func awaitProbeSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()

	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not reach the expected stage")
	}
}

// assertCancelEndsSend calls the probe off once it has started, and checks that Send then
// returns. What it returns is nobody's to read (probe.Pinger).
func assertCancelEndsSend(
	t *testing.T,
	send func(context.Context) probe.Result,
	started <-chan struct{},
) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	returned := make(chan struct{})

	go func() {
		defer close(returned)

		send(ctx)
	}()

	awaitProbeSignal(t, started)
	cancel()

	// This is shorter than the ICMP adapter's own one-second timeout: losing the
	// caller context must fail even if the adapter eventually returns on its timer.
	select {
	case <-returned:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("probe did not finish after its caller stopped")
	}
}

func assertUnobservedProbe(t *testing.T, result probe.Result, want probe.ResultCode) {
	t.Helper()

	if result.Code != want {
		t.Fatalf("result = %+v, want code %v", result, want)
	}

	target := monitor.NewTarget("row#1", "target", "192.0.2.1")
	target.Consume(result)

	if got := target.Snapshot(); got.State != monitor.Unknown || got.Snt != 0 || got.Loss != 0 {
		t.Fatalf("unobserved probe changed target statistics: %+v", got)
	}
}

// sendsResolvingAName are the Sends of the adapters that resolve a name here, each built for
// one that only the test's resolver can answer. Both ICMP implementations are among them.
func sendsResolvingAName(t *testing.T) map[string]func(context.Context) probe.Result {
	t.Helper()

	build := func(params probe.Params) probe.Pinger {
		p, err := New(
			compiled(t, probe.Spec{Addr: "caller-lifetime.example.invalid", Params: params}),
			"row#1",
		)
		if err != nil {
			t.Fatal(err)
		}

		return p
	}

	direct := build(probe.Direct{})

	icmp, ok := direct.(*icmpPinger)
	if !ok {
		t.Fatalf("unexpected adapter %T", direct)
	}

	return map[string]func(context.Context) probe.Result{
		"direct":      direct.Send,
		"native_echo": icmp.sendNativeEcho,
		"quic":        build(probe.QUIC{}).Send,
		"tcp":         build(probe.TCP{Port: probe.PortNumber(53)}).Send,
		"tls":         build(probe.TLS{}).Send,
	}
}

// Cancel only after resolution starts, so this tests an in-flight lookup rather than
// the early return for an already canceled context.
func TestCancelEndsAProbeInDNS(t *testing.T) {
	for name, send := range sendsResolvingAName(t) {
		t.Run(name, func(t *testing.T) {
			started, release := make(chan struct{}, 1), make(chan struct{})
			original := net.DefaultResolver
			net.DefaultResolver = &net.Resolver{
				PreferGo: true,
				Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
					select {
					case started <- struct{}{}:
					default:
					}

					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-release:
						return nil, context.Canceled
					}
				},
			}

			t.Cleanup(func() {
				close(release)

				net.DefaultResolver = original
			})

			assertCancelEndsSend(t, send, started)
		})
	}
}

func TestDNSFailureObservesNothing(t *testing.T) {
	useProbeDNS(t, nil, nil)

	for name, send := range sendsResolvingAName(t) {
		t.Run(name, func(t *testing.T) {
			assertUnobservedProbe(t, send(t.Context()), probe.Unavailable)
		})
	}
}
