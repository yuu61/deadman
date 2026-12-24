package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// resultBar styles adjacent cells of the same level together. Styling every cell
// separately would repeat the color and reset escapes hundreds of times per row, for
// the renderer to parse back into cells on every frame. Runs retain each result's
// glyph, including the distinct failure codes, and end with a reset so a red failure
// background cannot leak into the next column.
func (m Model) resultBar(snapshot monitor.Snapshot) string {
	lnBase := m.logFactor().LnBase

	n := min(snapshot.Len(), m.resW)
	if n <= 0 {
		return ""
	}

	if !m.colored {
		return m.plainResultBar(snapshot, n, lnBase)
	}

	var out strings.Builder

	run := resultbar.NoLevel // the level of the run being drawn, once i > 0.

	for i := range n {
		res := snapshot.At(i)
		level := resultbar.Level(res, m.scale, lnBase, m.bar)

		if i == 0 || level != run {
			if i > 0 {
				out.WriteString(ansi.ResetStyle)
			}

			out.WriteString(string(m.levelStyle(m.bar, level)))

			run = level
		}

		// The level already places a success; do not bucket its RTT again.
		if level == resultbar.NoLevel {
			out.WriteString(resultbar.Glyph(res, m.scale, lnBase, m.bar))
		} else {
			out.WriteString(m.bar.GlyphAt(level))
		}
	}

	out.WriteString(ansi.ResetStyle)

	return out.String()
}

// levelStyle is the style of a result at level: the failure fill for NoLevel, which no
// success has.
func (l *look) levelStyle(bar resultbar.Bar, level int) sgr {
	if level == resultbar.NoLevel {
		return l.styleFail
	}

	return l.rttStyle(bar, level)
}

// The bar styles only add color, so a colorless terminal needs no runs.
func (m Model) plainResultBar(t monitor.Snapshot, n int, lnBase float64) string {
	var out strings.Builder
	out.Grow(n * len(m.bar.GlyphAt(0)))

	for i := range n {
		out.WriteString(resultbar.Glyph(t.At(i), m.scale, lnBase, m.bar))
	}

	return out.String()
}
