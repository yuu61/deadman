package tui

import (
	"fmt"
	"maps"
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

// checkGlyph checks a glyph set name: auto or a resultbar glyph set, both case-insensitive
// like the config directive keywords.
func checkGlyph(s string) error {
	if strings.EqualFold(s, GlyphAuto) {
		return nil
	}

	if _, ok := resultbar.ParseBar(s); ok {
		return nil
	}

	return fmt.Errorf("unknown glyph set %q (want one of: %s)", s, GlyphChoices())
}

// resolveDisplay combines the display settings given on the command line with the config's
// display directives: a given setting wins, else a usable directive, else the default. A
// given setting is one CheckSetting accepts; a directive arrives as written, so it is
// validated here, against the vocabularies this layer owns — the RTT-bar scale window, the
// precision modes, the glyph sets, the column keys — and an unusable one falls back to the
// default. blockOK tells whether the terminal renders the block elements; it is asked only
// when the glyph set is auto, keeping the terminal probe off an explicit choice. A nil
// blockOK counts as renderable, as an unknown terminal does.
func resolveDisplay(given []config.Setting, d config.Display, blockOK func() bool) viewPrefs {
	d.Columns = maps.Clone(d.Columns) // the config's own stays as written.
	for _, setting := range given {
		d.Set(setting)
	}

	return viewPrefs{
		scale:   resultbar.ScaleOrDefault(d.Scale),
		precIdx: precisionIndex(d.Precision),
		bar:     resolveGlyph(d.Glyph, blockOK),
		cols:    max(d.Cols, 1),
		visible: buildVisible(d.Columns),
	}
}

// resolveGlyph picks the RESULT-bar glyph set: a named one, else auto, as for an unknown
// name. Auto uses the block elements where blockOK says the terminal renders them and falls
// back to ASCII, which keeps the same levels and thresholds, so -s/scale means the same
// either way.
func resolveGlyph(name string, blockOK func() bool) resultbar.Bar {
	if b, ok := resultbar.ParseBar(name); ok {
		return b
	}

	if blockOK == nil || blockOK() {
		return resultbar.BarBlock
	}

	return resultbar.BarASCII
}
