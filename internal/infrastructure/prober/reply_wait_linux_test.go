package prober

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/yuu61/deadman/internal/domain/probe"
)

func TestLinuxReplyWaitClassifiesItsEnd(t *testing.T) {
	testReplyWait(t, func(ctx context.Context, conn *net.UDPConn) probe.Result {
		rc, err := conn.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}

		pr := v4Probe(false, 1, newProbeToken())

		return pr.recv(ctx, rc, net.IPv4(127, 0, 0, 1), time.Now())
	})
}
