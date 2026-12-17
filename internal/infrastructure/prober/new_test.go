package prober

import (
	"net/netip"
	"runtime"
	"slices"
	"testing"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// The ping binary is chosen by the target's OS, not by probing a local ping6 (which
// is irrelevant to an ssh remote): Linux and FreeBSD use the unified `ping -6`, macOS its
// ping6. A name gets -4 where the ping would otherwise pick the family itself, so
// resolve_family holds; an IPv4 literal needs no flag.
func TestPingCommand(t *testing.T) {
	cases := []struct {
		name  string
		ipv   probe.Family
		os    probe.OS
		named bool
		want  []string
	}{
		{
			"ipv4_linux",
			probe.FamilyIPv4,
			probe.OSLinux,
			false,
			[]string{cmdPing, "-c", "1", "-W", "1"},
		},
		{
			"ipv4_linux_name",
			probe.FamilyIPv4,
			probe.OSLinux,
			true,
			[]string{cmdPing, "-4", "-c", "1", "-W", "1"},
		},
		{
			"ipv4_darwin",
			probe.FamilyIPv4,
			probe.OSDarwin,
			false,
			[]string{cmdPing, "-c", "1", "-W", "1000"},
		},
		{
			"ipv4_darwin_name",
			probe.FamilyIPv4,
			probe.OSDarwin,
			true,
			[]string{cmdPing, "-c", "1", "-W", "1000"},
		},
		{
			"ipv4_freebsd",
			probe.FamilyIPv4,
			probe.OSFreeBSD,
			false,
			[]string{cmdPing, "-c", "1", "-W", "1000"},
		},
		{
			"ipv4_freebsd_name",
			probe.FamilyIPv4,
			probe.OSFreeBSD,
			true,
			[]string{cmdPing, "-4", "-c", "1", "-W", "1000"},
		},
		{
			"ipv6_linux",
			probe.FamilyIPv6,
			probe.OSLinux,
			false,
			[]string{cmdPing, "-6", "-c", "1", "-W", "1"},
		},
		{
			"ipv6_freebsd",
			probe.FamilyIPv6,
			probe.OSFreeBSD,
			true,
			[]string{cmdPing, "-6", "-c", "1", "-W", "1000"},
		},
		{"ipv6_darwin", probe.FamilyIPv6, probe.OSDarwin, false, []string{cmdPing6, "-c", "1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := pingCommand(c.ipv, c.os, c.named); !slices.Equal(got, c.want) {
				t.Errorf("pingCommand(%d, %q, %v) = %v, want %v", c.ipv, c.os, c.named, got, c.want)
			}
		})
	}
}

// compiled compiles s or fails the test: adapters are built from plans only.
func compiled(t *testing.T, s probe.Spec) probe.Plan {
	t.Helper()

	plan, err := probe.Compile(s)
	if err != nil {
		t.Fatalf("Compile(%+v): %v", s, err)
	}

	return plan
}

// sendCase is a plan and which OSes cannot send it. It is asked of any OS, so a rule such
// as "all but Linux" holds for the ones no list names.
type sendCase struct {
	name       string
	spec       probe.Spec
	unsendable func(probe.OS) bool
}

func sentEverywhere(probe.OS) bool { return false }

func unsentOffLinux(os probe.OS) bool { return os != probe.OSLinux && os != "android" }

func unsentOnWindows(os probe.OS) bool { return os == probe.OSWindows }

// unsentOnWindowsAndBSD is an interface source the OS cannot honor: Windows has no
// control message at all, and the BSDs none for IPv4.
func unsentOnWindowsAndBSD(os probe.OS) bool {
	switch os {
	case probe.OSWindows, probe.OSFreeBSD, "netbsd", "openbsd", "dragonfly":
		return true
	default:
		return false
	}
}

// sendCases has every method, and every option whose support depends on the OS.
func sendCases() []sendCase {
	direct := func(d probe.Direct) probe.Spec { return probe.Spec{Addr: "192.0.2.1", Params: d} }
	with := func(p probe.Params) probe.Spec { return probe.Spec{Addr: "192.0.2.1", Params: p} }

	return []sendCase{
		{"direct", direct(probe.Direct{}), sentEverywhere},
		{
			"direct size",
			direct(probe.Direct{Echo: probe.EchoOptions{Size: probe.PayloadBytes(8972)}}),
			sentEverywhere,
		},
		{
			"direct df",
			direct(probe.Direct{Echo: probe.EchoOptions{Size: probe.PayloadBytes(8972), DF: true}}),
			unsentOffLinux,
		},
		{
			"direct source address",
			direct(probe.Direct{Source: probe.SourceAddr(netip.MustParseAddr("192.0.2.9"))}),
			sentEverywhere,
		},
		{
			// An IPv4 literal: the BSDs would silently ignore the interface.
			"direct source interface",
			direct(probe.Direct{Source: probe.SourceInterface("eth1")}),
			unsentOnWindowsAndBSD,
		},
		{
			// A name without resolve_family may resolve to IPv4, so the BSDs refuse
			// it too.
			"direct source interface name",
			probe.Spec{
				Addr:   "example.com",
				Params: probe.Direct{Source: probe.SourceInterface("eth1")},
			},
			unsentOnWindowsAndBSD,
		},
		{
			// IPv6 packet info exists on the BSDs, so only Windows refuses it.
			"direct source interface ipv6",
			probe.Spec{
				Addr:   "2001:db8::1",
				Params: probe.Direct{Source: probe.SourceInterface("eth1")},
			},
			unsentOnWindows,
		},
		{
			"nexthop",
			with(probe.Nexthop{Gateway: netip.MustParseAddr("192.0.2.254")}),
			unsentOffLinux,
		},
		{"netns", with(probe.Netns{Name: "ns"}), unsentOffLinux},
		{"vrf", with(probe.VRF{Name: "v"}), unsentOffLinux},
		{"tcp", with(probe.TCP{Port: probe.PortNumber(80)}), sentEverywhere},
		{"quic", with(probe.QUIC{}), sentEverywhere},
		{
			// The relay's ping takes the source and df, so this OS does not matter.
			"ssh",
			with(probe.SSH{
				Host: "jump", OS: probe.OSLinux, Source: probe.SourceInterface("eth1"),
				Echo: probe.EchoOptions{DF: true},
			}),
			sentEverywhere,
		},
		{"routeros", with(probe.RouterOS{Host: "r", Username: "u", Password: "p"}), sentEverywhere},
		{"snmp", with(probe.SNMP{Host: "agent", Community: "c"}), sentEverywhere},
	}
}

// What an OS cannot send is refused for that OS alone, and every other plan of every method
// is left to build.
func TestUnsendableOn(t *testing.T) {
	covered := map[probe.Method]bool{}
	// The last ones are GOOS values hostOS passes through, not names the domain knows.
	oses := []probe.OS{
		probe.OSLinux, probe.OSDarwin, probe.OSFreeBSD, probe.OSWindows,
		"android", "netbsd", "openbsd", "dragonfly", "illumos",
	}

	for _, c := range sendCases() {
		plan := compiled(t, c.spec)
		covered[plan.Method()] = true

		for _, os := range oses {
			err := unsendableOn(os, plan)
			if want := c.unsendable(os); (err != nil) != want {
				t.Errorf("%s on %s: error %v, want one = %v", c.name, os, err, want)
			}
		}
	}

	for _, m := range probe.Methods() {
		if !covered[m] {
			t.Errorf("no sample plan for %s", m)
		}
	}
}

// New refuses what this OS cannot send and builds the rest. Check, which --check runs,
// accepts them all: the config may be checked on another host than the one that uses it.
func TestNewRefusesWhatThisOSCannotSend(t *testing.T) {
	for _, c := range sendCases() {
		plan := compiled(t, c.spec)

		err := Check(plan)
		if err != nil {
			t.Errorf("%s: Check = %v, want no error on any OS", c.name, err)
		}

		p, err := New(plan, "row#1")
		if want := c.unsendable(hostOS()); (err != nil) != want {
			t.Errorf("%s on %s: New error %v, want one = %v", c.name, hostOS(), err, want)
		}

		if closer, ok := p.(interface{ Close() }); ok {
			closer.Close()
		}
	}
}

// Every method's parameters reach an adapter, on every OS.
func TestEveryMethodBuildsItsCompiledParams(t *testing.T) {
	for _, c := range sendCases() {
		plan := compiled(t, c.spec)
		if plan.Method() == probe.MethodNexthop && runtime.GOOS != "linux" {
			continue // its transport is Linux's alone.
		}

		p, err := build(plan, "row#1")
		if err != nil || p == nil {
			t.Errorf("%s did not build: %v", c.name, err)
		}

		if closer, ok := p.(interface{ Close() }); ok {
			closer.Close()
		}
	}
}

// An uncompiled zero plan cannot be dispatched.
func TestNewRejectsZeroPlan(t *testing.T) {
	_, err := New(probe.Plan{}, "row#1")
	if err == nil {
		t.Fatal("the tcp builder accepted a direct plan")
	}
}
