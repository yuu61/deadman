package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// GlyphAuto is the -g / "glyph" value that lets the terminal decide the RESULT-bar glyph
// set: the block elements where they can render, else ASCII.
const GlyphAuto = "auto"

// GlyphChoices lists every -g / "glyph" value for usage and error text: auto first, then
// the glyph sets of resultbar, so the list cannot drift from resultbar.ParseBar.
func GlyphChoices() string {
	return strings.Join(append([]string{GlyphAuto}, resultbar.BarNames()...), ", ")
}

// CheckSetting reports why monitoring would not use setting, a directive's or an option's.
// It does not query the terminal.
func CheckSetting(setting config.Setting) error {
	_, err := accept(setting)

	return err
}

// display is the preferences as the display settings make them, before the terminal is
// asked anything.
type display struct {
	viewPrefs // visible is not filled in yet.

	columns map[string]bool // the columns set, by key; the others are shown.
	autoBar bool            // the terminal decides the glyph set.
}

// displayOf applies the settings in effect to the defaults. One that is not usable leaves
// the default, not an earlier setting: monitoring goes on, and --check reports it.
func displayOf(settings []config.Setting) display {
	d := display{
		scale:   resultbar.DefaultScale,
		cols:    1,
		columns: map[string]bool{},
		autoBar: true,
	}

	for _, setting := range config.Effective(settings) {
		apply, err := accept(setting)
		if err == nil {
			apply(&d)
		}
	}

	return d
}

// change is what a usable setting does to the preferences.
type change func(*display)

// accept is the one place that decides whether a setting's value is usable, against the
// vocabularies this layer owns: it returns what the setting changes, or why it cannot.
func accept(setting config.Setting) (change, error) {
	switch value := setting.(type) {
	case config.Scale:
		return acceptScale(float64(value))
	case config.Split:
		return acceptSplit(int(value))
	case config.Precision:
		return acceptPrecision(string(value))
	case config.Glyph:
		return acceptGlyph(string(value))
	case config.CompactHeader:
		return func(d *display) { d.compact = bool(value) }, nil
	case config.Timeline:
		return func(d *display) { d.timeline = bool(value) }, nil
	case config.SeparatorBlank:
		// Both values are valid; monitoring builds the blank rows.
		return func(*display) {}, nil
	case config.Column:
		return acceptColumn(value)
	default:
		panic("unhandled display setting")
	}
}

func acceptScale(scale float64) (change, error) {
	if !resultbar.ValidScale(scale) {
		// Plain decimals: %g would write the upper bound as 1e+06.
		return nil, fmt.Errorf(
			"scale must be between %s and %s ms",
			strconv.FormatFloat(resultbar.MinScale, 'f', -1, 64),
			strconv.FormatFloat(resultbar.MaxScale, 'f', -1, 64),
		)
	}

	return func(d *display) { d.scale = scale }, nil
}

func acceptSplit(cols int) (change, error) {
	if cols <= 0 {
		return nil, fmt.Errorf("split must be a positive integer, got %d", cols)
	}

	return func(d *display) { d.cols = cols }, nil
}

func acceptColumn(column config.Column) (change, error) {
	if _, ok := visibility(nil)[column.Key]; !ok {
		return nil, fmt.Errorf("unknown or non-configurable column %q", column.Key)
	}

	return func(d *display) { d.columns[column.Key] = column.Visible }, nil
}

func acceptPrecision(label string) (change, error) {
	i := slices.IndexFunc(precisionModes, func(mode precisionMode) bool {
		return strings.EqualFold(mode.Label, label)
	})
	if i < 0 {
		return nil, fmt.Errorf("unknown precision %q", label)
	}

	return func(d *display) { d.precIdx = i }, nil
}

func acceptGlyph(name string) (change, error) {
	if strings.EqualFold(name, GlyphAuto) {
		return func(d *display) { d.autoBar = true }, nil
	}

	bar, ok := resultbar.ParseBar(name)
	if !ok {
		return nil, fmt.Errorf("unknown glyph set %q (want one of: %s)", name, GlyphChoices())
	}

	return func(d *display) { d.bar, d.autoBar = bar, false }, nil
}

// resolveDisplay is the preferences the display settings of the config's directives and of
// the command line start with. An option wins over a directive, as one written after it.
//
// blockOK tells whether the terminal renders the block elements. It is asked only when the
// glyph set is auto, keeping the terminal probe off an explicit choice; where it says no,
// auto falls back to ASCII, which keeps the same levels and thresholds, so -s/scale means
// the same either way. A nil blockOK counts as renderable, as an unknown terminal does.
func resolveDisplay(directives, options []config.Setting, blockOK func() bool) viewPrefs {
	d := displayOf(slices.Concat(directives, options))

	prefs := d.viewPrefs
	prefs.visible = visibility(d.columns)

	if d.autoBar {
		prefs.bar = resultbar.BarASCII
		if blockOK == nil || blockOK() {
			prefs.bar = resultbar.BarBlock
		}
	}

	return prefs
}
