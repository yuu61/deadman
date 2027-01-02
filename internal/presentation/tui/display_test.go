package tui

import (
	"maps"
	"math"
	"testing"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// blocks stands in for a terminal that renders the block elements.
func blocks() bool { return true }

// Every value a setting can be written with either changes the preference it names, or is
// refused by --check and leaves the default. hidden is the one column a preference lacks.
func TestDisplaySettings(t *testing.T) {
	type prefs struct {
		scale     float64
		cols      int
		precision string
		bar       resultbar.Bar
		compact   bool
		timeline  bool
		hidden    string
	}

	defaults := prefs{
		scale:     resultbar.DefaultScale,
		cols:      1,
		precision: "ms",
		bar:       resultbar.BarBlock,
	}
	with := func(change func(p *prefs)) *prefs {
		p := defaults
		change(&p)

		return &p
	}
	scale := func(v float64) *prefs { return with(func(p *prefs) { p.scale = v }) }
	precision := func(v string) *prefs { return with(func(p *prefs) { p.precision = v }) }
	bar := func(v resultbar.Bar) *prefs { return with(func(p *prefs) { p.bar = v }) }

	for _, c := range []struct {
		setting config.Setting
		want    *prefs // nil: refused.
	}{
		{config.Scale(7), scale(7)},
		{config.Scale(resultbar.MinScale), scale(resultbar.MinScale)},
		{config.Scale(resultbar.MaxScale), scale(resultbar.MaxScale)},
		{config.Scale(0), nil},
		{config.Scale(-1), nil},
		{config.Scale(math.NaN()), nil},
		{config.Scale(math.Inf(1)), nil},
		{config.Scale(resultbar.MinScale / 2), nil},
		{config.Scale(resultbar.MaxScale * 2), nil},
		{config.Split(1), &defaults},
		{config.Split(100), with(func(p *prefs) { p.cols = 100 })},
		{config.Split(0), nil},
		{config.Split(-1), nil},
		{config.Precision("ms"), &defaults},
		{config.Precision("MS.3"), precision("ms.3")},
		{config.Precision(""), nil},
		{config.Precision("ms.4"), nil},
		{config.Glyph("auto"), &defaults},
		{config.Glyph("AUTO"), &defaults},
		{config.Glyph("block"), &defaults},
		{config.Glyph("ASCII"), bar(resultbar.BarASCII)},
		{config.Glyph("digit"), bar(resultbar.BarDigit)},
		{config.Glyph(""), nil},
		{config.Glyph("digits"), nil},
		{config.CompactHeader(true), with(func(p *prefs) { p.compact = true })},
		{config.CompactHeader(false), &defaults},
		{config.Timeline(true), with(func(p *prefs) { p.timeline = true })},
		{config.Timeline(false), &defaults},
		{config.Column{Key: "HOSTNAME"}, with(func(p *prefs) { p.hidden = "HOSTNAME" })},
		{config.Column{Key: "MIN"}, with(func(p *prefs) { p.hidden = "MIN" })},
		{config.Column{Key: "MIN", Visible: true}, &defaults},
		{config.Column{Key: "RESULT"}, nil},
		{config.Column{Key: "UNKNOWN"}, nil},
		{config.SeparatorBlank(true), &defaults}, // it is monitoring's.
		{config.SeparatorBlank(false), &defaults},
	} {
		err := CheckSetting(c.setting)
		if refused := err != nil; refused != (c.want == nil) {
			t.Errorf("CheckSetting(%#v) = %v", c.setting, err)
		}

		want := c.want
		if want == nil {
			want = &defaults
		}

		resolved := resolveDisplay([]config.Setting{c.setting}, nil, blocks)
		got := prefs{
			scale: resolved.scale, cols: resolved.cols, bar: resolved.bar,
			precision: resolved.precMode().Label, compact: resolved.compact,
			timeline: resolved.timeline,
		}

		for key, visible := range resolved.visible {
			if !visible {
				got.hidden += key
			}
		}

		if got != *want {
			t.Errorf("%#v resolves to %+v, want %+v", c.setting, got, *want)
		}
	}
}

// What --check says names what the value should have been. The bounds read as plain decimals.
func TestCheckSettingNamesTheChoices(t *testing.T) {
	for setting, want := range map[config.Setting]string{
		config.Scale(0):        "scale must be between 0.0001 and 1000000 ms",
		config.Glyph("digits"): `unknown glyph set "digits" (want one of: auto, block, ascii, digit)`,
	} {
		err := CheckSetting(setting)
		if err == nil || err.Error() != want {
			t.Errorf("CheckSetting(%#v) = %v, want %s", setting, err, want)
		}
	}
}

// An option wins over a directive, and the last of either over the ones before it. One that
// wins but is not usable leaves the default: it does not bring the one it replaced back.
func TestResolveDisplayTakesTheLast(t *testing.T) {
	for name, c := range map[string]struct {
		directives, options []config.Setting
		want                float64
	}{
		"option over directive": {
			[]config.Setting{config.Scale(5)}, []config.Setting{config.Scale(20)}, 20,
		},
		"option over unusable directive": {
			[]config.Setting{config.Scale(-3)}, []config.Setting{config.Scale(20)}, 20,
		},
		"last option": {
			[]config.Setting{config.Scale(5)}, []config.Setting{config.Scale(20), config.Scale(0.5)}, 0.5,
		},
		"another option": {
			[]config.Setting{config.Scale(5)}, []config.Setting{config.Split(3)}, 5,
		},
		"last directive": {[]config.Setting{config.Scale(5), config.Scale(7)}, nil, 7},
		"unusable last directive": {
			[]config.Setting{config.Scale(5), config.Scale(0)}, nil, resultbar.DefaultScale,
		},
	} {
		if got := resolveDisplay(c.directives, c.options, blocks).scale; got != c.want {
			t.Errorf("%s: scale = %g, want %g", name, got, c.want)
		}
	}
}

// The terminal is asked only when it decides the glyph set: it is the real one, so a spurious
// call would make an explicit choice depend on the environment.
func TestResolveDisplayGlyph(t *testing.T) {
	glyph := func(names ...config.Glyph) []config.Setting {
		settings := make([]config.Setting, len(names))
		for i, name := range names {
			settings[i] = name
		}

		return settings
	}

	for name, c := range map[string]struct {
		directives, options []config.Setting
		blockOK             bool
		wantAsked           bool
		want                resultbar.Bar
	}{
		"named option over auto":          {glyph("auto"), glyph("digit"), true, false, resultbar.BarDigit},
		"named directive":                 {glyph("digit"), nil, false, false, resultbar.BarDigit},
		"auto over named, not renderable": {glyph("digit"), glyph("auto"), false, true, resultbar.BarASCII},
		"auto, renderable":                {glyph("auto"), nil, true, true, resultbar.BarBlock},
		"unknown over named":              {glyph("digit", "bogus"), nil, false, true, resultbar.BarASCII},
		"unset, renderable":               {nil, nil, true, true, resultbar.BarBlock},
		"unset, not renderable":           {nil, nil, false, true, resultbar.BarASCII},
	} {
		t.Run(name, func(t *testing.T) {
			asked := false
			got := resolveDisplay(c.directives, c.options, func() bool {
				asked = true

				return c.blockOK
			}).bar

			if got != c.want || asked != c.wantAsked {
				t.Errorf("glyph set %v, asked = %v; want %v, %v", got, asked, c.want, c.wantAsked)
			}
		})
	}

	if got := resolveDisplay(nil, nil, nil).bar; got != resultbar.BarBlock {
		t.Errorf("auto without a terminal probe = %v, want block", got)
	}
}

// What a reload compares is the columns the file sets to some effect, as written: a shown one
// counts, a column that does not exist does not.
func TestDisplayOfColumns(t *testing.T) {
	got := displayOf([]config.Setting{
		config.Column{Key: "MIN"},
		config.Column{Key: "MAX", Visible: true},
		config.Column{Key: "JITTER"},
		config.Column{Key: "MIN", Visible: true},
	}).columns
	if want := map[string]bool{"MIN": true, "MAX": true}; !maps.Equal(got, want) {
		t.Errorf("columns = %v, want %v", got, want)
	}
}
