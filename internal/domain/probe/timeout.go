package probe

import (
	"fmt"
	"time"
)

// RelayPingWait is how long the ping a relay runs waits for its reply, which the adapter
// passes to it. Darwin's ping6 takes no such option and waits longer.
const RelayPingWait = time.Second

// Timeout is an optional overall SSH probe deadline, distinct from its ping wait.
type Timeout struct {
	duration time.Duration
	set      bool
}

// TimeoutAfter is an explicitly configured deadline.
func TimeoutAfter(d time.Duration) Timeout { return Timeout{duration: d, set: true} }

// Duration returns the deadline. A compiled plan always carries a resolved timeout.
func (t Timeout) Duration() time.Duration { return t.duration }

func (t Timeout) normalize(def time.Duration) (Timeout, error) {
	d := def
	if t.set {
		d = t.duration
	}

	// A deadline within the ping's own wait always ends the probe before the ping can report
	// a silent target, turning its loss into a relay timeout. The SSH login takes its share
	// too, but how long that is, only the relay knows.
	if d <= RelayPingWait {
		return Timeout{}, fmt.Errorf(
			"invalid timeout %s: want more than %s, enough for the SSH login and the ping (default %s)",
			d,
			RelayPingWait,
			def,
		)
	}

	return TimeoutAfter(d), nil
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
