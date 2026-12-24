package configfile

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/yuu61/deadman/internal/application/config"
)

// directives are the global display settings, by the keyword (lower-case) a line starts
// with. Such a line is never a target: a host named like a directive is not expected.
var directives = map[string]directive{
	"columns":         {value: readColumn, many: true},
	"scale":           {value: readScale},
	"precision":       {value: readPrecision},
	"split":           {value: readSplit},
	"glyph":           {value: readGlyph},
	"separator_blank": {value: readSeparatorBlank},
}

// directive is how the words after a keyword are read. Only their syntax is: whether a
// setting is usable — a scale within range, a known precision or glyph name, a positive
// split — is the frontend's call, since the frontend owns those vocabularies.
type directive struct {
	value func(word string) (config.Setting, error)
	many  bool // takes any number of values, each a setting of its own; else exactly one.
}

// reading is what a word of a directive line reads as: its setting, nil if it is none, and
// what is wrong with the syntax. A line with more values than its directive takes has both.
// Monitoring uses the setting and ignores the error, so a typo degrades to the default
// rather than aborting the parse; --check reports the error.
type reading struct {
	setting config.Setting
	err     error
}

// readDirective reads the words after keyword, or reports false when keyword starts no
// directive. Keywords are matched case-insensitively (like the column on/off values), so a
// capitalized "Scale 5" applies the setting instead of silently becoming a phantom target.
func readDirective(keyword string, args []string) ([]reading, bool) {
	keyword = strings.ToLower(keyword)

	d, ok := directives[keyword]
	if !ok {
		return nil, false
	}

	if len(args) == 0 {
		return []reading{{err: fmt.Errorf("%s needs a value", keyword)}}, true
	}

	if !d.many {
		setting, err := d.value(args[0])
		if len(args) > 1 {
			err = fmt.Errorf("%s expects exactly one value", keyword)
		}

		return []reading{{setting: setting, err: err}}, true
	}

	readings := make([]reading, len(args))
	for i, arg := range args {
		readings[i].setting, readings[i].err = d.value(arg)
	}

	return readings, true
}

func readScale(word string) (config.Setting, error) {
	number, err := strconv.ParseFloat(word, 64)
	if err != nil {
		return nil, fmt.Errorf("scale expects a number: %w", err)
	}

	return config.Scale(number), nil
}

func readSplit(word string) (config.Setting, error) {
	number, err := strconv.Atoi(word)
	if err != nil {
		return nil, fmt.Errorf("split expects an integer: %w", err)
	}

	return config.Split(number), nil
}

func readPrecision(word string) (config.Setting, error) { return config.Precision(word), nil }

func readGlyph(word string) (config.Setting, error) { return config.Glyph(word), nil }

func readSeparatorBlank(word string) (config.Setting, error) {
	wanted, err := parseBool(word)
	if err != nil {
		return nil, fmt.Errorf("separator_blank expects on|off: %w", err)
	}

	return config.SeparatorBlank(wanted), nil
}

// readColumn reads one "KEY=on|off" word of a "columns" line, its key upper-cased.
func readColumn(word string) (config.Setting, error) {
	key, value, ok := strings.Cut(word, "=")
	if !ok || key == "" {
		return nil, errors.New("columns expects KEY=on|off attributes")
	}

	visible, err := parseBool(value)
	if err != nil {
		return nil, fmt.Errorf("columns %s: %w", key, err)
	}

	return config.Column{Key: strings.ToUpper(key), Visible: visible}, nil
}

// applyReadings records the settings of a directive line in d, skipping the words that are
// none.
func applyReadings(d *config.Display, readings []reading) {
	for _, r := range readings {
		if r.setting != nil {
			applySetting(d, r.setting)
		}
	}
}

// applySetting records a setting in d as written. A later line of the same directive
// overrides it.
func applySetting(d *config.Display, setting config.Setting) {
	switch value := setting.(type) {
	case config.Scale:
		d.Scale = float64(value)
	case config.Split:
		d.Cols = int(value)
	case config.Precision:
		d.Precision = string(value)
	case config.Glyph:
		d.Glyph = string(value)
	case config.SeparatorBlank:
		d.SeparatorBlank = bool(value)
	case config.Column:
		d.Columns[value.Key] = value.Visible
	default:
		panic("unhandled display setting")
	}
}
