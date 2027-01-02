package prober

import (
	"context"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// testReplyWait checks how wait classifies the end of a reply wait on a socket that nothing
// ever writes to. A UDP one will do, so the test needs no ICMP socket.
func testReplyWait(t *testing.T, wait func(*net.UDPConn) probe.Result) {
	t.Helper()

	listen := func(t *testing.T) *net.UDPConn {
		t.Helper()

		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { discard(conn.Close()) })

		return conn
	}

	t.Run("the time runs out", func(t *testing.T) {
		conn := listen(t)

		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()

		defer interruptOnDone(ctx, conn.SetDeadline)()

		if result := wait(conn); result.Code != probe.Failed {
			t.Errorf("result = %+v, want code %v", result, probe.Failed)
		}
	})

	t.Run("the socket fails", func(t *testing.T) {
		conn := listen(t)
		discard(conn.Close())

		if result := wait(conn); result.Code != probe.Unavailable {
			t.Errorf("result = %+v, want code %v", result, probe.Unavailable)
		}
	})
}

func TestNativeReplyWaitClassifiesItsEnd(t *testing.T) {
	testReplyWait(t, func(conn *net.UDPConn) probe.Result {
		p := &icmpPinger{}

		return p.receiveNativeEcho(
			conn, net.IPv4(127, 0, 0, 1), 1, newProbeToken(), time.Now(), echoKindV4,
		)
	})
}

func TestStartReplyWaitRunsItsFullTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()

		ctx, cancel := startReplyWait(t.Context())
		defer cancel()

		<-ctx.Done()

		if waited := time.Since(started); waited != icmpTimeout {
			t.Errorf("waited %v, want %v", waited, icmpTimeout)
		}
	})
}
