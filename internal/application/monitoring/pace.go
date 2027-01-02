package monitoring

import (
	"fmt"
	"time"
)

// Pace is how a session's rounds run.
type Pace struct {
	Async    bool          // every target at once in each round, rather than one after another.
	Interval time.Duration // between two rounds (see IntervalOf).
}

// The interval between two rounds: a parallel round starts that long after the one before it
// started, and a sequential one that long after the one before it ended. A shorter one than
// MinInterval would load the targets and the relays as no monitoring should, and one longer
// than MaxInterval is a mistaken unit rather than a wish.
const (
	DefaultInterval = time.Second
	MinInterval     = 100 * time.Millisecond
	MaxInterval     = time.Hour
)

// IntervalOf is the interval of that many seconds, or an error when it is out of range.
func IntervalOf(seconds float64) (time.Duration, error) {
	if seconds >= MinInterval.Seconds() && seconds <= MaxInterval.Seconds() {
		return time.Duration(seconds * float64(time.Second)), nil
	}

	return 0, fmt.Errorf(
		"must be from %g to %g seconds", MinInterval.Seconds(), MaxInterval.Seconds(),
	)
}
