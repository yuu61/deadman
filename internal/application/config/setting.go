package config

// Setting is one explicitly written display setting, a directive's or an option's. One
// that is not written is not there. The frontend checks its own value ranges and
// vocabulary without parsing text.
//
//sumtype:decl
type Setting interface {
	// kind is the same value for the settings that replace one another (see Effective).
	kind() Setting
}

// Scale is a written RTT-bar scale in milliseconds.
type Scale float64

// Split is a written number of display columns.
type Split int

// Precision is a written statistics precision name.
type Precision string

// Glyph is a written result-bar glyph set name.
type Glyph string

// CompactHeader is a written choice between the header in one line and in full.
type CompactHeader bool

// Timeline is a written choice whether the result bars carry time marks.
type Timeline bool

// SeparatorBlank controls the automatic blank before non-leading separator rows.
type SeparatorBlank bool

// Column is a written column visibility setting. Each column has its own.
type Column struct {
	Key     string // upper-case.
	Visible bool
}

func (Scale) kind() Setting          { return Scale(0) }
func (Split) kind() Setting          { return Split(0) }
func (Precision) kind() Setting      { return Precision("") }
func (Glyph) kind() Setting          { return Glyph("") }
func (CompactHeader) kind() Setting  { return CompactHeader(false) }
func (Timeline) kind() Setting       { return Timeline(false) }
func (SeparatorBlank) kind() Setting { return SeparatorBlank(false) }
func (c Column) kind() Setting       { return Column{Key: c.Key} }

// Effective returns the settings in effect: the last of each kind, whether or not its value
// is usable, in the order of settings.
func Effective(settings []Setting) []Setting {
	last := make(map[Setting]int, len(settings))
	for i, setting := range settings {
		last[setting.kind()] = i
	}

	effective := make([]Setting, 0, len(last))

	for i, setting := range settings {
		if last[setting.kind()] == i {
			effective = append(effective, setting)
		}
	}

	return effective
}
