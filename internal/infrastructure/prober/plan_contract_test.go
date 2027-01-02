package prober

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/yuu61/deadman/internal/domain/probe"
)

// addPlanSeeds adds the spellings earlier fixes were about: zones, IPv4-mapped literals,
// user@host relays, a port or brackets in a relay, spaces, shell syntax and option-like
// operands. Each seed is the destination, the relay, a namespace name, and two values
// that fill the credentials and the source interface.
func addPlanSeeds(f *testing.F) {
	f.Helper()

	for _, seed := range [][5]string{
		{"192.0.2.1", "jump", "ns", "ops", "/k"},
		{"example.com", "ops@jump", "blue", "", ""},
		{"fe80::1%eth0", "fe80::2%eth0", "ns", "eth0", "secret"},
		{"::ffff:192.0.2.1", "::ffff:192.0.2.9", "ns", "eth1", "k"},
		{"2001:db8::1", "[2001:db8::2]", "v", "u", "p"},
		{"example.com", "r1:8443", "ns", "u", "p"},
		{"web 1", "router.example", "n s", "u v", "p q"},
		{"h*", "$(reboot)", "ns", "it's", "`id`"},
		{"-8", "-oProxyCommand=/tmp/x", "-x", "-l", "-i"},
		{"192.0.2.1", "ops@admin@jump", "ns", "u", "p"},
		{"192.0.2.1", "router_1.example", "ns", "u", "p"},
		{"192.0.2.1", "jump", "ns\x00bad", "user\x00bad", "key\x00bad"},
		{"fe80::1%eth\x00bad", "fe80::2%eth\x00bad", "ns", "eth0", "key"},
		{"192.0.2.33", "198.51.100.1", "MGMT", "ge-0/0/0.0", "ops"},
		{"192.0.2.1", "fe80::1%イーサネット", "ns", "u", "p"},
		{"192.0.2.1", "fe80::1%a#b[c]", "ns", "u", "p"},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3], seed[4])
	}
}

// buildableSpecs spells the modes whose adapters do no I/O when built over the fuzzed
// values. The relayed ones are tried with and without a resolve family, so both literals
// and host names reach Compile.
func buildableSpecs(addr, relay, name, value, secret string) []probe.Spec {
	var src probe.Source
	if value != "" {
		src = probe.SourceInterface(value)
	}

	var iface, instance probe.CLIWord
	if value != "" {
		iface = probe.CLIWordOf(value)
	}

	if name != "" {
		instance = probe.CLIWordOf(name)
	}

	echo := probe.EchoOptions{Size: probe.PayloadBytes(8972), DF: true}
	families := []probe.Family{probe.FamilyUnknown, probe.FamilyIPv4, probe.FamilyIPv6}

	specs := make([]probe.Spec, 0, 1+6*len(families))
	specs = append(
		specs,
		probe.Spec{
			Addr:   addr,
			Params: probe.RouterOS{Host: relay, Username: value, Password: secret},
		},
	)

	for _, family := range families {
		specs = append(
			specs,
			probe.Spec{Addr: addr, Params: probe.TCP{Port: probe.PortNumber(80), Family: family}},
			probe.Spec{
				Addr:   addr,
				Params: probe.Netns{Name: name, Source: src, Family: family, Echo: echo},
			},
			probe.Spec{Addr: addr, Params: probe.VRF{Name: name, Family: family, Echo: echo}},
			probe.Spec{
				Addr: addr,
				Params: probe.SSH{
					Host:   relay,
					OS:     probe.OSLinux,
					Family: family,
					User:   value,
					Key:    secret,
					Echo:   echo,
				},
			},
			probe.Spec{
				Addr: addr,
				Params: probe.SSH{
					Host:   relay,
					OS:     probe.OSDarwin,
					Family: family,
					User:   value,
					Key:    secret,
					Echo:   echo,
				},
			},
			probe.Spec{
				Addr: addr,
				Params: probe.SSH{
					Host: relay, OS: probe.OSJUNOS, Family: family, User: secret,
					Echo: echo, Interface: iface, Instance: instance,
				},
			},
		)
	}

	return specs
}

// A plan Compile accepts builds, and what its adapter built can be sent every round: no
// argv value holds a NUL, which no exec can pass, or is an operand the command would read
// as an option, and the RouterOS request goes to the compiled host, zone and port.
func FuzzCompiledPlansBuild(f *testing.F) {
	addPlanSeeds(f)

	f.Fuzz(func(t *testing.T, addr, relay, name, value, secret string) {
		for _, spec := range buildableSpecs(addr, relay, name, value, secret) {
			plan, err := probe.Compile(spec)
			if err != nil {
				continue
			}

			// What this OS cannot send is New's to refuse (TestNewRefusesWhatThisOSCannotSend);
			// here every plan is tried on every OS.
			p, err := build(plan, "row#1")
			if err != nil {
				t.Fatalf(
					"%s: compiled plan %q did not build: %v",
					plan.Method(),
					plan.Identity(),
					err,
				)
			}

			checkSendable(t, plan, p)

			if closer, ok := p.(probe.Closer); ok {
				closer.Close()
			}
		}
	})
}

func checkSendable(t *testing.T, plan probe.Plan, p probe.Pinger) {
	t.Helper()

	switch built := p.(type) {
	case *subprocessPinger:
		checkArgv(t, plan, built)
	case *tcpPinger:
		if built.dest != plan.Destination() {
			t.Fatalf("tcp destination %v differs from plan %v", built.dest, plan.Destination())
		}
	case *routerOSPinger:
		checkRouterOSRequest(t, plan, built)
	default:
		t.Fatalf("%s built %T", plan.Method(), p)
	}
}

// checkArgv checks the command line of a relayed ping. Its operands are the words the
// commands take by position: the wrapper's last (the ssh host, or the namespace's or VRF's
// name), and the ping's destination, which JUNOS takes right after ping and the others
// last. Every other word is a command, a flag or a flag's argument.
func checkArgv(t *testing.T, plan probe.Plan, built *subprocessPinger) {
	t.Helper()

	args := built.buildArgs()
	for _, arg := range args {
		if strings.ContainsRune(arg, 0) {
			t.Fatalf("%s: argv value %q holds a NUL: %+v", plan.Method(), arg, plan.Params())
		}
	}

	var name string

	switch p := plan.Params().(type) {
	case probe.Netns:
		name = p.Name
	case probe.VRF:
		name = p.Name
	case probe.SSH:
		name = p.Host
	case probe.Direct, probe.TCP, probe.TLS, probe.QUIC, probe.Nexthop, probe.SNMP,
		probe.RouterOS:
		t.Fatalf("%s built a command", plan.Method())
	default:
		t.Fatalf("unknown parameters %T", p)
	}

	if got := args[len(built.wrapper)-1]; got != name {
		t.Fatalf("%s: argv %q takes %q where %q goes", plan.Method(), args, got, name)
	}

	dest := plan.Destination().String()
	at, word := len(args)-1, dest

	switch {
	case built.os == probe.OSJUNOS:
		at = len(built.wrapper) + 1
	case built.ssh:
		word = shellQuote(dest) // the relay's shell splits the command line again.
	default:
		// The local ping takes the destination as it is.
	}

	if args[at] != word {
		t.Fatalf("%s: argv %q takes %q where %q goes", plan.Method(), args, args[at], word)
	}

	for _, operand := range []string{name, dest} {
		if strings.HasPrefix(operand, "-") {
			t.Fatalf("%s: argv %q reads operand %q as an option", plan.Method(), args, operand)
		}
	}
}

// checkRouterOSRequest checks that a probe's request can be made and where it goes: the host
// its URL names, and the address it connects to, which has the zone. It does not resolve a
// host name.
func checkRouterOSRequest(t *testing.T, plan probe.Plan, built *routerOSPinger) {
	t.Helper()

	r, ok := plan.Params().(probe.RouterOS)
	if !ok {
		t.Fatalf("routeros pinger built from %T", plan.Params())
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, built.url, http.NoBody)
	if err != nil {
		t.Fatalf("relay %q: no request can be made of %q: %v", r.Host, built.url, err)
	}

	wantPort := r.Port.String()
	if r.HasDefaultPort() {
		wantPort = ""
	}

	host, _, _ := strings.Cut(r.Host, "%")
	if req.URL.Hostname() != host || req.URL.Port() != wantPort {
		t.Fatalf("relay %q port %s: URL %q names %q port %q", r.Host, r.Port, built.url,
			req.URL.Hostname(), req.URL.Port())
	}

	_, err = netip.ParseAddr(r.Host)
	if err != nil {
		return
	}

	dialed := refuseDials(built)

	built.Send(t.Context())

	if want := net.JoinHostPort(r.Host, r.Port.String()); *dialed != want {
		t.Fatalf("relay %q port %s: a probe dialed %q, want %q", r.Host, r.Port, *dialed, want)
	}
}
