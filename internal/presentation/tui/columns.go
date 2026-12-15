package tui

import (
	"fmt"
	"maps"
	"math"
	"strings"

	"github.com/yuu61/deadman/internal/domain/monitor"
)

// precisionMode is one display precision for the time-stat columns
// (RTT/AVG/MIN/MAX/JIT): a footer/config label, the display width every such column
// renders to in this mode (header and cell alike), and the cell formatter. Every mode
// reports in milliseconds; the label's ".N" suffix is the number of decimal places,
// trading column width for sub-millisecond resolution (ms.3 resolves microseconds).
// precisionModes is the single source of both the 'p'-key cycle order and the accepted
// config "precision" directive values, so adding a mode (ms.4, …) is one entry here.
// Cells and headers stay ASCII so the column-width math holds.
type precisionMode struct {
	Label  string
	Width  int
	Format func(v float64) string
}

// Stat-cell widths per precision mode: the header label and each cell render to this
// many columns. Every mode reserves four integer digits (matching the integer ms
// mode's %4.0f, good to 9999 ms — WAN/LTE RTTs reach 1000 ms+ routinely), and each added
// decimal place is one more column (the dot plus N decimals); the leading space is
// shared. Every mode rounds to its last place, so a value only overflows once it rounds
// to 10000 ms, the same ceiling in every mode.
const (
	msWidth  = 5 // integer ms, e.g. " 1234".
	ms1Width = 7 // one decimal, e.g. " 1234.5".
	ms2Width = 8 // two decimals, e.g. " 1234.56".
	ms3Width = 9 // three decimals (µs resolution), e.g. " 1234.567".
)

var precisionModes = []precisionMode{
	{
		Label:  "ms",
		Width:  msWidth,
		Format: func(v float64) string { return fmt.Sprintf(" %4.0f", v) },
	},
	{
		Label:  "ms.1",
		Width:  ms1Width,
		Format: func(v float64) string { return fmt.Sprintf(" %6.1f", v) },
	},
	{
		Label:  "ms.2",
		Width:  ms2Width,
		Format: func(v float64) string { return fmt.Sprintf(" %7.2f", v) },
	},
	{
		Label:  "ms.3",
		Width:  ms3Width,
		Format: func(v float64) string { return fmt.Sprintf(" %8.3f", v) },
	},
}

// precisionIndex maps a config/precision label to its index in precisionModes,
// case-insensitively like the other directive values, defaulting to 0 (ms) for an empty
// or unknown label.
func precisionIndex(label string) int {
	for i, mode := range precisionModes {
		if strings.EqualFold(mode.Label, label) {
			return i
		}
	}

	return 0
}

// statColumn is one statistics column. Time-stat columns set Name+Value and render
// at the active precision mode's width (header and cell alike); the fixed columns
// (LOSS/SNT/FAIL) set Header+Cell and render to a fixed 5 columns, outside the
// precision axis.
type statColumn struct {
	Key string

	Name  string                        // time-stat columns: header label, right-aligned to the mode width.
	Value func(s monitor.Stats) float64 // time-stat columns: the raw ms value to format.

	Header string                       // fixed columns: the 5-wide header label.
	Cell   func(s monitor.Stats) string // fixed columns: the 5-wide cell.
}

// header renders the column's header for the active precision mode: a time-stat
// column right-aligns its Name to the mode width; a fixed column uses its Header.
func (c statColumn) header(mode precisionMode) string {
	if c.Value != nil {
		return fmt.Sprintf("%*s", mode.Width, c.Name)
	}

	return c.Header
}

// cell renders one row's value for the active precision mode.
func (c statColumn) cell(s monitor.Stats, mode precisionMode) string {
	if c.Value != nil {
		return mode.Format(c.Value(s))
	}

	return c.Cell(s)
}

// col4i formats a count into the shared 5-wide " %4d" cell (SNT/FAIL).
func col4i(v int) string { return fmt.Sprintf(" %4d", v) }

// Column keys. These double as the names accepted in the config "columns"
// directive (matched case-insensitively there).
const (
	colLoss = "LOSS"
	colRTT  = "RTT"
	colAvg  = "AVG"
	colMin  = "MIN"
	colMax  = "MAX"
	colJit  = "JIT"
	colSnt  = "SNT"
	colFail = "FAIL"

	// colHost, colAddr and colVia are the structural string columns. Unlike the
	// statColumns they are variable-width and rendered in view.go, but they share the
	// same visibility map, so the "columns" directive and the h/a/v keys can hide
	// each. RESULT (the result bar) is deadman's signature and has no key — it is
	// always shown, so it is deliberately absent from the map.
	colHost = "HOSTNAME"
	colAddr = "ADDRESS"
	colVia  = "VIA"
)

// structuralCols is the ordered registry of the variable-width string columns
// (rendered in view.go, not in statColumns). They are seeded shown in buildVisible
// and gated identically in headerLine/targetLine and rowFixedWidth, so the rendered
// width and the result-bar budget can never disagree.
var structuralCols = []string{colHost, colAddr, colVia}

// statColumns is the ordered registry of statistics columns. The header row, each
// target row, and the width math in recalcWidths all derive from this single
// list, so adding a column is one entry here (and it is hideable for free, keyed
// by Key). HOSTNAME/ADDRESS/RESULT are structural columns and live in view.go.
var statColumns = []statColumn{
	{
		Key:    colLoss,
		Header: " LOSS",
		Cell:   func(s monitor.Stats) string { return fmt.Sprintf(" %3d%%", lossPercent(s.LossRate)) },
	},
	{Key: colRTT, Name: colRTT, Value: func(s monitor.Stats) float64 { return s.RTT }},
	{Key: colAvg, Name: colAvg, Value: func(s monitor.Stats) float64 { return s.Avg }},
	{Key: colMin, Name: colMin, Value: func(s monitor.Stats) float64 { return s.Min }},
	{Key: colMax, Name: colMax, Value: func(s monitor.Stats) float64 { return s.Max }},
	{Key: colJit, Name: colJit, Value: func(s monitor.Stats) float64 { return s.Jit }},
	{Key: colSnt, Header: "  SNT", Cell: func(s monitor.Stats) string { return col4i(s.Snt) }},
	{
		Key:    colFail,
		Header: " FAIL",
		Cell:   func(s monitor.Stats) string { return col4i(s.Loss) },
	},
}

// lossPercent is the LOSS cell's whole percentage: the rate rounded, but kept off 0 while
// any probe was lost and off 100 while any was answered, so the cell neither hides a loss
// (a non-zero FAIL beside 0%) nor reads as a total one.
func lossPercent(rate float64) int {
	const (
		someLost     = 1
		someAnswered = 99
		allLost      = 100
	)

	pct := int(math.Round(rate))

	switch {
	case rate > 0 && pct < someLost:
		return someLost
	case rate < allLost && pct > someAnswered:
		return someAnswered
	default:
		return pct
	}
}

// knownColumns returns the overrides that name a column. The rest have no effect: a
// mistyped key neither hides a column nor counts as an edit of the columns on a reload.
func knownColumns(overrides map[string]bool) map[string]bool {
	all, known := buildVisible(nil), maps.Clone(overrides)
	maps.DeleteFunc(known, func(key string, _ bool) bool {
		_, ok := all[key]

		return !ok
	})

	return known
}

// buildVisible returns a per-column visibility map seeded to all-shown, then
// applies the config overrides (keys not in the registry are ignored). The
// structural string columns (HOSTNAME/ADDRESS/VIA) are seeded alongside the
// statColumns so each is hideable via the "columns" directive and its key.
func buildVisible(overrides map[string]bool) map[string]bool {
	v := make(map[string]bool, len(statColumns)+len(structuralCols))
	for _, c := range statColumns {
		v[c.Key] = true
	}

	for _, k := range structuralCols {
		v[k] = true
	}

	for k, show := range overrides {
		if _, ok := v[k]; ok {
			v[k] = show
		}
	}

	return v
}

// computeStatWidths sizes each stat column to the widest of its header and its rendered
// cells across all targets. A long-uptime SNT/FAIL count (or a rare >=10000 ms stat)
// overflows the fixed 5-wide header, so without this the row grows past statsHeader's
// budget and shifts the result bar, breaking alignment. Below 10000 every cell fits the
// header width, so the result is identical to the fixed-width form (no layout change).
func (m Model) computeStatWidths() map[string]int {
	mode := m.precMode()
	w := make(map[string]int, len(statColumns))

	for _, c := range statColumns {
		cw := len(c.header(mode))

		for _, r := range m.rows() {
			if st, ok := rowStats(r); ok {
				cw = max(cw, len(c.cell(st, mode)))
			}
		}

		w[c.Key] = cw
	}

	return w
}

// growStatWidths widens the stat columns for the just-updated row if its cells now
// exceed the current width (e.g. a counter crossed a digit boundary), recomputing the
// result bar only when a width actually grew. Stat widths only grow within a session
// (counters increase until a reload/refresh recomputes from scratch), so this O(1) path
// replaces a full per-probe recalcWidths that would be O(N) per result. A nil statW
// (before the first recalcWidths) is left for that pass to seed.
func (m Model) growStatWidths(st monitor.Stats) Model {
	if m.statW == nil {
		return m
	}

	mode := m.precMode()
	grew := false

	for _, c := range statColumns {
		if w := len(c.cell(st, mode)); w > m.statW[c.Key] {
			m.statW[c.Key] = w
			grew = true
		}
	}

	if grew {
		used := m.rowFixedWidth()
		m.resW = max(m.colContentWidth()-used, minResultWidth)
		m = m.refreshSplitGrid()
	}

	return m
}

// padStat left-pads a stat header/cell to its column's computed width (statW), keeping
// the value right-aligned. A nil statW (a Model not built through recalcWidths) or a
// width not exceeding the rendered string is a no-op, so the fixed-width formatters
// still apply unchanged.
func (m Model) padStat(key, s string) string {
	if d := m.statW[key] - len(s); d > 0 {
		return strings.Repeat(" ", d) + s
	}

	return s
}

// statsHeader builds the statistics header from the visible columns. It also
// drives the width math in recalcWidths, so the header and each row stay aligned.
func (m Model) statsHeader() string {
	mode := m.precMode()

	var b strings.Builder

	for _, c := range statColumns {
		if m.columnVisible(c.Key) {
			b.WriteString(m.padStat(c.Key, c.header(mode)))
		}
	}

	return b.String()
}

// statsLine formats one row's visible numeric columns to match statsHeader,
// plus the two-space gap before the RESULT bar.
func (m Model) statsLine(st monitor.Stats) string {
	mode := m.precMode()

	var b strings.Builder

	for _, c := range statColumns {
		if m.columnVisible(c.Key) {
			b.WriteString(m.padStat(c.Key, c.cell(st, mode)))
		}
	}

	b.WriteString("  ")

	return b.String()
}
