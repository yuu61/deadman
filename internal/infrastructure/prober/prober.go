// Package prober implements the probing modes behind the probe.Pinger port: native ICMP,
// SSH, SNMP, network namespace, VRF, RouterOS REST, TCP, TLS, QUIC and next-hop. Host
// reports which of them this host can send, by the same checks the modes use.
package prober

import (
	"fmt"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// LookupNetIP networks: "ip4" and "ip6" pin the address family a name resolves in, and "ip"
// lets the resolver choose.
const (
	networkIPv4 = "ip4"
	networkIPv6 = "ip6"
	networkAny  = "ip"
)

// usPerMs converts microseconds to milliseconds.
const usPerMs = 1000.0

var familyNetworks = map[probe.Family]string{
	probe.FamilyUnknown: networkAny,
	probe.FamilyIPv4:    networkIPv4,
	probe.FamilyIPv6:    networkIPv6,
}

// resolveNetwork is the network a name resolves in to pin family f; FamilyUnknown pins
// none.
func resolveNetwork(f probe.Family) string { return familyNetworks[f] }

// New builds a pinger from a compiled plan, or refuses one this OS has no way to send
// (unsendableOn). row is the ID of the row it probes for, stable across reloads and
// restarts and distinct among duplicate rows; the snmp method names the agent's test entry
// by it.
func New(plan probe.Plan, row string) (probe.Pinger, error) {
	err := unsendableOn(hostOS(), plan)
	if err != nil {
		return nil, err
	}

	return build(plan, row)
}

// build picks the adapter by the resolved parameter type. Compile already validated it.
func build(plan probe.Plan, row string) (probe.Pinger, error) {
	dest := plan.Destination()
	switch p := plan.Params().(type) {
	case probe.LocalParams:
		return newLocalPinger(dest, p)
	case probe.RelayParams:
		return newRelayPinger(dest, p, row)
	default:
		return nil, fmt.Errorf("invalid probe plan: %T parameters", p)
	}
}

func newLocalPinger(dest probe.Destination, params probe.LocalParams) (probe.Pinger, error) {
	switch p := params.(type) {
	case probe.Direct:
		return newICMPPinger(dest, p), nil
	case probe.TCP:
		return newTCPPinger(dest, p), nil
	case probe.TLS:
		return newTLSPinger(dest, p), nil
	case probe.QUIC:
		return newQUICPinger(dest, p)
	case probe.Nexthop:
		return newNexthopPinger(dest, p)
	default:
		return nil, fmt.Errorf("invalid local probe parameters: %T", p)
	}
}

func newRelayPinger(
	dest probe.Destination,
	params probe.RelayParams,
	row string,
) (probe.Pinger, error) {
	switch p := params.(type) {
	case probe.SNMP:
		return newSNMPPinger(dest, p, row)
	case probe.Netns:
		return newNetnsPinger(dest, p)
	case probe.VRF:
		return newVRFPinger(dest, p)
	case probe.RouterOS:
		return newRouterOSPinger(dest, p)
	case probe.SSH:
		return newSSHPinger(dest, p)
	default:
		return nil, fmt.Errorf("invalid relay probe parameters: %T", p)
	}
}
