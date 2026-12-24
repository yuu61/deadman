package prober

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"testing"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv6"

	"github.com/yuu61/deadman/internal/domain/probe"
)

func TestPortableLiteralPreservesZone(t *testing.T) {
	p := &icmpPinger{
		dest: compiled(t, probe.Spec{Addr: "fe80::1%en0", Params: probe.Direct{}}).Destination(),
	}

	resolved, err := p.resolvePortable(t.Context())
	if err != nil || resolved.Zone != "en0" || !resolved.IP.Equal(net.ParseIP("fe80::1")) {
		t.Fatalf("scoped literal: %v, %v", resolved, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if result := p.sendPortable(ctx); result.Code != probe.Unavailable {
		t.Fatalf("canceled probe = %+v", result)
	}
}

// A name probes the resolver's first address on the portable path too, as on Linux and in
// the other methods: no family of its own is preferred.
func TestPortableNameTakesResolversFirstAddress(t *testing.T) {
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

	resolved, err := p.resolvePortable(t.Context())
	if err != nil || !resolved.IP.Equal(net.IP(first.AsSlice())) {
		t.Fatalf(
			"portable resolved %v (%v), want the resolver's first address %v",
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

// Exercise the scoped adapter on a real socket when the host permits raw ICMP.
func TestPortableScopedLoopback(t *testing.T) {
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
				if result := p.sendPortable(t.Context()); !result.IsSuccess() {
					t.Fatalf("scoped loopback: %+v", result)
				}
			})
		}

		return
	}

	t.Skip("no live loopback interface")
}
