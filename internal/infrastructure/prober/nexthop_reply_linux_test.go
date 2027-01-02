//go:build linux

package prober

import (
	"context"
	"net"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
	"golang.org/x/sys/unix"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// The forced probe's reply matcher (the direct prober's, on its raw socket) accepts only
// the reply to its own probe in either family: the right peer, id, seq and token, and an
// echo reply rather than a request.
func TestForcedReplyMatch(t *testing.T) {
	const (
		id  = 0xabcd
		seq = 5
	)

	for _, fam := range []struct {
		name            string
		family          probe.Family
		peer, otherPeer string
		reply, request  icmp.Type
	}{
		{
			"IPv4", probe.FamilyIPv4, "203.0.113.9", "198.51.100.1",
			ipv4.ICMPTypeEchoReply, ipv4.ICMPTypeEcho,
		},
		{
			"IPv6", probe.FamilyIPv6, "2001:db8::9", "2001:db8::a",
			ipv6.ICMPTypeEchoReply, ipv6.ICMPTypeEchoRequest,
		},
	} {
		t.Run(fam.name, func(t *testing.T) {
			token := []byte{0x01, 0x02, 0x03, 0x04}
			peer := net.ParseIP(fam.peer)
			reply := marshalEcho(t, fam.reply, id, seq, token)

			probeOf := func(id, seq int, token []byte) icmpProbe {
				return icmpProbe{
					fam: icmpFamilyFor(
						fam.family,
					),
					privileged: true,
					id:         id,
					seq:        seq,
					token:      token,
				}
			}

			if !probeOf(id, seq, token).match(reply, sockaddrOf(t, peer), peer) {
				t.Fatal("the matching reply was rejected")
			}

			// A reply from a different host, with a different id/seq, or with the right
			// id/seq but another process's token, is rejected; so is an echo request.
			for what, c := range map[string]struct {
				b       []byte
				from    unix.Sockaddr
				id, seq int
				token   []byte
			}{
				"from the wrong source": {reply, sockaddrOf(t, net.ParseIP(fam.otherPeer)), id, seq, token},
				"with the wrong id":     {reply, sockaddrOf(t, peer), id + 1, seq, token},
				"with the wrong seq":    {reply, sockaddrOf(t, peer), id, seq + 1, token},
				"with the wrong token": {
					reply, sockaddrOf(t, peer), id, seq, []byte{0x09, 0x09, 0x09, 0x09},
				},
				"that is a request": {
					marshalEcho(t, fam.request, id, seq, token), sockaddrOf(t, peer), id, seq, token,
				},
			} {
				if probeOf(c.id, c.seq, c.token).match(c.b, c.from, peer) {
					t.Errorf("matched a reply %s", what)
				}
			}
		})
	}
}

func sockaddrOf(t *testing.T, ip net.IP) unix.Sockaddr {
	t.Helper()

	sa, err := ipSockaddr(ip, 0)
	if err != nil {
		t.Fatal(err)
	}

	return sa
}

// replyTestWaiter is a forced probe's reply socket on loopback; it needs a raw ICMP socket.
func replyTestWaiter(t *testing.T) replyWaiter {
	t.Helper()

	w, err := listenReplies(probe.FamilyIPv4, net.ParseIP("127.0.0.1"), 1)
	if err != nil {
		t.Skipf("raw ICMP socket unavailable: %v", err)
	}

	return w
}

func unansweredEcho() sentEcho {
	return sentEcho{peer: net.ParseIP("127.0.0.1"), id: 1, seq: 1, at: time.Now()}
}

func TestEchoWaitStopsOnCancellation(t *testing.T) {
	w := replyTestWaiter(t)
	defer func() { discard(w.close()) }()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	timer := time.AfterFunc(20*time.Millisecond, cancel)
	defer timer.Stop()

	start := time.Now()

	_, err := w.wait(ctx, unansweredEcho(), start.Add(5*time.Second))
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("canceled wait: error=%v elapsed=%s", err, time.Since(start))
	}
}

// The wait's context and the socket both end at the deadline, and either can be first. It is
// the target's silence whichever is.
func TestEchoWaitRunsOutAsLoss(t *testing.T) {
	for range 30 {
		w := replyTestWaiter(t)
		deadline := time.Now().Add(time.Millisecond)
		ctx, cancel := context.WithDeadline(t.Context(), deadline)

		_, err := w.wait(ctx, unansweredEcho(), deadline)

		cancel()
		discard(w.close())

		if result := unansweredResult(err); err == nil || result.Code != probe.Failed {
			t.Fatalf("a wait that ran out: %+v (%v), want code %v", result, err, probe.Failed)
		}
	}
}
