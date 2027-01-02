package tui

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/application/monitoring"
	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
)

// The lines of a config that raise a warning each, given a host that cannot serve them.
var (
	directLine  = config.Target{Name: "direct", Addr: "192.0.2.1", Params: probe.Direct{}}
	nexthopLine = config.Target{
		Name: "nexthop", Addr: "192.0.2.2",
		Params: probe.Nexthop{Gateway: netip.MustParseAddr("10.0.0.1")},
	}
	snmpLine = config.Target{
		Name: "core-sw1.example", Addr: "192.0.2.3",
		Params: probe.SNMP{Host: "agent.example", Community: "public"},
	}
	refusedLine = config.Malformed{Name: "bad", Addr: "192.0.2.4", Problem: "no relay"}
)

// warningText is the text of the warnings drawn on a screen, one string per warning, taken
// from between the keys line and the blank one before the column header.
func warningText(t *testing.T, m Model, view string) []string {
	t.Helper()

	var warnings []string

	for _, line := range strings.Split(view, "\n")[nonWarnLines-2 : m.fixedHeaderLines()-2] {
		if text, first := strings.CutPrefix(line, warningMark); first {
			warnings = append(warnings, text)
		} else if text, more := strings.CutPrefix(line, warningIndent); more && len(warnings) > 0 {
			warnings[len(warnings)-1] += " " + text
		} else {
			t.Fatalf("header line %q is no part of a warning:\n%s", line, view)
		}
	}

	return warnings
}

// Each warning says all it has to on an 80-column terminal: what an operator has to do about
// it comes last in most.
func TestWarningsAreShownInFullOn80Columns(t *testing.T) {
	longLog := textLog{
		dropped: true,
		err: errors.New(
			"open /var/log/deadman/2027-01/core-sw1.example.log: no space left on device",
		),
	}

	for name, c := range map[string]struct {
		host stubHost
		line config.Line
		log  monitoring.ResultLog
		err  error // of a reload.
		want []string
	}{
		"direct ICMP": {
			host: stubHost{noDirectICMP: true}, line: directLine,
			want: []string{"direct probes show ?", "`sysctl net.ipv4.ping_group_range`"},
		},
		"nexthop ICMP": {
			host: stubHost{noRawICMP: true}, line: nexthopLine,
			want: []string{"next-hop probes show ?", "ping_group_range does not help it)"},
		},
		"rp_filter": {
			host: stubHost{strictRPFilter: true}, line: nexthopLine,
			want: []string{"rp_filter to 2/loose or 0/off)"},
		},
		"snmp":   {line: snmpLine, want: []string{": core-sw1.example"}},
		"build":  {line: refusedLine, want: []string{"fix the config and reload (R)"}},
		"reload": {line: directLine, err: longLog.err, want: []string{"no space left on device"}},
		"log": {
			line: directLine, log: longLog,
			want: []string{"keep up with the probes", "no space left on device"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			src := sourceOf([]config.Line{c.line}, testOptions{})
			m := openModel(t, loggedService(c.host, src, c.log), testOptions{})
			m, view := drive(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})

			if c.log != nil {
				m, view = drive(t, m, success(1))
			}

			if src.err = c.err; c.err != nil {
				m, view = drive(t, m, reloadMsg{})
			}

			got := warningText(t, m, view)
			if !slices.Equal(got, m.warnings) || len(got) != len(c.want) {
				t.Fatalf("header says %q, want all of %q", got, m.warnings)
			}

			for i, want := range c.want {
				if !strings.HasSuffix(got[i], want) {
					t.Errorf("warning %q does not end in %q", got[i], want)
				}
			}
		})
	}
}

// A header too crowded to wrap every warning shows the start of each, so a long one never
// hides the ones after it, and marks the ones it cuts.
func TestCrowdedHeaderShowsEveryWarning(t *testing.T) {
	m := newModel(t, manySpecs(3), testOptions{Scale: 10})
	m.configWarns = []string{strings.Repeat("first ", 100), "second", strings.Repeat("third ", 20)}
	m.logError, m.logFailing = "disk full", true

	m, view := drive(t, m.composeWarnings(), tea.WindowSizeMsg{Width: 80, Height: 24})

	got := warningText(t, m, view)
	if len(got) != len(m.warnings) {
		t.Fatalf("header shows %d warnings, want %d:\n%s", len(got), len(m.warnings), view)
	}

	for i, cut := range []bool{true, false, true, false} {
		if whole := got[i] == strings.TrimSpace(m.warnings[i]); whole == cut {
			t.Errorf("warning %d is %q, want cut = %t", i, got[i], cut)
		}

		if strings.HasSuffix(got[i], cutMark) != cut {
			t.Errorf("warning %d ends %q, want a mark only if cut", i, got[i])
		}
	}

	if rows := m.fixedHeaderLines() - nonWarnLines; rows != m.warningRows() {
		t.Errorf("warnings take %d rows, want all %d they may", rows, m.warningRows())
	}
}

// Whatever the terminal's size, the warnings keep to their rows and to its width before the
// screen clips anything. One too narrow for a wide character beside the mark only must not
// stop the program.
func TestHeaderWarningsFitAnyTerminal(t *testing.T) {
	m := newModel(t, manySpecs(3), testOptions{Scale: 10})
	m.configWarns = []string{
		"probe=snmp: トウキョウコアスイッチ, オオサカエッジルータ",
		strings.Repeat("x", 300),
		"short",
		"",
	}
	m = m.composeWarnings()

	for width := range 120 {
		for _, height := range []int{0, 1, nonWarnLines, 8, 9, 10, 11, 24} {
			m, _ = drive(t, m, tea.WindowSizeMsg{Width: width, Height: height})

			lines := m.headerWarnings()
			if height > 0 && len(lines) > max((height-nonWarnLines)/2, 1) {
				t.Fatalf("%dx%d: %d warning lines: %q", width, height, len(lines), lines)
			}

			for _, line := range lines {
				w := lipgloss.Width(line)
				if width >= len(warningMark)+2 && w > width {
					t.Fatalf("%dx%d: line %q is %d cells wide", width, height, line, w)
				}
			}
		}
	}
}

func TestWrapWords(t *testing.T) {
	for _, c := range []struct {
		text  string
		width int
		want  []string
	}{
		{"one two", 7, []string{"one two"}},
		{"one two", 6, []string{"one", "two"}},
		{"see core-sw1 now", 9, []string{"see", "core-sw1", "now"}},
		{"open /var/log/x failed", 6, []string{"open", "/var/l", "og/x", "failed"}},
		{"コア エッジイチ", 5, []string{"コア", "エッ", "ジイ", "チ"}},
		{"", 5, []string{""}},
	} {
		if got := wrapWords(c.text, c.width); !slices.Equal(got, c.want) {
			t.Errorf("wrapWords(%q, %d) = %q, want %q", c.text, c.width, got, c.want)
		}
	}
}

// A warning that is worded anew may take more lines than before, which leaves the targets
// fewer rows. Here nine of them stop fitting: three columns become four, and the bars narrow.
func TestLongerWarningRecomputesTheLayout(t *testing.T) {
	log := &textLog{err: errors.New("disk full")}
	m := openModel(
		t,
		loggedService(stubHost{}, sourceOf(manySpecs(9), testOptions{}), log),
		testOptions{Cols: 4},
	)

	width := 4*m.recalcWidths().minColumnWidth() + 3*colGutterWidth
	size := tea.WindowSizeMsg{Width: width, Height: nonWarnLines + 1 + 3}

	m, _ = drive(t, m, size, success(1))
	if got := m.scrollMetrics(); got.cols != 3 || got.active {
		t.Fatalf("viewport %+v, want three columns that fit", got)
	}

	log.err = errors.New(strings.Repeat("disk ", width/len("disk ")) + "full")

	m, _ = drive(t, m, answer{row: 1, res: probe.SuccessResult(1)})
	if got := m.scrollMetrics(); got.cols != 4 || !got.active {
		t.Fatalf("viewport %+v after the warning grew, want four columns that scroll", got)
	}

	if want := m.recalcWidths(); m.resW != want.resW {
		t.Errorf("bar is %d cells wide, want %d", m.resW, want.resW)
	}
}

// The first warning the log raises takes a line from the targets, as a longer one does: nine
// of them stop fitting in three columns.
func TestFirstLogWarningRecomputesTheLayout(t *testing.T) {
	for name, log := range map[string]textLog{
		"dropped": {dropped: true},
		"failing": {err: errors.New("disk full")},
	} {
		t.Run(name, func(t *testing.T) {
			m := openModel(
				t,
				loggedService(stubHost{}, sourceOf(manySpecs(9), testOptions{}), log),
				testOptions{Cols: 4},
			)

			width := 4*m.recalcWidths().minColumnWidth() + 3*colGutterWidth

			m, _ = drive(t, m, tea.WindowSizeMsg{Width: width, Height: nonWarnLines + 3})
			if got := m.scrollMetrics(); got.cols != 3 || got.active {
				t.Fatalf("viewport %+v, want three columns that fit", got)
			}

			// updateModel checks the layout that the answer leaves.
			m, _ = drive(t, m, success(1))
			if got := m.scrollMetrics(); got.cols != 4 || !got.active {
				t.Fatalf("viewport %+v after the warning, want four columns that scroll", got)
			}
		})
	}
}

// textLog is a ResultLog in the failure err, which drops every line when dropped is set.
type textLog struct {
	dropped bool
	err     error
}

func (textLog) SetRows([]string)                      {}
func (l textLog) Log(monitor.Reading, time.Time) bool { return !l.dropped }
func (l textLog) Err() error                          { return l.err }
