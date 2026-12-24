package configfile

import (
	"errors"
	"io"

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
		for _, problem := range checkLine(raw, checkSetting) {
			diagnostics = append(diagnostics, Diagnostic{Line: number, Problem: problem.Error()})
		}
	})

	return diagnostics, err
}

func checkLine(raw string, checkSetting func(config.Setting) error) []error {
	line, terminated := readLine(raw)
	if !terminated {
		return []error{errors.New(openQuoteProblem)}
	}

	switch l := line.(type) {
	case directiveLine:
		return checkReadings(l.readings, checkSetting)
	case targetLine:
		return checkTarget(l.fields)
	case emptyLine, blankLine, columnBreakLine, separatorLine:
		return nil // Nothing in these can be wrong.
	default:
		panic("unhandled config line")
	}
}

// checkTarget reports what is wrong with the target line of fields, nil if nothing is.
func checkTarget(fields []string) []error {
	switch line := parseTarget(fields).(type) {
	case config.Target:
		_, err := probe.Compile(line.ProbeSpec())
		if err != nil {
			return []error{err}
		}

		return nil
	case config.Malformed:
		return []error{errors.New(line.Problem)}
	case config.Blank, config.Separator, config.ColumnBreak:
		return nil // Unreachable: a target line is never a static display line.
	default:
		panic("unhandled config line")
	}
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
