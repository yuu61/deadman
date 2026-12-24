package prober

import (
	"context"
	"errors"
	"math"
	"net"
	"net/netip"
	"os"
	"strconv"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv6"

	"github.com/yuu61/deadman/internal/domain/probe"
)

func TestNativeEchoLiteralPreservesZone(t *testing.T) {
	p := &icmpPinger{
		dest: compiled(t, probe.Spec{Addr: "fe80::1%en0", Params: probe.Direct{}}).Destination(),
	}

	resolved, err := p.resolveNativeEcho(t.Context())
	if err != nil || resolved.Zone != "en0" || !resolved.IP.Equal(net.ParseIP("fe80::1")) {
		t.Fatalf("scoped literal: %v, %v", resolved, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if result := p.sendNativeEcho(ctx); result.Code != probe.Unavailable {
		t.Fatalf("canceled probe = %+v", result)
	}
}

// A name probes the resolver's first address on this path too, as on Linux and in the other
// methods: no family of its own is preferred.
func TestNativeEchoNameTakesResolversFirstAddress(t *testing.T) {
	useProbeDNS(t, []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}, nil)

	name := "dual-stack.example.invalid."

	first, err := lookupFirst(t.Context(), networkAny, name)
	if err != nil {
		t.Fatal(err)
	}

	p := &icmpPinger{
		dest:    compiled(t, probe.Spec{Addr: name, Params: probe.Direct{}}).Destination(),
		network: resolveNetwork(probe.FamilyUnknown),
	}

	resolved, err := p.resolveNativeEcho(t.Context())
	if err != nil || !resolved.IP.Equal(net.IP(first.AsSlice())) {
		t.Fatalf(
			"resolved %v (%v), want the resolver's first address %v",
			resolved,
			err,
			first,
		)
	}
}

func TestNativeEchoReplyRejectsUnrelatedEchoes(t *testing.T) {
	peer := net.ParseIP("fe80::2")
	token := []byte("our-token")
	reply := icmp.Message{
		Type: ipv6.ICMPTypeEchoReply,
		Body: &icmp.Echo{ID: 123, Seq: 1, Data: token},
	}

	data, err := reply.Marshal(nil)
	if err != nil {
		t.Fatal(err)
	}

	from := &net.IPAddr{IP: peer, Zone: "en0"}
	if !nativeEchoReply(data, from, peer, 123, token, true, echoKindV6) {
		t.Fatal("matching raw reply rejected")
	}

	if nativeEchoReply(data, from, peer, 124, token, true, echoKindV6) {
		t.Fatal("other raw identifier accepted")
	}

	if !nativeEchoReply(data, from, peer, 124, token, false, echoKindV6) {
		t.Fatal("kernel datagram identifier not accepted")
	}

	if nativeEchoReply(data, from, peer, 123, []byte("other"), false, echoKindV6) {
		t.Fatal("other probe payload accepted")
	}

	if nativeEchoReply(data, from, net.ParseIP("fe80::3"), 123, token, false, echoKindV6) {
		t.Fatal("other peer accepted")
	}
}

// A zoned source binds a real socket when the host permits raw ICMP.
func TestNativeEchoScopedLoopback(t *testing.T) {
	if !useICMPPrivileged() {
		t.Skip("raw ICMP unavailable")
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback == 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}

		source := netip.MustParseAddr("::1").WithZone(iface.Name)

		socket, err := icmp.ListenPacket("ip6:ipv6-icmp", source.String())
		if err != nil {
			t.Skipf("this OS cannot bind a scoped loopback source: %v", err)
		}

		err = socket.Close()
		if err != nil {
			t.Fatal(err)
		}

		for _, size := range []int{24, 8972} {
			t.Run(strconv.Itoa(size), func(t *testing.T) {
				p := &icmpPinger{
					dest: compiled(
						t,
						probe.Spec{Addr: "::1", Params: probe.Direct{}},
					).Destination(),
					source:     probe.SourceAddr(source),
					privileged: true,
					echo:       probe.EchoOptions{Size: probe.PayloadBytes(size)},
				}
				if result := p.sendNativeEcho(t.Context()); !result.IsSuccess() {
					t.Fatalf("scoped loopback: %+v", result)
				}
			})
		}

		return
	}

	t.Skip("no live loopback interface")
}

// Both families and every size reach loopback on this path, on whichever ICMP socket the
// host permits. The larger one fills a 9000-byte jumbo packet over IPv4.
func TestNativeEchoLoopback(t *testing.T) {
	if !directICMPAvailable() {
		t.Skip("no ICMP socket can be opened on this host")
	}

	for _, address := range []string{"127.0.0.1", "::1"} {
		for _, size := range []int{probe.DirectPayloadSize, 8972} {
			t.Run(address+"/"+strconv.Itoa(size), func(t *testing.T) {
				var config net.ListenConfig

				conn, err := config.ListenPacket(t.Context(), "udp", net.JoinHostPort(address, "0"))
				if err != nil {
					t.Skipf("no such loopback address: %v", err)
				}

				err = conn.Close()
				if err != nil {
					t.Fatal(err)
				}

				p := &icmpPinger{
					dest: compiled(
						t,
						probe.Spec{Addr: address, Params: probe.Direct{}},
					).Destination(),
					privileged: useICMPPrivileged(),
					echo:       probe.EchoOptions{Size: probe.PayloadBytes(size)},
				}
				if result := p.sendNativeEcho(t.Context()); !result.IsSuccess() {
					t.Fatalf("loopback: %+v", result)
				}
			})
		}
	}
}

// congestedConn refuses the first writes as a full output queue does, and reports every
// write to attempt.
type congestedConn struct {
	net.PacketConn

	refusals int
	attempt  func()
}

func (c *congestedConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	c.attempt()

	if c.refusals > 0 {
		c.refusals--

		return 0, &net.OpError{Op: "write", Err: os.NewSyscallError("sendto", syscall.ENOBUFS)}
	}

	return len(b), nil
}

// A full output queue is waited out, and the RTT starts at the send that went through. One
// that stays full ends with the reply wait: nothing was sent.
func TestNativeEchoRetriesAFullQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began, attempts := time.Now(), 0
		conn := &congestedConn{refusals: 3, attempt: func() { attempts++ }}

		start, err := writeNativeEcho(t.Context(), conn, []byte("echo"), &net.IPAddr{})
		if err != nil || attempts != 4 || start.Sub(began) != 3*sendRetryInterval {
			t.Fatalf("sent after %d attempts and %v: %v", attempts, start.Sub(began), err)
		}

		ctx, cancel := startReplyWait(t.Context())
		defer cancel()

		conn.refusals = math.MaxInt

		_, err = writeNativeEcho(ctx, conn, []byte("echo"), &net.IPAddr{})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a queue that stays full: %v", err)
		}
	})
}
