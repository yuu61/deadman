package probe

import (
	"fmt"
	"time"
)

// RelayPingWait is how long the ping a relay runs waits for its reply, which the adapter
// passes to it. Darwin's ping6 takes no such option and waits longer.
const RelayPingWait = time.Second

// Timeout is timeout=, how long a probe may take before it is given up; omitted, it is the
// method's default. What it covers is the method's: for one this host sends itself, the wait
// for the target's answer, which the name lookup before it takes no time from; for SSH, the
// whole command, login included, which is distinct from its ping's own wait.
type Timeout struct {
	duration time.Duration
	set      bool
}

// TimeoutAfter is an explicitly configured timeout.
func TimeoutAfter(d time.Duration) Timeout { return Timeout{duration: d, set: true} }

// Duration returns the timeout. A compiled plan always carries a resolved one.
func (t Timeout) Duration() time.Duration { return t.duration }

func (t Timeout) or(def time.Duration) Timeout {
	if t.set {
		return t
	}

	return TimeoutAfter(def)
}

// The default waits for the answer to a probe this host sends itself: an echo's reply, as
// ping waits for it, and a connection or a handshake.
const (
	echoWait      = time.Second
	handshakeWait = 5 * time.Second
)

// The bounds of that wait. Below the lower one no target but the nearest could answer, and
// every round would be loss. The upper one is past any round trip, and refuses a wait
// written in milliseconds.
const (
	minWait = 10 * time.Millisecond
	maxWait = time.Minute
)

// resolveWait fills in the wait for the answer to a probe this host sends itself.
func (t Timeout) resolveWait(def time.Duration) (Timeout, error) {
	t = t.or(def)

	if t.duration < minWait || t.duration > maxWait {
		return Timeout{}, fmt.Errorf(
			"invalid timeout %s: want %s to %s (default %s)",
			t.duration, minWait, maxWait, def,
		)
	}

	return t, nil
}

// resolveDeadline fills in the deadline of a whole SSH command.
func (t Timeout) resolveDeadline(def time.Duration) (Timeout, error) {
	t = t.or(def)

	// A deadline within the ping's own wait always ends the probe before the ping can report
	// a silent target, turning its loss into a relay timeout. The SSH login takes its share
	// too, but how long that is, only the relay knows.
	if t.duration <= RelayPingWait {
		return Timeout{}, fmt.Errorf(
			"invalid timeout %s: want more than %s, enough for the SSH login and the ping (default %s)",
			t.duration,
			RelayPingWait,
			def,
		)
	}

	return t, nil
}

// DefaultTimeout is the overall SSH deadline, including login and ping startup.
func (s SSH) DefaultTimeout() time.Duration {
	if s.OS == OSDarwin && s.Family == FamilyIPv6 {
		return darwinIPv6Timeout
	}

	return sshTimeout
}

const (
	// Darwin ping6 waits about 10 seconds for an unanswered echo, with no wait flag.
	// Allow its summary to arrive so target loss is not mistaken for a relay timeout.
	darwinIPv6Timeout = 15 * time.Second
	sshTimeout        = 5 * time.Second
)
