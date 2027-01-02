package probe

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

// A deadline within the ping's own wait for a reply would report a silent target as a relay
// timeout every round, whichever ping the relay runs.
func TestTimeoutMustOutlastThePing(t *testing.T) {
	for _, os := range []OS{OSLinux, OSDarwin, OSFreeBSD, OSJUNOS} {
		for _, addr := range []string{"192.0.2.1", "2001:db8::1"} {
			for _, c := range []struct {
				timeout time.Duration
				ok      bool
			}{
				{-time.Second, false},
				{0, false},
				{500 * time.Millisecond, false},
				{RelayPingWait, false},
				{RelayPingWait + time.Nanosecond, true},
				{30 * time.Second, true},
			} {
				_, err := Compile(Spec{Addr: addr, Params: SSH{
					Host: "r", OS: os, Timeout: TimeoutAfter(c.timeout),
				}})
				if (err == nil) != c.ok {
					t.Errorf(
						"%s %s timeout=%s: error %v, want ok = %v",
						os,
						addr,
						c.timeout,
						err,
						c.ok,
					)
				}
			}
		}
	}
}

// The refusal names the default, which is the deadline that fits the relay's own ping:
// Darwin's ping6 waits far longer than the others.
func TestRefusedTimeoutNamesTheDefault(t *testing.T) {
	for _, c := range []struct {
		os   OS
		addr string
		want string
	}{
		{OSLinux, "192.0.2.1", "(default 5s)"},
		{OSDarwin, "192.0.2.1", "(default 5s)"},
		{OSDarwin, "2001:db8::1", "(default 15s)"},
	} {
		_, err := Compile(Spec{Addr: c.addr, Params: SSH{
			Host: "r", OS: c.os, Timeout: TimeoutAfter(time.Second),
		}})
		if err == nil || !strings.HasSuffix(err.Error(), c.want) {
			t.Errorf("%s %s: error %v, want one ending in %s", c.os, c.addr, err, c.want)
		}
	}
}

// waitingMethods are the methods whose timeout= is the wait for the target's answer, given
// timeout.
func waitingMethods(timeout Timeout) []Params {
	return []Params{
		Direct{Timeout: timeout},
		Nexthop{Gateway: netip.MustParseAddr("192.0.2.254"), Timeout: timeout},
		TCP{Port: PortNumber(443), Timeout: timeout},
		TLS{Timeout: timeout},
		QUIC{Timeout: timeout},
	}
}

// An echo waits as long as ping does, and a connection or a handshake longer.
func TestDefaultWaits(t *testing.T) {
	for i, want := range []time.Duration{
		time.Second, time.Second, 5 * time.Second, 5 * time.Second, 5 * time.Second,
	} {
		omitted := Spec{Addr: "192.0.2.1", Params: waitingMethods(Timeout{})[i]}
		explicit := Spec{Addr: "192.0.2.1", Params: waitingMethods(TimeoutAfter(want))[i]}

		if got := mustCompile(t, omitted); got != mustCompile(t, explicit) {
			t.Errorf("%s: compiled %+v, want a wait of %s", got.Method(), got.Params(), want)
		}
	}
}

// A wait too short for an answer, or one written in milliseconds, is refused before it makes
// every round a loss or stalls the rounds.
func TestWaitBounds(t *testing.T) {
	for _, c := range []struct {
		timeout time.Duration
		ok      bool
	}{
		{-time.Second, false},
		{0, false},
		{10*time.Millisecond - time.Nanosecond, false},
		{10 * time.Millisecond, true},
		{3 * time.Second, true},
		{time.Minute, true},
		{time.Minute + time.Nanosecond, false},
		{1000 * time.Second, false},
	} {
		for _, params := range waitingMethods(TimeoutAfter(c.timeout)) {
			_, err := Compile(Spec{Addr: "192.0.2.1", Params: params})
			if (err == nil) != c.ok {
				t.Errorf(
					"%s timeout=%s: error %v, want ok = %v",
					params.method(),
					c.timeout,
					err,
					c.ok,
				)
			}

			if err != nil && !strings.Contains(err.Error(), "want 10ms to 1m0s (default ") {
				t.Errorf("%s: error %q does not name the bounds", params.method(), err)
			}
		}
	}
}

// A deadline does not change which path is monitored, so tuning it keeps the row's history
// and log file.
func TestTimeoutDoesNotChangeIdentity(t *testing.T) {
	methods := func(timeout Timeout) []Params {
		return append(
			waitingMethods(timeout),
			SSH{Host: "r", OS: OSLinux, Timeout: timeout},
			SSH{Host: "r", OS: OSJUNOS, Timeout: timeout},
		)
	}

	explicit := methods(TimeoutAfter(3 * time.Second))
	for i, omitted := range methods(Timeout{}) {
		left := mustCompile(t, Spec{Addr: "192.0.2.1", Params: omitted})

		right := mustCompile(t, Spec{Addr: "192.0.2.1", Params: explicit[i]})
		if left.Identity() != right.Identity() {
			t.Errorf("timeout changed identity: %q vs %q", left.Identity(), right.Identity())
		}
	}
}
