package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"

	"github.com/yuu61/deadman/internal/application/config"
)

// go-runewidth counts East Asian Ambiguous characters as two cells in a CJK locale, while
// the renderer counts them as one. The columns must follow the renderer in any locale, so
// a name, an address or a VIA label holding such characters shifts nothing after it.
func TestAmbiguousWidthNamesKeepTheColumns(t *testing.T) {
	// What go-runewidth itself sets at start under LANG=ja_JP.UTF-8.
	locale := runewidth.DefaultCondition.EastAsianWidth
	runewidth.DefaultCondition.EastAsianWidth = true

	t.Cleanup(func() { runewidth.DefaultCondition.EastAsianWidth = locale })

	names := []string{"tokyo-osaka", "トウキョウ→オオサカ", "DC①※★", "オオサカ", strings.Repeat("→", 25)}

	lines := make([]config.Line, 0, len(names)+1)
	for _, name := range names {
		lines = append(lines, config.Malformed{Name: name, Addr: "192.0.2.1", Problem: "bad"})
	}

	lines = append(lines, config.Malformed{Name: "h", Addr: "※192.0.2.1", Problem: "bad"})

	m, view := drive(
		t,
		newModel(t, lines, testOptions{}),
		tea.WindowSizeMsg{Width: 160, Height: 40},
	)

	cellOf := func(line, sub string) int {
		before, _, found := strings.Cut(line, sub)
		if !found {
			t.Fatalf("no %q in %q", sub, line)
		}

		return lipgloss.Width(before)
	}

	header := lineWith(view, "HOSTNAME")
	address, result := cellOf(header, "ADDRESS"), cellOf(header, "RESULT")

	rows := strings.Split(view, "\n")[m.fixedHeaderLines():]
	if len(rows) != len(lines) {
		t.Fatalf("view shows %d rows, want %d:\n%s", len(rows), len(lines), view)
	}

	for i, row := range rows {
		shown := "192.0.2.1"
		if i == len(names) {
			shown = "※192.0.2.1"
		}

		if got := cellOf(row, shown); got != address {
			t.Errorf("address starts at cell %d, want %d: %q", got, address, row)
		}

		if got := cellOf(row, "X "); got != result {
			t.Errorf("result starts at cell %d, want %d: %q", got, result, row)
		}
	}

	assertNoLineExceedsWidth(t, view, 160)
}
