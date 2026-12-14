package tui

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/domain/probe"
)

const (
	sgrUnderline = "\x1b[4m"
	sgrBold      = "\x1b[1m"
)

// TestRecentFailureMark checks how a row's name shows its state: a target answering
// with a failure still in its bar has its name underlined (the text only, not the
// padding), one not answering is bold instead, and a clean one is plain.
func TestRecentFailureMark(t *testing.T) {
	specs := []config.Line{
		config.Target{Name: "alpha", Addr: "203.0.113.7", Params: probe.Direct{}},
	}

	cases := []struct {
		name      string
		results   []tea.Msg
		underline bool
		bold      bool
	}{
		{
			"clean",
			[]tea.Msg{success(1), success(1)},
			false,
			false,
		},
		{
			"answering_again",
			[]tea.Msg{success(1), failure(), success(1)},
			true,
			false,
		},
		{
			"not_answering",
			[]tea.Msg{success(1), failure()},
			false,
			true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newModel(t, specs, testOptions{Scale: 10})
			m = withColor(t, m, colorprofile.ANSI, darkBackground)
			m, _ = drive(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
			_, out := drive(t, m, c.results...)

			row := lineWith(out, "203.0.113.7")

			underlined := strings.Contains(row, sgrUnderline+"alpha"+ansi.ResetStyle)
			if underlined != c.underline {
				t.Errorf("name underlined = %v, want %v\n---\n%q", underlined, c.underline, row)
			}

			if got := strings.HasPrefix(row, sgrBold); got != c.bold {
				t.Errorf("row bold = %v, want %v\n---\n%q", got, c.bold, row)
			}
		})
	}
}

// TestRowEmphasisWithoutColor checks NO_COLOR (the Ascii profile) keeps the row
// emphasis, which is not color: the underline of a target answering again and the bold
// of one not answering. The row asks for no color at all.
func TestRowEmphasisWithoutColor(t *testing.T) {
	specs := []config.Line{
		config.Target{Name: "alpha", Addr: "203.0.113.7", Params: probe.Direct{}},
		config.Target{Name: "beta", Addr: "203.0.113.8", Params: probe.Direct{}},
	}
	m := newModel(t, specs, testOptions{Scale: 10})
	m = withColor(t, m, colorprofile.ASCII, darkBackground)
	_, out := drive(t, m,
		tea.WindowSizeMsg{Width: 120, Height: 40},
		// The rows are probed in turn: alpha answers again after a failure, beta fails.
		success(1), answer{row: 1, res: probe.FailedResult()},
		failure(), answer{row: 1, res: probe.FailedResult()},
		success(1),
	)

	sgr := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	allowed := map[string]bool{sgrUnderline: true, sgrBold: true, ansi.ResetStyle: true}

	for _, addr := range []string{"203.0.113.7", "203.0.113.8"} {
		for _, seq := range sgr.FindAllString(lineWith(out, addr), -1) {
			if !allowed[seq] {
				t.Errorf("row %s asks for %q without color", addr, seq)
			}
		}
	}

	alpha := lineWith(out, "203.0.113.7")
	if !strings.Contains(alpha, sgrUnderline+"alpha"+ansi.ResetStyle) {
		t.Errorf("a target answering again should keep its underline\n---\n%q", alpha)
	}

	if row := lineWith(out, "203.0.113.8"); !strings.HasPrefix(row, sgrBold) {
		t.Errorf("a target not answering should stay bold\n---\n%q", row)
	}
}

// TestRecentFailureMarkClearsWhenScrolledOut checks the mark follows the bar as drawn:
// once enough successes push the failure past the bar's width, the name is plain again,
// although the failure is still in the retained history.
func TestRecentFailureMarkClearsWhenScrolledOut(t *testing.T) {
	specs := []config.Line{
		config.Target{Name: "alpha", Addr: "203.0.113.7", Params: probe.Direct{}},
	}
	m := newModel(t, specs, testOptions{Scale: 10})
	m = withColor(t, m, colorprofile.ANSI, darkBackground)
	m, _ = drive(t, m, tea.WindowSizeMsg{Width: 80, Height: 40}, failure())

	for range m.resW - 1 {
		m, _ = drive(t, m, success(1))
	}

	if row := lineWith(m.screen(), "203.0.113.7"); !strings.Contains(row, sgrUnderline) {
		t.Fatalf("failure at the bar's last cell should still mark the name\n---\n%q", row)
	}

	m, out := drive(t, m, success(1))
	if row := lineWith(out, "203.0.113.7"); strings.Contains(row, sgrUnderline) {
		t.Errorf("failure scrolled out of the bar should clear the mark\n---\n%q", row)
	}

	if n := snapshotAt(t, m, 0).Len(); n <= m.resW {
		t.Errorf("history holds %d results, want more than the bar's %d", n, m.resW)
	}
}

// TestRecentFailureMarkMovesWithHiddenColumns checks the underline goes to the first
// shown identity column, so hiding HOSTNAME (then ADDRESS) moves it rather than
// dropping it, and hiding all three draws the row without it.
func TestRecentFailureMarkMovesWithHiddenColumns(t *testing.T) {
	specs := []config.Line{
		config.Target{Name: "alpha", Addr: "203.0.113.7", Params: probe.Direct{}},
	}

	cases := []struct {
		name   string
		hidden map[string]bool
		want   string // the underlined text, "" for none.
	}{
		{"host_shown", nil, "alpha"},
		{"host_hidden", map[string]bool{colHost: false}, "203.0.113.7"},
		{"host_addr_hidden", map[string]bool{colHost: false, colAddr: false}, "direct"},
		{"all_hidden", map[string]bool{colHost: false, colAddr: false, colVia: false}, ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newModel(t, specs, testOptions{Scale: 10, Columns: c.hidden})
			m = withColor(t, m, colorprofile.ANSI, darkBackground)
			m, out := drive(t, m,
				tea.WindowSizeMsg{Width: 120, Height: 40},
				success(1), failure(), success(1),
			)

			// The only target row is the last line; with every identity column hidden
			// there is no text of its own to find it by.
			row := out[strings.LastIndexByte(out, '\n')+1:]
			if c.want == "" {
				if strings.Contains(row, sgrUnderline) {
					t.Errorf("no identity column shown, want no underline\n---\n%q", row)
				}

				return
			}

			if !strings.Contains(row, sgrUnderline+c.want+ansi.ResetStyle) {
				t.Errorf("want %q underlined (via %q)\n---\n%q", c.want, rowLabel(m.rows()[0]), row)
			}

			if n := strings.Count(row, sgrUnderline); n != 1 {
				t.Errorf("underline count = %d, want 1\n---\n%q", n, row)
			}
		})
	}
}
