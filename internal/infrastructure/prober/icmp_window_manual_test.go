//go:build manual

// This test sends a real ICMP echo to 192.0.2.1 (TEST-NET-1, which does not answer), so it
// is excluded from the default suite:
//
//	go test -tags manual -run TestDirectReplyWaitStartsAfterLookup -v ./internal/infrastructure/prober

package prober

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// A slow name lookup must not shorten the reply wait: the echo still waits its full timeout
// after the lookup, rather than whatever the lookup left of it.
// Both ICMP implementations run here.
func TestDirectReplyWaitStartsAfterLookup(t *testing.T) {
	if !directICMPAvailable() {
		t.Skip("no ICMP socket can be opened on this host")
	}

	const (
		lookup  = 800 * time.Millisecond
		timeout = 1200 * time.Millisecond
	)

	for _, adapter := range []string{"direct", "native_echo"} {
		t.Run(adapter, func(t *testing.T) {
			useProbeDNS(
				t,
				[]netip.Addr{netip.MustParseAddr("192.0.2.1")},
				func(ctx context.Context) error {
					select {
					case <-time.After(lookup):
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				},
			)

			spec := probe.Spec{
				Addr: "slow-lookup.example.invalid.",
				Params: probe.Direct{
					Family: probe.FamilyIPv4, Timeout: probe.TimeoutAfter(timeout),
				},
			}

			p, err := New(compiled(t, spec), "row#1")
			if err != nil {
				t.Fatal(err)
			}

			send := p.Send
			if adapter == "native_echo" {
				icmp, ok := p.(*icmpPinger)
				if !ok {
					t.Fatalf("unexpected adapter %T", p)
				}

				send = icmp.sendNativeEcho
			}

			start := time.Now()
			result := send(t.Context())
			elapsed := time.Since(start)

			// Only an echo that was never sent ends early; an unanswered one waits it out.
			if result.Code == probe.Unavailable && elapsed < lookup+timeout/2 {
				t.Skipf("the echo could not be sent here: %+v", result)
			}

			if result.Code != probe.Failed || elapsed < lookup+timeout-100*time.Millisecond {
				t.Fatalf("result %+v after %v; want a loss after the lookup plus a full %v wait",
					result, elapsed, timeout)
			}
		})
	}
}
