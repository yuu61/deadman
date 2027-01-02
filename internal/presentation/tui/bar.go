package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// resultBar renders the results that fit the RESULT column, newest first, with the time
// marks between them when the timeline is on.
func (m Model) resultBar(snapshot monitor.Snapshot) string {
	var out strings.Builder

	if !m.timeline {
		m.writeSpan(&out, snapshot, barSpan{to: m.shownResults(snapshot)})

		return out.String()
	}

	for _, span := range m.barSpans(snapshot) {
		m.writeSpan(&out, snapshot, span)
	}

	return out.String()
}

// writeSpan draws the results of span and the mark after them.
func (m Model) writeSpan(out *strings.Builder, snapshot monitor.Snapshot, span barSpan) {
	if m.colored {
		m.writeRuns(out, snapshot, span)
	} else {
		m.writeGlyphs(out, snapshot, span)
	}

	out.WriteString(span.mark)
}

// writeRuns styles adjacent cells of the same level together. Styling every cell
// separately would repeat the color and reset escapes hundreds of times per row, for
// the renderer to parse back into cells on every frame. Runs retain each result's
// glyph, including the distinct failure codes, and end with a reset so a red failure
// background cannot leak into the next column.
func (m Model) writeRuns(out *strings.Builder, snapshot monitor.Snapshot, span barSpan) {
	if span.from == span.to {
		return
	}

	lnBase := m.logFactor().LnBase
	run := resultbar.NoLevel // the level of the run being drawn, once past the first result.

	for i := span.from; i < span.to; i++ {
		res := snapshot.At(i)
		level := resultbar.Level(res, m.scale, lnBase, m.bar)

		if i == span.from || level != run {
			if i > span.from {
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
}

// levelStyle is the style of a result at level: the failure fill for NoLevel, which no
// success has.
func (l *look) levelStyle(bar resultbar.Bar, level int) sgr {
	if level == resultbar.NoLevel {
		return l.styleFail
	}

	return l.rttStyle(bar, level)
}

// writeGlyphs is writeRuns without color: the bar styles only add color, so a colorless
// terminal needs no runs.
func (m Model) writeGlyphs(out *strings.Builder, snapshot monitor.Snapshot, span barSpan) {
	lnBase := m.logFactor().LnBase

	out.Grow((span.to-span.from)*len(m.bar.GlyphAt(0)) + len(span.mark))

	for i := span.from; i < span.to; i++ {
		out.WriteString(resultbar.Glyph(snapshot.At(i), m.scale, lnBase, m.bar))
	}
}
