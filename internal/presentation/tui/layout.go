package tui

import (
	"math"
	"slices"

	"charm.land/lipgloss/v2"
)

// layout is what the terminal size and the rows make of the preferences. It is kept because
// every frame reads it. refreshSections and measureColumns make what the rows decide, when
// they change, and arrange the rest, at the end of every Update.
type layout struct {
	width, height int

	// colW is the width of each column, shown or not, by column key (see measureColumns).
	colW map[string]int
	resW int // the width of the RESULT bar.

	scrollTop       int // first visible row when the list exceeds the viewport; moved with j/k/g/G/PgUp/PgDn.
	sections        []splitSection
	sectionCapacity int
	grid            splitGrid // immutable column indices of the sections (see refreshSplitGrid).
}

// measureColumns sizes each column to what the rows put in it. It reads every row, so it
// runs only when the rows or the stat precision change; a result only widens its stat
// columns (see widenStatColumns).
func (m Model) measureColumns() Model {
	// Seed the floors with a trailing space (len("HOSTNAME ") = 9,
	// len("ADDRESS ") = 8).
	host, addr, via := len("HOSTNAME "), len("ADDRESS "), len("VIA")

	for i := range m.rows() {
		id := m.identityOf(i)
		host = max(host, lipgloss.Width(id.name))
		addr = max(addr, lipgloss.Width(id.addr))
		via = max(via, lipgloss.Width(id.via))
	}

	if addr > maxAddressLength {
		addr = maxAddressLength
	} else {
		addr += 5
	}

	m.colW = map[string]int{
		colHost: min(host, maxHostnameLength),
		colAddr: addr,
		colVia:  min(via, maxViaLength),
	}

	for _, c := range statColumns {
		m.colW[c.Key] = len(c.header(m.precMode()))
	}

	for _, r := range m.rows() {
		if st, ok := rowStats(r); ok {
			m.widenStatColumns(st)
		}
	}

	return m
}

// arrange fits the table to the terminal: the sections to the newspaper columns, the bar to
// what the other columns leave of one, and the scroll position to the rows that stay out of
// sight. Update ends with it, whatever the message changed. It reads no row.
func (m Model) arrange() Model {
	m = m.refreshSplitGrid()
	// The bar absorbs what is left of one newspaper column. With a single one that is the
	// whole terminal.
	m.resW = max(m.colContentWidth()-m.rowFixedWidth(), minResultWidth)
	m.scrollTop = m.scrollMetrics().top

	return m
}

// rowFixedWidth is the display width of one row's fixed part — everything left of
// the result bar: the arrow, the shown structural columns with a space after each, the shown
// stats columns, and the two-space gap. arrange (to size the bar) and minColumnWidth (to
// size a column) both derive from this, so the two can never drift.
func (m Model) rowFixedWidth() int {
	used := len(arrow) + 2

	for _, c := range structuralCols {
		if m.columnVisible(c.Key) {
			used += m.colW[c.Key] + 1
		}
	}

	for _, c := range statColumns {
		if m.columnVisible(c.Key) {
			used += m.colW[c.Key]
		}
	}

	return used
}

// minColumnWidth is the narrowest a single newspaper column may be: a full row plus
// the minimum result bar. effectiveCols never returns a count that forces a column
// below this, so a column can never overflow its slice of the width.
func (m Model) minColumnWidth() int {
	return m.rowFixedWidth() + minResultWidth
}

// usableRows is the number of screen rows available for the scrollable list:
// the terminal height minus the fixed header. Zero before the first size message
// or when the header alone fills the screen.
func (m Model) usableRows() int {
	if m.height <= 0 {
		return 0
	}

	return max(m.height-m.fixedHeaderLines(), 0)
}

// effectiveCols clamps the requested column count (m.cols) to what actually fits.
// First by width: n columns need n*minCol + (n-1)*gutter <= width, i.e.
// n <= (width+gutter)/(minCol+gutter). Then by row count: when the list fits the
// height, only ceil(rows/perColumn) columns are needed to hold every row, so a
// larger request would leave a phantom header-only column on the right. (When the
// list overflows and scrolls, every column is full, so no row reduction applies.)
func (m Model) effectiveCols() int {
	if len(m.sections) > 0 {
		fit := (m.width + colGutterWidth) / (m.minColumnWidth() + colGutterWidth)

		return max(1, min(m.cols, fit, m.sectionCapacity))
	}

	// An empty row set (a config of only directives/comments, or a reload to a
	// temporarily empty config) trivially fits one column. Returning here keeps the
	// width/request fit from leaving header-only phantom columns the row-count clamp
	// below would otherwise prevent (it is guarded on usableRows, which the clamp
	// also needs).
	if m.cols <= 1 || m.width <= 0 || len(m.rows()) == 0 {
		return 1
	}

	fit := (m.width + colGutterWidth) / (m.minColumnWidth() + colGutterWidth)
	eff := max(1, min(m.cols, fit))

	// When the whole list fits the height, only ceil(rows/perColumn) columns hold
	// every row; a larger fit would leave a phantom header-only column. len(m.rows()) is
	// >= 1 here (the empty case returned above).
	if usable := m.usableRows(); usable > 0 && len(m.rows()) <= usable*eff {
		perCol := ceilDiv(len(m.rows()), eff)
		eff = ceilDiv(len(m.rows()), perCol)
	}

	return eff
}

// colContentWidth is the per-column content width: the terminal width minus the
// inter-column gutters, divided across the effective columns. With one column it is
// exactly m.width (no gutters). The floor division pairs with effectiveCols so the
// result is always >= minColumnWidth, keeping resW >= minResultWidth (no overflow).
func (m Model) colContentWidth() int {
	eff := m.effectiveCols()

	return (m.width - (eff-1)*colGutterWidth) / eff
}

// viewport describes which slice of rows View renders. When the list fits the
// screen active is false and every row is shown; otherwise the window is
// rows[top : top+count] and, when there is room (status), a one-line scroll
// indicator is appended below it. cols/perCol carry the newspaper-grid shape: the
// window is laid out column-major into cols columns of perCol rows each, so
// count == perCol*cols (cols is 1 in the single-column layout).
type viewport struct {
	top, count, maxTop int
	cols, perCol       int
	active, status     bool
}

// ceilDiv returns ceil(a/b) for non-negative a and positive b, used to size a
// column-major grid's height from the row count and the column count.
func ceilDiv(a, b int) int {
	if b <= 0 {
		return a
	}

	return (a + b - 1) / b
}

// scrollMetrics derives the visible row window from the terminal height. It is
// the single source of truth shared by View (to slice rows) and the scroll keys
// (to clamp scrollTop), so the rendered window and the clamp can never disagree.
// Before the first WindowSizeMsg (width/height still 0) the whole list is shown.
func (m Model) scrollMetrics() viewport {
	if len(m.sections) > 0 {
		return m.splitViewport()
	}

	if m.width == 0 || m.height <= 0 {
		return viewport{count: len(m.rows()), cols: 1, perCol: len(m.rows())}
	}

	eff := m.effectiveCols()

	// usable is 0 when the fixed header fills (or exceeds) the screen. In that case
	// render no rows: forcing a minimum of 1 here would emit height+1 lines, and
	// Bubble Tea drops the top (title) line, defeating the fixed-header guarantee.
	usable := m.usableRows()

	// The grid holds usable rows per column across eff columns. When the whole list
	// fits, show it all unscrolled; perCol is the column-major column height (column
	// 0 fills first) and is <= usable, so the merged block never overflows the screen.
	if len(m.rows()) <= usable*eff {
		return viewport{count: len(m.rows()), cols: eff, perCol: ceilDiv(len(m.rows()), eff)}
	}

	// Reserve the bottom usable line for the scroll indicator, unless that would
	// leave no room for a data row (usable <= 1). At usable == 1 (a terminal only
	// one row taller than the header) we deliberately spend that row on data rather
	// than the indicator, so the list still scrolls but shows no position hint.
	status := usable >= 2

	perCol := usable
	if status {
		perCol = usable - 1
	}

	count := perCol * eff
	maxTop := len(m.rows()) - count
	top := max(min(m.scrollTop, maxTop), 0)

	return viewport{
		top:    top,
		count:  count,
		maxTop: maxTop,
		cols:   eff,
		perCol: perCol,
		active: true,
		status: status,
	}
}

// fixedHeaderLines is the number of screen rows View renders above the scrollable
// window: the lines of the warnings and those around them (see nonWarnRows). Bubble Tea's renderer
// truncates over-wide lines to the terminal width rather than wrapping them (see
// standard_renderer flush), so each is exactly one row and this logical count is
// exact.
func (m Model) fixedHeaderLines() int {
	return m.nonWarnRows() + len(m.headerWarnings())
}

const (
	// nonWarnLines are the fixed header lines besides the warnings: the title, the host info,
	// the keys, the blank separator and the column header.
	nonWarnLines = 5
	// compactNonWarnLines are those of the compact header: the host info and the column header.
	compactNonWarnLines = 2
)

// nonWarnRows is the number of fixed header lines besides the warnings, as the header is shown.
func (m Model) nonWarnRows() int {
	if m.compact {
		return compactNonWarnLines
	}

	return nonWarnLines
}

// warningRows is the most rows the warnings may take: half of those the other header lines
// leave, so no number of them can push the targets off the screen. The compact header leaves
// them no more than the full one, since the rows it frees are for the targets. A height not
// known yet sets no limit.
func (m Model) warningRows() int {
	if m.height <= 0 {
		return math.MaxInt
	}

	return max((m.height-nonWarnLines)/2, 1)
}

// headerWarnings is the lines of the header's warnings, wrapped to the terminal's width and
// at most warningRows of them. Every warning gets its first line before any gets a second, so
// a long one never hides the ones after it; the rows left over go to the first warnings. When
// even the first lines do not fit, the last row says how many more warnings there are. A
// single row has no last one to spare, so it carries the first warning and the number together.
func (m Model) headerWarnings() []string {
	warnings, rows := m.warnings, m.warningRows()

	switch {
	case len(warnings) <= rows:
	case rows == 1:
		warnings = []string{firstWarningLine(warnings)}
	default:
		shown := rows - 1
		warnings = append(slices.Clone(warnings[:shown]), overflowLine(len(warnings)-shown))
	}

	lines := make([]string, 0, len(warnings))
	spare := rows - len(warnings)

	for _, warning := range warnings {
		wrapped := warningLines(warning, m.width, 1+spare)
		spare -= len(wrapped) - 1
		lines = append(lines, wrapped...)
	}

	return lines
}
