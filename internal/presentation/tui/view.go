package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/yuu61/deadman/internal/application/monitoring"
	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// View draws the screen on the alternate screen buffer.
func (m Model) View() tea.View {
	v := tea.NewView(m.screen())
	v.AltScreen = true

	return v
}

// screen renders the entire screen.
func (m Model) screen() string {
	if m.width <= 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString(m.centerTitle()) // line 0: centered program name.
	sb.WriteByte('\n')
	sb.WriteString(m.titleLine()) // line 1: host info (+spinner) and version.
	sb.WriteByte('\n')
	// line 2: scale + key legend, clipped to the width like scrollStatus so every View
	// line fits the terminal (the renderer would clip it identically anyway).
	sb.WriteString(runewidth.Truncate(m.keysLine(), m.width, ""))
	sb.WriteByte('\n')

	for _, w := range m.headerWarnings() {
		sb.WriteString(m.styleDown.Styled("! " + w))
		sb.WriteByte('\n')
	}

	vp := m.scrollMetrics()

	sb.WriteByte('\n') // blank line before the column header(s).
	sb.WriteString(m.renderTable(vp))
	sb.WriteByte('\n')

	if vp.status {
		sb.WriteString(m.scrollStatus(vp))
		sb.WriteByte('\n')
	}

	// Remove the final line terminator while preserving explicitly requested blank
	// rows at the end of the list, keeping the row-window math exact.
	out := strings.TrimSuffix(sb.String(), "\n")

	// When the terminal is shorter than the fixed header itself (height <
	// fixedHeaderLines), keep only the first m.height lines so Bubble Tea's top-drop
	// can never push the title off-screen. The scroll math keeps the content within
	// height whenever there is room for a data row, so this is a no-op there.
	lines := strings.Split(out, "\n")
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height]
	}

	// Clamp every line, including warnings, titles and single-column rows. Their
	// fixed content may exceed the width of a small terminal.
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, m.width, "")
	}

	return strings.Join(lines, "\n")
}

// renderTable shares the same headers, row rendering and scroll window for
// automatic splits and explicitly positioned column breaks.
func (m Model) renderTable(vp viewport) string {
	switch {
	case len(m.sections) > 0:
		return m.renderSplitPositions(vp)
	case vp.cols > 1:
		return m.renderColumns(vp)
	default:
		var output strings.Builder
		output.WriteString(m.headerLine())

		for index := vp.top; index < vp.top+vp.count && index < len(m.rows()); index++ {
			output.WriteByte('\n')
			output.WriteString(m.rowLine(index, m.width))
		}

		return output.String()
	}
}

// keysLine is the scale + key-legend line (line 2), factored into a method to sit
// alongside the other fixed-line builders (centerTitle/titleLine/headerLine).
func (m Model) keysLine() string {
	// In log mode the scale value is the window floor (not ms-per-step) and the factor
	// sets the width, so relabel and surface the factor up front (clipped last, like the
	// cols count below). The mode is read from the selected factor's LnBase, not the
	// index, so the linear/log split stays tied to the table.
	f := m.logFactor()

	var note string
	if f.LnBase > 0 {
		note = rear + fmt.Sprintf("RTT floor %sms %s.", scaleLabel(m.scale), f.Label)
	} else {
		note = rear + fmt.Sprintf("RTT Scale %sms.", scaleLabel(m.scale))
	}

	// The effective-vs-requested column count sits near the front, before the long
	// key legend, so the width truncation (View clips lines, not wraps) never hides
	// it: a request is clamped precisely on a narrow terminal, where a tail-appended
	// hint would be the first thing cut.
	if m.cols > 1 {
		note += fmt.Sprintf(" cols %d/%d", m.effectiveCols(), m.cols)
	}

	// (b)ar is last so the legend keeps the width it fitted before the key existed; the
	// active set is also visible in the bar itself, so it is the cheapest item to clip.
	note += fmt.Sprintf(
		" Keys: (q)uit (r)efresh (R)eload (m)in/max (v)ia (Up/Dn)scale (l)og (p)recision[%s] ([/])cols (b)ar[%s]",
		m.precMode().Label,
		m.bar,
	)

	return note
}

// scaleLabel formats an RTT-bar scale for the keys line. FormatFloat with 'f' avoids
// %g's exponent switch (an explicit -s 1000000 would otherwise read "1e+06ms") while
// the shortest-precision (-1) keeps ladder values byte-identical: "0.01", "10", "100".
func scaleLabel(scale float64) string {
	return strconv.FormatFloat(scale, 'f', -1, 64)
}

// scrollStatus is the one-line position indicator shown below the row window when
// the list is scrolled. It is truncated to the terminal width so it always
// occupies exactly one physical line, which the row-window math assumes.
func (m Model) scrollStatus(vp viewport) string {
	if len(m.sections) > 0 {
		return m.splitScrollStatus(vp)
	}

	first := vp.top + 1
	last := min(vp.top+vp.count, len(m.rows()))
	s := fmt.Sprintf(
		"%s[%d-%d/%d]  j/k scroll  PgUp/PgDn page  g/G top/bottom",
		rear,
		first,
		last,
		len(m.rows()),
	)

	return m.styleBold.Styled(runewidth.Truncate(s, m.width, ""))
}

func (m Model) centerTitle() string {
	pad := max((m.width-len(titleProgName))/2, 0)

	return strings.Repeat(" ", pad) + m.styleBold.Styled(titleProgName)
}

// versionLabel renders the title-bar version tag from the build version, falling back to
// defaultVersion when none was given.
func versionLabel(v string) string {
	if v == "" {
		v = defaultVersion
	}

	return "[ver " + v + "]"
}

// titleLine keeps the version whole: a terminal too narrow for both clips the host facts
// instead, and keeps the async spinner that shows probing is alive.
func (m Model) titleLine() string {
	label := versionLabel(m.opts.Version)
	// Room for the host facts: the margins, the version and at least one space between.
	room := m.width - len(rear) - len(arrow) - len(label) - 1

	left := m.hostInfo
	if m.async {
		tail := " " + spinner(m.tick)
		left = runewidth.Truncate(left, max(room-len(tail), 0), "") + tail
	} else {
		left = runewidth.Truncate(left, max(room, 0), "")
	}

	leftW := runewidth.StringWidth(left)
	target := m.width - len(arrow) - len(label) // column where the version starts.
	gap := max(target-(len(arrow)+leftW), 1)

	return rear + m.styleBold.Styled(left) + strings.Repeat(" ", gap) + m.styleBold.Styled(label)
}

func (m Model) headerLine() string {
	h := rear
	if m.columnVisible(colHost) {
		h += padRight("HOSTNAME", m.hostW) + " "
	}

	if m.columnVisible(colAddr) {
		h += padRight("ADDRESS", m.addrW) + " "
	}

	if m.columnVisible(colVia) {
		h += padRight("VIA", m.viaW) + " "
	}

	h += m.statsHeader() + "  RESULT"

	return m.styleBold.Styled(h)
}

// rowLine renders the line at absolute index idx: a separator spans width, and a row
// is drawn by its kind.
func (m Model) rowLine(idx, width int) string {
	switch r := m.rows()[idx].(type) {
	case monitoring.Blank:
		return ""
	case monitoring.Monitored:
		return m.targetLine(idx, r)
	case monitoring.Rejected:
		return m.rejectedLine(idx, r)
	case monitoring.Separator:
		return m.separatorCell(width, r.Label)
	case monitoring.ColumnBreak:
		return rear + r.Label
	default:
		return "" // unreachable: monitoring.Line is a closed set, each kind cased above.
	}
}

// arrowFor returns the leading arrow ("> ") for the monitored row at idx, or the blank
// rear when it is not being probed. In sync mode only the current target shows
// it; in async mode every in-flight target does (blinking with -b).
func (m Model) arrowFor(idx int) string {
	switch {
	case !m.async:
		if m.arrowIdx == idx {
			return arrow
		}
	case idx >= 0 && idx < len(m.inflight) && m.inflight[idx]:
		if !m.opts.Blink || m.blinkOn {
			return arrow
		}
	default:
		// async target not currently in flight: no arrow.
	}

	return rear
}

func (m Model) targetLine(idx int, r monitoring.Monitored) string {
	t := r.Target

	// One answering again while its bar still shows a failure gets the milder mark: its
	// first shown identity column is underlined.
	mark := ""
	if t.State == monitor.Up && m.failShown(t) {
		mark = m.markColumn()
	}

	id := rowIdentity(r)
	text := m.rowText(m.arrowFor(idx), mark, id.name, id.addr, m.labels[idx], t.Stats)

	return text + m.resultBar(t)
}

// rejectedLine renders a row that could not be built. It is never probed, so it has no
// arrow, shows the statistics of no probe and a single failure cell followed by why it
// could not be built (within the RESULT column), and is bold like any row not answering.
func (m Model) rejectedLine(idx int, r monitoring.Rejected) string {
	text := m.rowText(rear, "", r.Name, r.Addr, m.labels[idx], monitor.Stats{})
	cell := m.styleFail.Styled(resultbar.FailureGlyph)

	if w := m.resW - len(resultbar.FailureGlyph) - 1; w > 0 {
		cell += " " + m.styleDown.Styled(runewidth.Truncate(r.Reason, w, ""))
	}

	return text + cell
}

// rowText renders a row left of its RESULT bar: the arrow, the shown identity columns
// (mark underlines one of them) and the statistics. A row not answering is bold.
func (m Model) rowText(ar, mark, name, addr, via string, st monitor.Stats) string {
	cell := func(key, s string, w int) string {
		if key == mark {
			return m.markedCell(s, w)
		}

		return padRight(s, w)
	}

	text := ar
	if m.columnVisible(colHost) {
		text += cell(colHost, name, m.hostW) + " "
	}

	if m.columnVisible(colAddr) {
		text += cell(colAddr, addr, m.addrW) + " "
	}

	if m.columnVisible(colVia) {
		text += cell(colVia, via, m.viaW) + " "
	}

	text += m.statsLine(st)
	if st.State != monitor.Up {
		text = m.styleBold.Styled(text)
	}

	return text
}

// failShown reports whether t's RESULT bar, as far as targetLine draws it, shows a
// failure (X/t/s/?). A failure scrolled past the bar's width no longer counts.
func (m Model) failShown(t monitor.Snapshot) bool {
	for i := range min(t.Len(), m.resW) {
		if !t.At(i).IsSuccess() {
			return true
		}
	}

	return false
}

// markColumn returns the identity column that carries the recent-failure underline:
// the first one shown of HOSTNAME, ADDRESS and VIA, so hiding the name moves the mark
// rather than dropping it. It is "" when all three are hidden.
func (m Model) markColumn() string {
	for _, k := range structuralCols {
		if m.columnVisible(k) {
			return k
		}
	}

	return ""
}

// markedCell is padRight with the recent-failure underline on the text but not its
// padding, so the underline is as long as the name.
func (m Model) markedCell(s string, w int) string {
	s = runewidth.Truncate(s, w, "")

	return m.styleMark.Styled(s) + strings.Repeat(" ", max(w-displayWidth(s), 0))
}

// renderColumns lays the visible window out as vp.cols side-by-side newspaper
// columns (column-major: column 0 holds the first vp.perCol rows, column 1 the next,
// and so on). Each column carries its own header so it is self-labeled, and every
// cell is padded to the per-column content width so the columns line up.
func (m Model) renderColumns(vp viewport) string {
	w := m.colContentWidth()
	header := padCell(m.headerLine(), w)

	blocks := make([][]string, vp.cols)

	for j := range blocks {
		lines := make([]string, 0, vp.perCol+1)
		lines = append(lines, header)

		start := vp.top + j*vp.perCol
		for k := range vp.perCol {
			lines = append(lines, m.columnCell(start+k, w))
		}

		blocks[j] = lines
	}

	return joinColumns(blocks)
}

// columnCell renders the row at absolute index i to exactly w display columns for
// the newspaper layout, or a blank cell when i is past the last row (the final
// column may be short). rowLine is given the absolute index so arrowFor keeps the
// probe arrow on the right row.
func (m Model) columnCell(i, w int) string {
	if i >= len(m.rows()) {
		return strings.Repeat(" ", w)
	}

	return padCell(m.rowLine(i, w), w)
}

// joinColumns merges equal-height column blocks side by side, separated by
// colGutter. Every cell is already padded to its column width, so a plain row-by-row
// concatenation aligns.
func joinColumns(blocks [][]string) string {
	if len(blocks) == 0 {
		return ""
	}

	var b strings.Builder

	rows := len(blocks[0])
	for i := range rows {
		for j, col := range blocks {
			if j > 0 {
				b.WriteString(colGutter)
			}

			b.WriteString(col[i])
		}

		if i < rows-1 {
			b.WriteByte('\n')
		}
	}

	return b.String()
}

// padCell fits s to exactly w display columns, measuring width ANSI-aware
// (lipgloss.Width ignores the SGR escapes styleBold/styleFail/rttStyle/styleMark
// add, and ansi.Truncate never cuts mid-escape) so the colored glyphs, bold rows and
// underlined names stay intact — unlike padRight, whose runewidth basis would count
// the escape bytes.
// Cells are normally <= w (effectiveCols budgets the result bar), but a long-uptime
// SNT/FAIL count can widen the stats past their fixed header budget; the over-width
// branch then trims the cell from the right (cutting the result bar's oldest glyphs,
// the least-important content) so the following column never shifts.
func padCell(s string, w int) string {
	switch sw := lipgloss.Width(s); {
	case sw > w:
		// ansi.Truncate stops below w when a wide glyph would straddle the cut, so
		// re-pad to land exactly on w (otherwise the following column shifts left).
		t := ansi.Truncate(s, w, "")

		return t + strings.Repeat(" ", max(w-lipgloss.Width(t), 0))
	case sw < w:
		return s + strings.Repeat(" ", w-sw)
	default:
		return s
	}
}

// separatorCell fills one column's content width with a label and dashes, using
// the same leading rear as data rows. Labels start halfway across the visible
// HOSTNAME column; long labels are clipped to the content width.
func (m Model) separatorCell(w int, label string) string {
	n := max(w-2*len(arrow), 0)

	var text string

	if label != "" {
		start := len("--- ")
		if m.columnVisible(colHost) {
			start = max(m.hostW/2, 1)
		}

		text = ansi.Truncate(strings.Repeat("-", start-1)+" "+label+" ", n, "")
	}

	return ansi.Truncate(
		rear+text+strings.Repeat("-", max(n-lipgloss.Width(text), 0)),
		max(w, 0),
		"",
	)
}

func spinner(tick int) string {
	index := tick % len(spinnerChars)
	if index < 0 {
		index += len(spinnerChars)
	}

	return string(spinnerChars[index])
}

func displayWidth(s string) int {
	return runewidth.StringWidth(s)
}

// padRight truncates s to width w (no ellipsis) and pads it with spaces to exactly
// w display columns.
func padRight(s string, w int) string {
	return runewidth.FillRight(runewidth.Truncate(s, w, ""), w)
}
