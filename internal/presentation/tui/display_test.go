package tui

import (
	"math"
	"strings"
	"testing"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// resolved is the preferences given options and directives resolve to where the terminal
// draws the block elements.
func resolved(given []config.Setting, d config.Display) viewPrefs {
	return resolveDisplay(given, d, func() bool { return true })
}

// A given -s wins over the "scale" directive, which wins over the default. The directive
// arrives as written (the parser checks only that it is a number), so an unusable one is
// dropped here rather than flattening every bar.
func TestResolveDisplayScale(t *testing.T) {
	cases := []struct {
		name  string
		given []config.Setting
		cfg   float64
		want  float64
	}{
		{"given wins over config", []config.Setting{config.Scale(20)}, 5, 20},
		{"given wins over an unusable config", []config.Setting{config.Scale(20)}, -3, 20},
		{"the last given wins", []config.Setting{config.Scale(20), config.Scale(0.5)}, 5, 0.5},
		{"config used when none is given", nil, 5, 5},
		{"another option does not touch it", []config.Setting{config.Split(3)}, 5, 5},
		{"negative config falls back to default", nil, -3, resultbar.DefaultScale},
		{"out-of-range config falls back to default", nil, 1e300, resultbar.DefaultScale},
		{"non-finite config falls back to default", nil, math.Inf(1), resultbar.DefaultScale},
		{"nan config falls back to default", nil, math.NaN(), resultbar.DefaultScale},
		{"default when neither is set", nil, 0, resultbar.DefaultScale},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolved(c.given, config.Display{Scale: c.cfg}).scale; got != c.want {
				t.Errorf("scale = %g, want %g", got, c.want)
			}
		})
	}
}

func TestResolveDisplayCols(t *testing.T) {
	cases := []struct {
		name  string
		given []config.Setting
		cfg   int
		want  int
	}{
		{"given wins over config", []config.Setting{config.Split(3)}, 2, 3},
		{"config used when none is given", nil, 2, 2},
		{"non-positive config falls back to one column", nil, -2, 1},
		{"one column when neither is set", nil, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolved(c.given, config.Display{Cols: c.cfg}).cols; got != c.want {
				t.Errorf("cols = %d, want %d", got, c.want)
			}
		})
	}
}

// TestResolveDisplayGlyph pins the precedence (explicit CLI -g > config "glyph" > auto) and the
// auto policy (block where the terminal can render it, else ascii). The probe must not
// run when a set is named explicitly: it inspects the real terminal, so a spurious call
// would make an explicit choice environment-dependent.
func TestResolveDisplayGlyph(t *testing.T) {
	given := func(name string) []config.Setting { return []config.Setting{config.Glyph(name)} }

	cases := []struct {
		name      string
		given     []config.Setting
		cfg       string
		blockOK   bool
		wantProbe bool
		want      resultbar.Bar
	}{
		{"given wins over config", given("digit"), "ascii", true, false, resultbar.BarDigit},
		{"given case-folds", given("DIGIT"), "", true, false, resultbar.BarDigit},
		{"config used when none is given", nil, "digit", true, false, resultbar.BarDigit},
		{
			"given auto overrides config set",
			given("auto"),
			"digit",
			false,
			true,
			resultbar.BarASCII,
		},
		{"config auto probes", nil, "auto", true, true, resultbar.BarBlock},
		{"unknown config falls to auto", nil, "bogus", false, true, resultbar.BarASCII},
		{"unset probes: renderable", nil, "", true, true, resultbar.BarBlock},
		{"unset probes: not renderable", nil, "", false, true, resultbar.BarASCII},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			probed := false
			got := resolveDisplay(c.given, config.Display{Glyph: c.cfg}, func() bool {
				probed = true

				return c.blockOK
			}).bar

			if got != c.want {
				t.Errorf("glyph set %v over %q with blockOK=%v = %v, want %v",
					c.given, c.cfg, c.blockOK, got, c.want)
			}

			if probed != c.wantProbe {
				t.Errorf("probe called = %v, want %v", probed, c.wantProbe)
			}
		})
	}

	if got := resolveGlyph("", nil); got != resultbar.BarBlock {
		t.Errorf("auto without a terminal probe = %v, want block", got)
	}
}

// The glyph vocabulary the CLI validates -g against is auto plus resultbar's sets.
func TestGlyphChoices(t *testing.T) {
	if got := GlyphChoices(); got != "auto, block, ascii, digit" {
		t.Errorf("GlyphChoices = %q", got)
	}

	for _, s := range []string{"auto", "AUTO", "block", "Digit"} {
		err := checkGlyph(s)
		if err != nil {
			t.Errorf("checkGlyph(%q) = %v, want nil", s, err)
		}
	}

	for _, s := range []string{"", "digits"} {
		err := checkGlyph(s)
		if err == nil || !strings.Contains(err.Error(), GlyphChoices()) {
			t.Errorf("checkGlyph(%q) = %v, want an error naming the choices", s, err)
		}
	}
}

// Every directive value is matched case-insensitively, the precision label included.
func TestPrecisionLabelIgnoresCase(t *testing.T) {
	if precisionModes[precisionIndex("MS.2")].Label != "ms.2" {
		t.Error("precision MS.2 fell back to the default")
	}
}

// Every directive is validated against this layer's vocabulary: an unknown precision
// label or a glyph name falls back, like an unusable number.
func TestResolveDisplayDirectives(t *testing.T) {
	d := resolveDisplay(nil, config.Display{
		Scale: 5, Precision: "ms.2", Glyph: "ascii", Cols: 2,
		Columns: map[string]bool{"MIN": false},
	}, nil)
	if d.scale != 5 || precisionModes[d.precIdx].Label != "ms.2" || d.bar != resultbar.BarASCII ||
		d.cols != 2 || d.visible["MIN"] || !d.visible["MAX"] {
		t.Errorf("resolved = %+v, want the directives applied", d)
	}

	d = resolveDisplay(nil, config.Display{Precision: "ms.9"}, nil)
	if d.precIdx != 0 {
		t.Errorf("an unknown precision label resolved to mode %d, want ms", d.precIdx)
	}
}

// The settings given leave the config's own directives as written: a reload compares them
// with the file's next ones.
func TestResolveDisplayKeepsTheDirectives(t *testing.T) {
	d := config.Display{Columns: map[string]bool{"MIN": false}}

	prefs := resolved([]config.Setting{config.Column{Key: "MAX"}, config.Scale(7)}, d)
	if prefs.visible["MIN"] || prefs.visible["MAX"] || prefs.scale != 7 {
		t.Errorf("resolved = %+v, want both columns hidden and scale 7", prefs)
	}

	if len(d.Columns) != 1 || d.Scale != 0 {
		t.Errorf("directives changed to %+v", d)
	}
}
