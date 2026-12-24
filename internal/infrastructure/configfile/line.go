package configfile

import (
	"regexp"
	"strings"
)

var reSeparator = regexp.MustCompile(`^-+$`)

// written is the kind of a physical line, its words still as text. Parse, Check and Format
// all tell the kinds apart by readLine, so none of them can read a line as another kind
// than the others do.
//
//sumtype:decl
type written interface{ written() }

type (
	// emptyLine is a line with nothing on it but whitespace or a comment.
	emptyLine struct{}
	// blankLine is a #blank marker.
	blankLine struct{}
	// columnBreakLine is a #pane marker with its description.
	columnBreakLine struct{ label string }
	// directiveLine is a display directive, its values read (see readDirective).
	directiveLine struct{ readings []reading }
	// separatorLine is a separator: its marker, then the words of its label.
	separatorLine struct{ fields []string }
	// targetLine is a target: its name, its address if written, then its attributes.
	targetLine struct{ fields []string }
)

func (emptyLine) written()       {}
func (blankLine) written()       {}
func (columnBreakLine) written() {}
func (directiveLine) written()   {}
func (separatorLine) written()   {}
func (targetLine) written()      {}

// readLine tells what kind of line raw is, and whether its double quotes are closed (see
// tokenize).
func readLine(raw string) (written, bool) {
	if isBlankMarker(raw) {
		return blankLine{}, true
	}

	if label, ok := columnBreakLabel(raw); ok {
		return columnBreakLine{label: label}, true
	}

	line := stripComment(strings.ReplaceAll(raw, "\t", " "))

	fields, terminated := tokenize(line)
	if len(fields) == 0 {
		return emptyLine{}, terminated
	}

	if startsQuoted(line) {
		return targetLine{fields: fields}, terminated
	}

	if readings, ok := readDirective(fields[0], fields[1:]); ok {
		return directiveLine{readings: readings}, terminated
	}

	if reSeparator.MatchString(fields[0]) {
		return separatorLine{fields: fields}, terminated
	}

	return targetLine{fields: fields}, terminated
}

// startsQuoted reports whether the first word of line opens with a double quote. That makes
// it a target's name whatever it spells, so a host can be named like a directive or a
// separator. A quote further into the word does not.
func startsQuoted(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), `"`)
}
