package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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

// screen renders the entire screen, cut at the edges of the terminal: one can be smaller than
// what the layout can shrink to.
func (m Model) screen() string {
	if m.width <= 0 {
		return ""
	}

	// When the terminal is shorter than the fixed header itself (height <
	// fixedHeaderLines), keep only the first m.height lines so Bubble Tea's top-drop
	// can never push the title off-screen. The scroll math keeps the content within
	// height whenever there is room for a data row, so this is a no-op there.
	lines := strings.Split(m.fullScreen(), "\n")
	if m.height > 0 && len(lines) > m.height {
		lines = lines[:m.height]
	}

	// Clamp every line, including titles and single-column rows. Their
	// fixed content may exceed the width of a small terminal.
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, m.width, "")
	}

	return strings.Join(lines, "\n")
}

// fullScreen renders the screen as the layout sized it, before screen cuts it. A line or a
// column too many shows only here, which is where the tests look for one (see checkLayout).
func (m Model) fullScreen() string {
	var sb strings.Builder

	// The lines besides the warnings and the column header are counted by nonWarnRows.
	if !m.compact {
		sb.WriteString(m.centerTitle()) // centered program name.
		sb.WriteByte('\n')
	}

	sb.WriteString(m.titleLine()) // host info (+spinner), time and version.
	sb.WriteByte('\n')

	if !m.compact {
		// Scale + key legend, clipped to the width like scrollStatus so every View
		// line fits the terminal (the renderer would clip it identically anyway).
		sb.WriteString(ansi.Truncate(m.keysLine(), m.width, ""))
		sb.WriteByte('\n')
	}

	for _, w := range m.headerWarnings() {
		sb.WriteString(m.styleDown.Styled(w))
		sb.WriteByte('\n')
	}

	if !m.compact {
		sb.WriteByte('\n') // blank line before the column header(s).
	}

	vp := m.scrollMetrics()

	sb.WriteString(m.renderTable(vp))
	sb.WriteByte('\n')

	if vp.status {
		sb.WriteString(m.scrollStatus(vp))
		sb.WriteByte('\n')
	}

	// Remove the final line terminator while preserving explicitly requested blank
	// rows at the end of the list, keeping the row-window math exact.
	return strings.TrimSuffix(sb.String(), "\n")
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

// scaleNote says how to read the RESULT bars and, for more than one newspaper column, how many
// there are.
func (m Model) scaleNote() string {
	// In log mode the scale value is the window floor (not ms-per-step) and the factor
	// sets the width, so relabel and surface the factor up front (clipped last, like the
	// cols count below). The mode is read from the selected factor's LnBase, not the
	// index, so the linear/log split stays tied to the table.
	f := m.logFactor()

	var note string
	if f.LnBase > 0 {
		note = fmt.Sprintf("RTT floor %sms %s.", scaleLabel(m.scale), f.Label)
	} else {
		note = fmt.Sprintf("RTT Scale %sms.", scaleLabel(m.scale))
	}

	if m.cols > 1 {
		note += fmt.Sprintf(" cols %d/%d", m.effectiveCols(), m.cols)
	}

	return note
}

// keysLine is the scale + key-legend line, factored into a method to sit alongside the other
// fixed-line builders (centerTitle/titleLine/headerLine).
func (m Model) keysLine() string {
	// The effective-vs-requested column count sits near the front, before the long
	// key legend, so the width truncation (View clips lines, not wraps) never hides
	// it: a request is clamped precisely on a narrow terminal, where a tail-appended
	// hint would be the first thing cut.
	//
	// (b)ar and the keys after it are last so the legend keeps the width it fitted before
	// they existed; what they switch shows on the screen itself, so they are the cheapest
	// items to clip.
	return rear + m.scaleNote() + fmt.Sprintf(
		" Keys: (q)uit (r)efresh (R)eload (m)in/max (v)ia (Up/Dn)scale (l)og (p)recision[%s]"+
			" ([/])cols (b)ar[%s] (c)ompact (t)imeline",
		m.precMode().Label,
		m.bar,
	)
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

	return m.styleBold.Styled(ansi.Truncate(s, m.width, ""))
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

// titleLine is the line that says where the screen is from: the host facts, the time and the
// version. In the compact header it stands for the whole header, so it also says how to read
// the bars. A terminal too narrow for all of it loses the date first, then the end of the host
// facts. The time and the version stay whole, as do the scale and the async spinner that shows
// probing is alive.
func (m Model) titleLine() string {
	tail := ""
	if m.async {
		tail = " " + spinner(m.tick)
	}

	if m.compact {
		tail += "  " + m.scaleNote()
	}

	// room is what the margins, the label and at least one space before it leave.
	label, room := m.titleLabel(time.DateTime)
	if lipgloss.Width(m.hostInfo)+len(tail) > room {
		label, room = m.titleLabel(time.TimeOnly)
	}

	left := ansi.Truncate(m.hostInfo, max(room-len(tail), 0), "") + tail
	gap := max(room-lipgloss.Width(left), 0) + 1

	return rear + m.styleBold.Styled(left) + strings.Repeat(" ", gap) + m.styleBold.Styled(label)
}

// titleLabel is the right end of the title line, with the time in layout, and how many columns
// it leaves for what comes before it.
func (m Model) titleLabel(layout string) (string, int) {
	label := m.now.Format(layout) + "  " + versionLabel(m.opts.Version)

	return label, m.width - len(rear) - len(arrow) - len(label) - 1
}

func (m Model) headerLine() string {
	var h strings.Builder
	h.WriteString(rear)

	for _, c := range structuralCols {
		if m.columnVisible(c.Key) {
			h.WriteString(padCell(c.Key, m.colW[c.Key]))
			h.WriteByte(' ')
		}
	}

	h.WriteString(m.statsHeader())
	h.WriteString("  RESULT")

	return m.styleBold.Styled(h.String())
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

	text := m.rowText(m.arrowFor(idx), mark, m.identityOf(idx), t.Stats)

	return text + m.resultBar(t)
}

// rejectedLine renders a row that could not be built. It is never probed, so it has no
// arrow, shows the statistics of no probe and a single failure cell followed by why it
// could not be built (within the RESULT column), and is bold like any row not answering.
func (m Model) rejectedLine(idx int, r monitoring.Rejected) string {
	text := m.rowText(rear, "", m.identityOf(idx), monitor.Stats{})
	cell := m.styleFail.Styled(resultbar.FailureGlyph)

	if w := m.resW - len(resultbar.FailureGlyph) - 1; w > 0 {
		cell += " " + m.styleDown.Styled(ansi.Truncate(r.Reason, w, ""))
	}

	return text + cell
}

// rowText renders a row left of its RESULT bar: the arrow, the shown identity columns
// (mark underlines one of them) and the statistics. A row not answering is bold.
func (m Model) rowText(ar, mark string, id identity, st monitor.Stats) string {
	var text strings.Builder
	text.WriteString(ar)

	for _, c := range structuralCols {
		if !m.columnVisible(c.Key) {
			continue
		}

		cell := padCell
		if c.Key == mark {
			cell = m.markedCell
		}

		text.WriteString(cell(c.Text(id), m.colW[c.Key]))
		text.WriteByte(' ')
	}

	text.WriteString(m.statsLine(st))

	if st.State != monitor.Up {
		return m.styleBold.Styled(text.String())
	}

	return text.String()
}

// failShown reports whether t's RESULT bar, as far as targetLine draws it, shows a
// failure (X/t/s/?). A failure scrolled past the bar's width no longer counts.
func (m Model) failShown(t monitor.Snapshot) bool {
	for i := range m.shownResults(t) {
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
	for _, c := range structuralCols {
		if m.columnVisible(c.Key) {
			return c.Key
		}
	}

	return ""
}

// markedCell is padCell with the recent-failure underline on the text but not its
// padding, so the underline is as long as the name.
func (m Model) markedCell(s string, w int) string {
	s = ansi.Truncate(s, w, "")

	return m.styleMark.Styled(s) + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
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

// padCell fits s to exactly w display columns. lipgloss.Width and ansi.Truncate measure
// text as the renderer does, whatever the locale (go-runewidth widens ambiguous characters
// in a CJK one, so columns measured with it shift), and leave the SGR escapes
// styleBold/styleFail/rttStyle/styleMark add uncounted and uncut.
// A name or an address can be longer than its column, and the description of a #pane longer
// than the column of the split it heads; it is cut, so the following column never shifts.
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
			start = max(m.colW[colHost]/2, 1)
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
