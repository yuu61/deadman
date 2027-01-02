package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

var timelineKey = tea.KeyPressMsg{Code: 't', Text: "t"}

// every is n times from start on, gap apart.
func every(start time.Time, gap time.Duration, n int) []time.Time {
	times := make([]time.Time, n)
	for i := range times {
		times[i] = start.Add(time.Duration(i) * gap)
	}

	return times
}

// sentAt is a target's history of answered probes sent at times, oldest first.
func sentAt(times ...time.Time) monitor.Snapshot {
	target := monitor.NewTarget("row#1", "web", "192.0.2.1")
	for _, at := range times {
		target.Start(at)
		target.Consume(probe.SuccessResult(1))
	}

	return target.Snapshot()
}

// A mark stands between the results on either side of a boundary of the clock, and a minute's
// takes the place of the ten seconds' that falls on it. A mark that would follow nearly every
// result is left out.
func TestTimelineMarks(t *testing.T) {
	noon := time.Date(2027, time.January, 3, 12, 0, 0, 0, time.UTC)
	later := noon.Add(time.Hour)

	for name, c := range map[string]struct {
		times []time.Time
		width int
		want  string // newest first.
	}{
		"ten seconds":     {every(noon.Add(7*time.Second), time.Second, 6), 20, "___:___"},
		"a minute":        {every(noon.Add(-2*time.Second), time.Second, 4), 20, "__|__"},
		"both":            {every(noon.Add(-12*time.Second), time.Second, 13), 20, "_|__________:__"},
		"none crossed":    {every(noon, time.Second, 10), 20, "__________"},
		"not on the tick": {every(noon.Add(9400*time.Millisecond), 1100*time.Millisecond, 2), 20, "_:_"},
		"12 s apart":      {every(noon, 12*time.Second, 6), 20, "_|_____"},
		"10 s apart":      {every(noon, 10*time.Second, 7), 20, "_|______"},
		"2 min apart":     {every(noon, 2*time.Minute, 4), 20, "____"},
		"a pause":         {slices.Concat(every(noon, time.Second, 3), every(later, time.Second, 3)), 20, "___|___"},
		"cut at a mark":   {every(noon.Add(7*time.Second), time.Second, 6), 4, "___:"},
		"cut before it":   {every(noon.Add(7*time.Second), time.Second, 6), 3, "___"},
		"cut after it":    {every(noon.Add(7*time.Second), time.Second, 6), 5, "___:_"},
		"the clock set back": {
			[]time.Time{noon.Add(time.Second), noon.Add(2 * time.Second), noon.Add(-time.Second)}, 20, "_|__",
		},
		"one result": {[]time.Time{noon}, 20, "_"},
		"no result":  {nil, 20, ""},
	} {
		for _, profile := range []colorprofile.Profile{colorprofile.ASCII, colorprofile.TrueColor} {
			m := withColor(
				t,
				Model{scale: 10, bar: resultbar.BarASCII, timeline: true},
				profile,
				darkBackground,
			)
			m.resW = c.width

			bar := m.resultBar(sentAt(c.times...))
			if got := ansi.Strip(bar); got != c.want {
				t.Errorf("%s: bar = %q, want %q", name, got, c.want)
			}

			// A mark is never drawn in the color of the result before it.
			if m.colored &&
				strings.Count(
					bar,
					ansi.ResetStyle+tenSecondMark,
				) != strings.Count(
					c.want,
					tenSecondMark,
				) {
				t.Errorf("%s: a mark is colored: %q", name, bar)
			}

			m.timeline = false

			if got := ansi.Strip(m.resultBar(sentAt(c.times...))); strings.Trim(got, "_") != "" {
				t.Errorf("%s: bar %q has marks with the timeline off", name, got)
			}
		}
	}
}

// A failure that the marks push out of the bar does not mark the row either.
func TestTimelinePushesAFailureOut(t *testing.T) {
	noon := time.Date(2027, time.January, 3, 12, 0, 0, 0, time.UTC)
	target := monitor.NewTarget("row#1", "web", "192.0.2.1")

	for i, at := range every(noon.Add(9*time.Second), time.Second, 4) {
		target.Start(at)

		if i == 0 {
			target.Consume(probe.FailedResult())
		} else {
			target.Consume(probe.SuccessResult(1))
		}
	}

	for timeline, want := range map[bool]bool{false: true, true: false} {
		m := Model{scale: 10, timeline: timeline, resW: 4}
		bar, marked := m.resultBar(target.Snapshot()), m.failShown(target.Snapshot())

		if marked != want || strings.Contains(bar, "X") != want {
			t.Errorf(
				"timeline=%v: bar %q, failure shown = %v, want %v",
				timeline,
				bar,
				marked,
				want,
			)
		}
	}
}

// The file says whether the bars start with the marks; the key then decides, whatever a
// reload reads.
func TestTimelineDirectiveAndKey(t *testing.T) {
	src := sourceOf(manySpecs(1), testOptions{})
	src.cfg.Display = []config.Setting{config.Timeline(true)}

	m := openModel(t, testService(stubHost{}, src), testOptions{})
	if !m.timeline {
		t.Error("timeline on starts without the marks")
	}

	m, _ = drive(t, m, tea.WindowSizeMsg{Width: 120, Height: 20}, timelineKey, reloadMsg{})
	if m.timeline {
		t.Error("the reload brought back the marks that the key took away")
	}
}

// The header shows the time of the last tick, and asks for the next. A terminal too narrow
// for the date as well as the host facts leaves the date out.
func TestHeaderClock(t *testing.T) {
	opts := testOptions{Hostname: "noc", HostAddress: "192.0.2.9", Version: "v1"}
	m := newModel(t, manySpecs(1), opts)

	m, next := updateModel(t, m, clockMsg(time.Date(2027, time.January, 3, 9, 8, 7, 0, time.UTC)))
	if _, ok := next().(clockMsg); !ok {
		t.Error("the clock stops after one tick")
	}

	for width, want := range map[int]string{
		120: "2027-01-03 09:08:07  [ver v1]",
		50:  " 09:08:07  [ver v1]",
	} {
		_, view := drive(t, m, tea.WindowSizeMsg{Width: width, Height: 20})
		title := strings.TrimRight(ansi.Strip(lineWith(view, "From: noc (192.0.2.9) ")), " ")

		if !strings.HasSuffix(title, want) ||
			strings.Contains(title, "2027") != strings.Contains(want, "2027") {
			t.Errorf("%d columns: title %q, want it to end in %q", width, title, want)
		}
	}
}

// Init starts the clock beside the monitoring.
func TestInitStartsTheClock(t *testing.T) {
	m, _ := pacedModel(t, 1, testOptions{})

	batch, ok := m.Init()().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("Init starts %d commands, want the monitoring and the clock", len(batch))
	}

	if _, ok := batch[0]().(eventsReady); !ok {
		t.Error("Init does not start the monitoring first")
	}

	if _, ok := batch[1]().(clockMsg); !ok {
		t.Error("Init does not start the clock")
	}
}
