package probe

import (
	"net/netip"
	"strings"
	"testing"
)

// A value a relayed ping's command line carries as a bare operand is refused when it
// starts with '-', or the command parses it as an option. The headline case is an ssh
// relay of "-oProxyCommand=..." (arbitrary local command execution); a namespace's or VRF's
// name and the ping's destination are operands too.
func TestCompileRejectsOptionLikeOperands(t *testing.T) {
	for _, c := range []struct {
		name, operand string
		spec          Spec
	}{
		{"ssh_relay", "-oProxyCommand=/tmp/x", Spec{
			Addr: "192.0.2.1", Params: SSH{Host: "-oProxyCommand=/tmp/x", OS: OSLinux},
		}},
		{"ssh_relay_after_user", "-oProxyCommand=x", Spec{
			Addr: "192.0.2.1", Params: SSH{Host: "ops@-oProxyCommand=x", OS: OSLinux},
		}},
		{"ssh_address", "-8", Spec{
			Addr: "-8", Params: SSH{Host: "jump", OS: OSLinux, Family: FamilyIPv4},
		}},
		{"junos_address", "-8", Spec{
			Addr: "-8", Params: SSH{Host: "jump", OS: OSJUNOS, Family: FamilyIPv4},
		}},
		{"netns_name", "-x", Spec{Addr: "192.0.2.1", Params: Netns{Name: "-x"}}},
		{"netns_address", "-8", Spec{Addr: "-8", Params: Netns{Name: "ns", Family: FamilyIPv4}}},
		{"vrf_name", "-x", Spec{Addr: "192.0.2.1", Params: VRF{Name: "-x"}}},
		{"vrf_address", "-8", Spec{Addr: "-8", Params: VRF{Name: "blue", Family: FamilyIPv4}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := Compile(c.spec)
			if err == nil {
				t.Fatalf("accepted the option-like operand of %+v", c.spec)
			}

			if !strings.Contains(err.Error(), `"`+c.operand+`"`) {
				t.Errorf("error %q does not name the operand %q", err, c.operand)
			}
		})
	}
}

// A leading '-' is refused only where a command would read it as an option: not in a value
// given as a preceding flag's argument (the ssh user and key, a source), nor in the
// destination of a method that runs no command.
func TestCompileAcceptsDashesOutsideOperands(t *testing.T) {
	for _, s := range []Spec{
		{Addr: "192.0.2.1", Params: SSH{Host: "jump", OS: OSLinux, User: "-u", Key: "-k"}},
		{Addr: "192.0.2.1", Params: SSH{Host: "-u@jump", OS: OSLinux}},
		{Addr: "192.0.2.1", Params: SSH{Host: "jump", OS: OSLinux, Source: SourceInterface("-i")}},
		{Addr: "192.0.2.1", Params: Netns{Name: "ns", Source: SourceInterface("-i")}},
		{Addr: "-8", Params: Direct{}},
		{Addr: "-8", Params: TCP{Port: PortNumber(80)}},
		{Addr: "-8", Params: QUIC{}},
		{Addr: "-8", Params: Nexthop{Gateway: netip.MustParseAddr("192.0.2.254")}},
		{Addr: "-8", Params: SNMP{Host: "agent", Community: "c"}},
		{Addr: "-8", Params: RouterOS{Host: "router", Username: "u", Password: "p"}},
	} {
		_, err := Compile(s)
		if err != nil {
			t.Errorf("Compile(%+v) = %v, want it accepted", s, err)
		}
	}
}
