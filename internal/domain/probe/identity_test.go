package probe

import (
	"net/netip"
	"testing"
)

// Identity spellings name existing logs; equality between two generated identities
// alone would allow both to change together and silently switch log files. The rows
// pin every field Compile can add: each method's required keys, the family digits
// (literal IPv4 and IPv6, and an unresolved name), the non-default echo options, the
// JUNOS options in their order, and each relay OS.
func TestIdentitySpellingContract(t *testing.T) {
	const addr = "192.0.2.1"

	jumbo := EchoOptions{Size: PayloadBytes(1400), DF: true}

	for _, c := range []struct {
		name   string
		addr   string // the target address; empty is addr.
		params Params
		want   string
	}{
		{"direct", "", Direct{Source: SourceInterface("eth0")}, `"direct":"192.0.2.1":"eth0":"1":`},
		{"tcp", "", TCP{Port: PortNumber(443)}, `"tcp":"192.0.2.1":"443":"1":`},
		{"snmp", "", SNMP{Host: "agent", Community: "secret"}, `"snmp":"192.0.2.1":"agent":`},
		{
			"netns", "",
			Netns{Name: "prod", Source: SourceInterface("eth1")},
			`"netns":"192.0.2.1":"prod":"eth1":"1":`,
		},
		{"vrf", "", VRF{Name: "blue"}, `"vrf":"192.0.2.1":"blue":"":"1":`},
		{
			"routeros", "",
			RouterOS{
				Host: "router", Scheme: "http", Port: PortNumber(8080),
				Username: "user", Password: "secret", Verify: VerifyDisabled,
			},
			`"routeros":"192.0.2.1":"router":"http":"8080":"noverify":`,
		},
		{
			"quic", "",
			QUIC{Port: PortNumber(8443), ALPN: "hq", SNI: "example.com", Verify: VerifyEnabled},
			`"quic":"192.0.2.1":"8443":"1":"hq":"example.com":"verify":`,
		},
		{
			"ssh", "",
			SSH{
				Host: "ops@jump", OS: OSLinux, Key: "secret",
				Source: SourceAddr(netip.MustParseAddr("192.0.2.9")),
			},
			`"ssh":"192.0.2.1":"jump":"192.0.2.9":"Linux":"1":`,
		},
		{
			"nexthop", "",
			Nexthop{Gateway: netip.MustParseAddr("192.0.2.254"), Source: SourceInterface("eth1")},
			`"nexthop":"192.0.2.1":"192.0.2.254":"eth1":`,
		},
		{"direct_ipv6", "2001:db8::1", Direct{}, `"direct":"2001:db8::1":"":"2":`},
		{"direct_name", "example.com", Direct{}, `"direct":"example.com":"":"0":`},
		{
			"quic_name", "example.com",
			QUIC{},
			`"quic":"example.com":"443":"0":"h3":"example.com":"noverify":`,
		},
		{"direct_echo", "", Direct{Echo: jumbo}, `"direct":"192.0.2.1":"":"1":"size=1400":"df":`},
		{
			"netns_echo", "",
			Netns{Name: "prod", Echo: jumbo},
			`"netns":"192.0.2.1":"prod":"":"1":"size=1400":"df":`,
		},
		{
			"ssh_echo", "",
			SSH{Host: "jump", OS: OSLinux, Echo: jumbo},
			`"ssh":"192.0.2.1":"jump":"":"Linux":"1":"size=1400":"df":`,
		},
		{
			"ssh_junos", "",
			SSH{
				Host: "r", OS: OSJUNOS, Echo: jumbo,
				Source:    SourceAddr(netip.MustParseAddr("192.0.2.9")),
				Interface: CLIWordOf("ge-0/0/0.0"), Instance: CLIWordOf("MGMT"),
			},
			`"ssh":"192.0.2.1":"r":"192.0.2.9":"JUNOS":"1":"size=1400":"df":` +
				`"interface=ge-0/0/0.0":"instance=MGMT":`,
		},
		{"ssh_darwin", "", SSH{Host: "jump", OS: OSDarwin}, `"ssh":"192.0.2.1":"jump":"":"Darwin":"1":`},
		{"ssh_freebsd", "", SSH{Host: "jump", OS: OSFreeBSD}, `"ssh":"192.0.2.1":"jump":"":"FreeBSD":"1":`},
	} {
		t.Run(c.name, func(t *testing.T) {
			target := c.addr
			if target == "" {
				target = addr
			}

			plan := mustCompile(t, Spec{Addr: target, Params: c.params})
			if got := plan.Identity(); got != c.want {
				t.Fatalf("Identity = %q, want %q", got, c.want)
			}
		})
	}
}
