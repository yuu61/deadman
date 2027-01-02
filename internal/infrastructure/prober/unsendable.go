package prober

import (
	"errors"
	"fmt"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// unsendableOn is why a host running os cannot send plan, or nil. It is the one place
// that refuses a row for the OS: such a row would build and then read ? on every round,
// with nothing on the screen to say why. It lists what is known not to work, so an OS
// nobody has tried keeps the portable methods. What the host lacks rather than the OS (a
// privilege, an installed command) is not its to judge. --check does not ask it: a
// configuration may be checked on another host than the one that monitors with it.
func unsendableOn(os probe.OS, plan probe.Plan) error {
	switch p := plan.Params().(type) {
	case probe.Direct:
		return unsendableDirectOn(os, plan.Destination(), p)
	case probe.Nexthop, probe.Netns, probe.VRF:
		if !linuxBuild(os) {
			return fmt.Errorf("probe=%s is only supported on Linux", plan.Method())
		}
	case probe.TCP, probe.TLS, probe.QUIC, probe.SSH, probe.RouterOS, probe.SNMP:
		// Sent the same way on every OS.
	default:
	}

	return nil
}

func unsendableDirectOn(os probe.OS, dest probe.Destination, d probe.Direct) error {
	// Only Linux reads the ICMP error a router returns for an oversized do-not-fragment
	// echo (its error queue). Elsewhere the echo times out and would count as loss.
	if d.Echo.DF && !linuxBuild(os) {
		return fmt.Errorf("direct df is not supported on %s", os)
	}

	if _, named := d.Source.Interface(); named {
		return unsendableInterfaceOn(os, dest, d.Family)
	}

	return nil
}

// unsendableInterfaceOn is why a host running os cannot send a direct echo of family to dest
// out a named interface, or nil. The echo names it in a control message. Where nothing reads
// the message, no error says so either: the echo leaves by the routes, and its reply would be
// shown as the named interface's.
func unsendableInterfaceOn(os probe.OS, dest probe.Destination, family probe.Family) error {
	// x/net implements no control message on Windows.
	if os == probe.OSWindows {
		return errors.New(
			"direct source=INTERFACE is not supported on Windows; write the interface's address",
		)
	}

	// FreeBSD's kernel discards an IPv4 message, and lets the routes overrule an IPv6 one
	// unless the address belongs to a link: its own ping -I is for those alone.
	if os == probe.OSFreeBSD && !linkLocalIPv6(dest) {
		return errors.New(
			"direct source=INTERFACE is for link-local IPv6 addresses only on FreeBSD; " +
				"write the interface's address",
		)
	}

	if !sendsByInterfaceInIPv6Only(os) || family == probe.FamilyIPv6 {
		return nil
	}

	remedy := "write the interface's address"
	if family == probe.FamilyUnknown {
		remedy += ", or add resolve_family=ipv6"
	}

	return fmt.Errorf("direct source=INTERFACE is IPv6 only on %s; %s", os, remedy)
}

func linkLocalIPv6(dest probe.Destination) bool {
	ip, ok := dest.IP()

	return ok && ip.Is6() && ip.IsLinkLocalUnicast()
}

// sendsByInterfaceInIPv6Only reports whether os heeds the control message of an IPv6 echo
// alone, failing one that the routes would send out another interface. x/net has no IPv4
// message on these, and only NetBSD's kernel would read one (IP_PKTINFO): NetBSD leaves this
// list once x/net sends it.
func sendsByInterfaceInIPv6Only(os probe.OS) bool {
	return os == "netbsd" || os == "openbsd" || os == "dragonfly"
}

// linuxBuild reports whether os runs the files built for Linux, which Android does too.
func linuxBuild(os probe.OS) bool { return os == probe.OSLinux || os == "android" }
