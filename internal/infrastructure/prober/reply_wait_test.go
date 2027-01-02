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

// silentWait is a reply wait on a socket that nothing ever writes to.
type silentWait struct {
	wait  func(context.Context) probe.Result
	close func() // closes the socket under the wait.
}

// testReplyWait checks every end of a reply wait but the reply, on the waits that open makes.
func testReplyWait(t *testing.T, open func(*testing.T) silentWait) {
	t.Helper()

	t.Run("the time runs out", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()

		if result := open(t).wait(ctx); result.Code != probe.Failed {
			t.Errorf("result = %+v, want code %v", result, probe.Failed)
		}
	})

	t.Run("the caller calls it off", func(t *testing.T) {
		waiting := make(chan struct{})
		close(waiting)

		assertCancelEndsSend(t, open(t).wait, waiting)
	})

	t.Run("the socket fails", func(t *testing.T) {
		silent := open(t)
		silent.close()

		if result := silent.wait(t.Context()); result.Code != probe.Unavailable {
			t.Errorf("result = %+v, want code %v", result, probe.Unavailable)
		}
	})
}

// A UDP socket will do, so the test needs no ICMP one.
func TestNativeReplyWaitEnds(t *testing.T) {
	testReplyWait(t, func(t *testing.T) silentWait {
		t.Helper()

		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { discard(conn.Close()) })

		return silentWait{
			wait: func(ctx context.Context) probe.Result {
				return (&icmpPinger{}).receiveNativeEcho(
					ctx, conn, net.IPv4(127, 0, 0, 1), 1, newProbeToken(), time.Now(), echoKindV4,
				)
			},
			close: func() { discard(conn.Close()) },
		}
	})
}

// stuckConn is a connection whose write waits for its deadline, as one does on a full send
// buffer.
type stuckConn struct {
	net.PacketConn

	deadline chan struct{}
}

func (c stuckConn) SetDeadline(time.Time) error {
	close(c.deadline)

	return nil
}

func (c stuckConn) WriteTo([]byte, net.Addr) (int, error) {
	<-c.deadline

	return 0, os.ErrDeadlineExceeded
}

func TestNativeEchoSendEndsWithItsTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), icmpTimeout)
		defer cancel()

		_, err := writeNativeEcho(ctx, stuckConn{deadline: make(chan struct{})}, nil, &net.IPAddr{})
		if !isTimeout(err) {
			t.Errorf("a send that stays stuck: %v, want a timeout", err)
		}
	})
}
