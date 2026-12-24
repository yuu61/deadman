package prober

import (
	"errors"
	"fmt"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// errInterfaceSource is the build error of a direct row that names its egress where no
// socket option sends by it.
var errInterfaceSource = errors.New(
	"direct source=INTERFACE is not supported on Windows; write the interface's address",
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
		return unsendableDirectOn(os, p)
	case probe.Nexthop, probe.Netns, probe.VRF:
		if !linuxBuild(os) {
			return fmt.Errorf("probe=%s is only supported on Linux", plan.Method())
		}
	case probe.TCP, probe.QUIC, probe.SSH, probe.RouterOS, probe.SNMP:
		// Sent the same way on every OS.
	default:
	}

	return nil
}

func unsendableDirectOn(os probe.OS, d probe.Direct) error {
	// Only Linux reads the ICMP error a router returns for an oversized do-not-fragment
	// echo (its error queue). Elsewhere the echo times out and would count as loss.
	if d.Echo.DF && !linuxBuild(os) {
		return fmt.Errorf("direct df is not supported on %s", os)
	}

	// x/net implements no control message on Windows, so pro-bing cannot set the egress.
	if _, named := d.Source.Interface(); named && os == probe.OSWindows {
		return errInterfaceSource
	}

	return nil
}

// linuxBuild reports whether os runs the files built for Linux, which Android does too.
func linuxBuild(os probe.OS) bool { return os == probe.OSLinux || os == "android" }
