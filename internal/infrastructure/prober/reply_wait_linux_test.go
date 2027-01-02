package prober

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// pollerConn wraps a nonblocking socket as dialICMP does.
func pollerConn(t *testing.T, fd int) icmpConn {
	t.Helper()

	f := os.NewFile(uintptr(fd), "test")

	t.Cleanup(func() { discard(f.Close()) })

	rc, err := f.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}

	return icmpConn{f: f, rc: rc}
}

// The forced (nexthop) probe's wait is the same one. A UDP socket will do, so the test needs
// no ICMP one.
func TestLinuxReplyWaitEnds(t *testing.T) {
	testReplyWait(t, func(t *testing.T) silentWait {
		t.Helper()

		fd, err := unix.Socket(
			unix.AF_INET,
			unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC,
			0,
		)
		if err != nil {
			t.Fatal(err)
		}

		conn := pollerConn(t, fd)
		pr := v4Probe(false, 1, newProbeToken())

		return silentWait{
			wait: func(ctx context.Context) probe.Result {
				return pr.recv(ctx, conn, net.IPv4(127, 0, 0, 1), time.Now())
			},
			close: func() { discard(conn.f.Close()) },
		}
	})
}

// A send waits for room in a full send buffer, until its time runs out.
func TestLinuxSendEndsWithItsTime(t *testing.T) {
	pair, err := unix.Socketpair(
		unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0,
	)
	if err != nil {
		t.Fatal(err)
	}

	conn := pollerConn(t, pair[0])
	pollerConn(t, pair[1]) // the peer, which never reads.

	for err == nil {
		err = unix.Sendmsg(pair[0], []byte("echo"), nil, nil, 0)
	}

	if !retryableSend(err) {
		t.Fatalf("fill the send buffer: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()

	_, err = sendProbe(ctx, conn, []byte("echo"), nil)
	if !isTimeout(err) {
		t.Errorf("a send that stays stuck: %v, want a timeout", err)
	}
}
