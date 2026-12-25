package config

import "github.com/yuu61/deadman/internal/domain/probe"

// Line is one line of the target list, in config order: a blank, a separator, a column
// boundary, a target line that describes a probe, or one that describes none. Each kind
// carries only what it has.
//
//sumtype:decl
type Line interface{ line() }

// Blank is an explicitly requested empty display row.
type Blank struct{}

// ColumnBreak marks a split position, with an optional description shown as text.
type ColumnBreak struct {
	Label string
}

// Separator is a visual separator row with an optional label.
type Separator struct {
	Label string
}

// Target is a target line and the probe its attributes describe: the parameters of the
// method probe= names, whose type is the method (direct without probe=). Params is never
// nil.
type Target struct {
	Name   string
	Addr   string
	Params probe.Params
}

// Malformed is a target line that describes no probe: a double quote left open, an
// attribute where the address goes, a bare word after the address, an unknown probe=, an
// attribute its method does not take, a repeated or empty attribute, a value of the wrong
// syntax. Problem says which.
type Malformed struct {
	Name    string
	Addr    string
	Problem string
}

// ProbeSpec maps the target to the probe.Spec that probe.Compile turns into the plan the
// row is built, warned about and labeled by.
func (t Target) ProbeSpec() probe.Spec {
	return probe.Spec{Addr: t.Addr, Params: t.Params}
}

func (Blank) line()       {}
func (ColumnBreak) line() {}
func (Separator) line()   {}
func (Target) line()      {}
func (Malformed) line()   {}
