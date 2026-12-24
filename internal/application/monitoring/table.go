package monitoring

import (
	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
)

// Line is one detached table line in config order. A monitored line includes its
// snapshot and plan, so the frontend never joins two independently indexed slices.
//
//sumtype:decl
type Line interface{ line() }

// Blank is an empty display line, never monitored or logged.
type Blank struct{}

// ColumnBreak marks a split position and an optional description, never monitored or logged.
type ColumnBreak struct {
	Label string
}

// Separator is a visual separator line with an optional label.
type Separator struct {
	Label string
}

// Monitored is a monitored row: a detached snapshot of its target, and the Plan it is
// probed by. Changing it never changes the session.
type Monitored struct {
	Target monitor.Snapshot
	Plan   probe.Plan
}

// Rejected is a row that could not be built. It is never probed, recorded or logged, so
// it has no statistics; Reason is why, as its build error says it: the one text a frontend
// shows that comes from a lower layer, since it names what the config got wrong
// (probe.Compile's and each adapter's own checks).
type Rejected struct {
	Name, Addr, Reason string
}

func (Blank) line()       {}
func (ColumnBreak) line() {}
func (Separator) line()   {}
func (Monitored) line()   {}
func (Rejected) line()    {}
