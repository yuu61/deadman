package configfile

import (
	"errors"
	"io"
	"strings"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/domain/probe"
)

// Diagnostic describes a configuration problem at a physical, one-based line number.
type Diagnostic struct {
	Line    int
	Problem string
}

// Check reports all invalid lines, including constructs that monitoring tolerates.
// It uses the normal parser and probe.Compile, without creating probes or performing
// network I/O. checkSetting must validate the frontend's display vocabulary and ranges.
func Check(r io.Reader, checkSetting func(config.Setting) error) ([]Diagnostic, error) {
	var diagnostics []Diagnostic

	err := scanLines(r, func(number int, raw string) {
		if _, split := columnBreakLabel(raw); split {
			return
		}

		if isBlankMarker(raw) {
			return
		}

		line := stripComment(strings.ReplaceAll(raw, "\t", " "))
		for _, problem := range checkLine(line, checkSetting) {
			diagnostics = append(diagnostics, Diagnostic{Line: number, Problem: problem.Error()})
		}
	})

	return diagnostics, err
}

func checkLine(line string, checkSetting func(config.Setting) error) []error {
	fields, terminated := tokenize(line)
	if !terminated {
		return []error{errors.New("unterminated double quote")}
	}

	if len(fields) == 0 {
		return nil
	}

	if readings, ok := readDirective(fields[0], fields[1:]); ok {
		return checkReadings(readings, checkSetting)
	}

	return checkTarget(fields)
}

func checkTarget(fields []string) []error {
	line, note := parseTarget(fields)

	var problems []error
	if len(note.Dropped) > 0 {
		problems = append(
			problems,
			errors.New("unexpected bare words after address; expected key=value attributes"),
		)
	}

	switch value := line.(type) {
	case config.Target:
		_, err := probe.Compile(value.ProbeSpec())
		if err != nil {
			problems = append(problems, err)
		}
	case config.Malformed:
		problems = append(problems, errors.New(value.Problem))
	case config.Blank, config.Separator, config.ColumnBreak:
		// Static display lines have no probe parameters to validate.
	default:
		panic("unhandled config line")
	}

	return problems
}

// checkReadings reports the readings of a directive line that are wrong: by their syntax,
// or else by their value.
func checkReadings(readings []reading, checkSetting func(config.Setting) error) []error {
	var problems []error

	for _, r := range readings {
		err := r.err
		if err == nil {
			err = checkSetting(r.setting)
		}

		if err != nil {
			problems = append(problems, err)
		}
	}

	return problems
}
