package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yuu61/deadman/internal/application/config"
)

var compactKey = tea.KeyPressMsg{Code: 'c', Text: "c"}

// The compact header is one line besides the column header, and says what a reader of the
// screen alone needs: where it is from, how to read the bars, and the version. Folding it
// gives its rows to the targets, and keeps the end of a scrolled list in place.
func TestCompactHeader(t *testing.T) {
	const freed = nonWarnLines - compactNonWarnLines

	opts := testOptions{
		Scale:       10,
		Cols:        2,
		Hostname:    "noc",
		HostAddress: "192.0.2.9",
		Version:     "v1",
	}
	m := sizedModel(t, 60, opts, 320, 20)
	m, full := drive(t, m, tea.KeyPressMsg{Code: 'G', Text: "G"})
	before := m.scrollMetrics()

	m, view := drive(t, m, compactKey)

	lines := strings.Split(ansi.Strip(view), "\n")
	for _, want := range []string{"From: noc (192.0.2.9)", "RTT Scale 10ms.", "cols 2/2", "[ver v1]"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("compact header %q lacks %q", lines[0], want)
		}
	}

	if !strings.Contains(lines[1], "HOSTNAME") || strings.Contains(view, "Keys:") {
		t.Errorf("the column header does not follow the compact header:\n%s", view)
	}

	after := m.scrollMetrics()
	if after.perCol != before.perCol+freed || after.top != after.maxTop ||
		!strings.Contains(view, manyName(59)) {
		t.Errorf(
			"viewport %+v after %+v, want %d more rows and still the end",
			after,
			before,
			freed,
		)
	}

	_, unfolded := drive(t, m, compactKey)
	if !strings.Contains(unfolded, "Keys:") ||
		strings.Count(unfolded, "\n") != strings.Count(full, "\n") {
		t.Errorf("unfolding did not bring the header back:\n%s", unfolded)
	}
}

// The header that is folded keeps its warnings: they tell of a config or a log in trouble.
func TestCompactHeaderKeepsTheWarnings(t *testing.T) {
	lines := append(
		manySpecs(3),
		config.Malformed{Name: "bad", Addr: "192.0.2.99", Problem: "no relay"},
	)
	m := newModel(t, lines, testOptions{})

	m, view := drive(t, m, tea.WindowSizeMsg{Width: 160, Height: 12}, compactKey)
	if len(m.warnings) != 1 || !strings.Contains(strings.Split(view, "\n")[1], m.warnings[0]) {
		t.Errorf("the second line is not the warning %q:\n%s", m.warnings, view)
	}
}

// The rows that folding frees go to the targets, not to warnings that had been cut short.
func TestCompactHeaderGivesItsRowsToTheTargets(t *testing.T) {
	for _, height := range []int{12, 16, 20} {
		m := sizedModel(t, 60, testOptions{}, 160, height)
		m.warnings = slices.Repeat([]string{"a warning"}, 10)
		m, _ = drive(t, m, tea.WindowSizeMsg{Width: 160, Height: height})
		before, warned := m.scrollMetrics().perCol, len(m.headerWarnings())

		m, _ = drive(t, m, compactKey)
		if got := m.scrollMetrics().perCol; got != before+nonWarnLines-compactNonWarnLines ||
			len(m.headerWarnings()) != warned {
			t.Errorf("height %d: %d rows of targets and %d of warnings after %d and %d",
				height, got, len(m.headerWarnings()), before, warned)
		}
	}
}

// The file says how the header starts; the key then decides, whatever a reload reads.
func TestCompactHeaderDirective(t *testing.T) {
	src := sourceOf(manySpecs(3), testOptions{})
	src.cfg.Display = []config.Setting{config.CompactHeader(true)}

	m := openModel(t, testService(stubHost{}, src), testOptions{})

	m, view := drive(t, m, tea.WindowSizeMsg{Width: 160, Height: 20})
	if strings.Contains(view, "Keys:") {
		t.Errorf("compact_header on shows the full header:\n%s", view)
	}

	_, view = drive(t, m, compactKey, reloadMsg{})
	if !strings.Contains(view, "Keys:") {
		t.Errorf("the reload folded the header that the key unfolded:\n%s", view)
	}
}

// A terminal too narrow for the whole line clips the host facts, not what the rest of the
// screen cannot be read without. On any size the layout fits, which drive checks.
func TestCompactHeaderOnSmallTerminals(t *testing.T) {
	opts := testOptions{
		Async:    true,
		Scale:    10,
		Hostname: strings.Repeat("h", 40),
		Version:  "v1.2.3",
	}

	m := newModel(t, manySpecs(10), opts)
	m, view := drive(t, m, compactKey, tea.WindowSizeMsg{Width: 50, Height: 10})

	first := strings.TrimRight(ansi.Strip(strings.Split(view, "\n")[0]), " ")
	if !strings.Contains(first, "RTT Scale 10ms.") || !strings.HasSuffix(first, "[ver v1.2.3]") {
		t.Errorf("compact header %q lost the scale or the version", first)
	}

	for width := 1; width <= 160; width += 9 {
		for height := 1; height <= 12; height++ {
			_, view := drive(t, m, tea.WindowSizeMsg{Width: width, Height: height})

			name := fmt.Sprintf("%dx%d", width, height)
			if lines := strings.Count(view, "\n") + 1; lines > height {
				t.Errorf("%s: rendered %d lines", name, lines)
			}

			if height > compactNonWarnLines && !strings.Contains(view, "h0") && width >= 9 {
				t.Errorf("%s: no target on the screen:\n%s", name, view)
			}
		}
	}
}
