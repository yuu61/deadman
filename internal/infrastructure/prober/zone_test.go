package prober

import (
	"math"
	"net"
	"net/netip"
	"strings"
	"testing"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// noSuchZone names no interface on any host: it is longer than an interface name can be.
var noSuchZone = strings.Repeat("no-such-interface-", 20)

// loopbackInterface is the host's live loopback interface, whatever this OS calls it.
func loopbackInterface(t *testing.T) net.Interface {
	t.Helper()

	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 && iface.Flags&net.FlagUp != 0 {
			return iface
		}
	}

	t.Skip("no live loopback interface")

	return net.Interface{}
}

func TestScopeID(t *testing.T) {
	lo := loopbackInterface(t)

	got, err := scopeID(lo.Name)
	if err != nil || int(got) != lo.Index {
		t.Errorf("zone %q = %d, %v, want %d", lo.Name, got, err, lo.Index)
	}

	for zone, want := range map[string]uint32{"": 0, "0": 0, "2": 2, "4294967295": math.MaxUint32} {
		got, err = scopeID(zone)
		if err != nil || got != want {
			t.Errorf("zone %q = %d, %v, want %d", zone, got, err, want)
		}
	}

	for _, zone := range []string{noSuchZone, "-1", "4294967296", "99999999999999999999"} {
		got, err = scopeID(zone)
		if err == nil {
			t.Errorf("zone %q = %d, want an error", zone, got)
		}
	}
}

// Loopback answers ::1 whatever the scope, so an unknown zone dropped on the way to the
// socket shows here as a success.
func TestDirectRefusesAnUnknownZone(t *testing.T) {
	if !directICMPAvailable() {
		t.Skip("no ICMP socket can be opened on this host")
	}

	const address = "::1"

	var config net.ListenConfig

	conn, err := config.ListenPacket(t.Context(), "udp", net.JoinHostPort(address, "0"))
	if err != nil {
		t.Skipf("no such loopback address: %v", err)
	}

	discard(conn.Close())

	scoped := func(zone string) string { return address + "%" + zone }
	source := func(zone string) probe.Direct {
		return probe.Direct{Source: probe.SourceAddr(netip.MustParseAddr(scoped(zone)))}
	}

	requireEcho := func(t *testing.T, s probe.Spec, want bool) {
		t.Helper()

		p, err := New(compiled(t, s), "row#1")
		if err != nil {
			t.Fatal(err)
		}

		native, ok := p.(*icmpPinger)
		if !ok {
			t.Fatalf("direct pinger is %T", p)
		}

		for path, result := range map[string]probe.Result{
			"Send":           native.Send(t.Context()),
			"sendNativeEcho": native.sendNativeEcho(t.Context()),
		} {
			if result.IsSuccess() != want || (!want && result.Code != probe.Unavailable) {
				t.Errorf("%s: %+v, want success = %t", path, result, want)
			}
		}
	}

	t.Run("without a zone", func(t *testing.T) {
		requireEcho(t, probe.Spec{Addr: address, Params: probe.Direct{}}, true)
	})
	t.Run("destination", func(t *testing.T) {
		requireEcho(t, probe.Spec{Addr: scoped(noSuchZone), Params: probe.Direct{}}, false)
	})
	t.Run("source", func(t *testing.T) {
		requireEcho(t, probe.Spec{Addr: address, Params: source(noSuchZone)}, false)
	})
}
