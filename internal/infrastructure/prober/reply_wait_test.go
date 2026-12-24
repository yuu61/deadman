package prober

import (
	"context"
	"net"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// Every ICMP path waits for its reply under two timers, the socket's deadline and the
// context's, and either can win. Only the probe's own deadline is loss, whichever does.
var replyWaitEnds = map[string]struct {
	end  func(context.Context) (context.Context, context.CancelFunc)
	want probe.ResultCode
}{
	"own deadline": {
		func(ctx context.Context) (context.Context, context.CancelFunc) {
			// The wait's own end, brought forward: the cause is startReplyWait's.
			return context.WithTimeoutCause(ctx, time.Millisecond, errReplyTimeout)
		},
		probe.Failed,
	},
	"caller deadline": {
		func(ctx context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithTimeout(ctx, time.Millisecond)

			return ownReplyWait(ctx, cancel)
		},
		probe.Unavailable,
	},
	"caller cancellation": {
		func(ctx context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(ctx)
			time.AfterFunc(time.Millisecond, cancel)

			return ownReplyWait(ctx, cancel)
		},
		probe.Unavailable,
	},
}

// ownReplyWait is the reply wait a Send starts within its caller's ctx.
func ownReplyWait(
	ctx context.Context,
	cancelCaller context.CancelFunc,
) (context.Context, context.CancelFunc) {
	ctx, cancel := startReplyWait(ctx)

	return ctx, func() {
		cancel()
		cancelCaller()
	}
}

// testReplyWait checks how wait classifies each end of a reply wait on a socket that
// nothing ever writes to. A UDP one will do, so the test needs no ICMP socket.
func testReplyWait(t *testing.T, wait func(context.Context, *net.UDPConn) probe.Result) {
	t.Helper()

	for name, tc := range replyWaitEnds {
		t.Run(name, func(t *testing.T) {
			for range 30 {
				conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if err != nil {
					t.Fatal(err)
				}

				ctx, cancel := tc.end(t.Context())

				err = conn.SetDeadline(probeDeadline(ctx))
				if err != nil {
					t.Fatal(err)
				}

				stop := interruptOnDone(ctx, conn.SetDeadline)
				result := wait(ctx, conn)

				stop()
				cancel()

				err = conn.Close()
				if err != nil {
					t.Fatal(err)
				}

				if result.Code != tc.want {
					t.Fatalf("result = %+v, want code %v", result, tc.want)
				}
			}
		})
	}
}

func TestNativeReplyWaitClassifiesItsEnd(t *testing.T) {
	testReplyWait(t, func(ctx context.Context, conn *net.UDPConn) probe.Result {
		p := &icmpPinger{}

		return p.receiveNativeEcho(
			ctx, conn, net.IPv4(127, 0, 0, 1), 1, newProbeToken(), time.Now(), echoKindV4,
		)
	})
}

// A reply wait that runs its full time is loss, and one its caller's earlier deadline cuts
// short is not.
func TestStartReplyWaitEndsAsLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()

		ctx, cancel := startReplyWait(t.Context())
		defer cancel()

		<-ctx.Done()

		if waited := time.Since(started); waited != icmpTimeout {
			t.Errorf("waited %v, want %v", waited, icmpTimeout)
		}

		if result := unansweredResult(ctx, os.ErrDeadlineExceeded); result.Code != probe.Failed {
			t.Errorf("a full wait = %+v, want code %v", result, probe.Failed)
		}

		caller, stop := context.WithTimeout(t.Context(), icmpTimeout/2)
		defer stop()

		ctx, cancel = startReplyWait(caller)
		defer cancel()

		<-ctx.Done()

		result := unansweredResult(ctx, os.ErrDeadlineExceeded)
		if result.Code != probe.Unavailable {
			t.Errorf("a wait cut short = %+v, want code %v", result, probe.Unavailable)
		}
	})
}
