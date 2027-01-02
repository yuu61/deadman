package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/application/monitoring"
	"github.com/yuu61/deadman/internal/domain/probe"
)

func updateModel(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()

	model, cmd := m.Update(msg)

	next, ok := model.(Model)
	if !ok {
		t.Fatalf("unexpected model %T", model)
	}

	return next, cmd
}

// deliver runs a command of the model to its end outside the model's program, and has
// Update take its event. The command's own message will not do: it is nil while an
// eventsReady is under way in the program.
func deliver(t *testing.T, m Model, cmd tea.Cmd) (Model, tea.Cmd) {
	t.Helper()
	cmd()

	return updateModel(t, m, eventsReady{})
}

func TestReloadPreparationDoesNotBlockUpdates(t *testing.T) {
	for _, phase := range []string{"load", "build"} {
		t.Run(phase, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			defer close(release)
			// Use a separate signal so the blocked command can be released before
			// assertions without leaving a worker behind on a failing test.
			proceed := make(chan struct{})
			block := func() {
				close(started)

				select {
				case <-proceed:
				case <-release:
				}
			}
			spec := config.Target{Name: "kept", Addr: "192.0.2.1", Params: probe.Direct{}}
			reads := 0
			scripted := newReplies()
			svc := monitoring.NewService(monitoring.Ports{
				NewPinger: func(s probe.Plan, _ string) (probe.Pinger, error) {
					if phase == "build" && s.Destination().String() == "192.0.2.2" {
						block()
					}

					return scripted.pinger(s, "")
				},
				LoadConfig: func(context.Context) (config.Config, error) {
					// The first read opens the session; only the reload's reread blocks.
					reads++
					if reads == 1 {
						return config.Config{Lines: []config.Line{spec}}, nil
					}

					if phase == "load" {
						block()
					}

					return config.Config{
						Lines: []config.Line{
							spec,
							config.Target{Name: "new", Addr: "192.0.2.2", Params: probe.Direct{}},
						},
					}, nil
				},
				Host: stubHost{},
				Wait: noWait,
			})
			scripts.Store(svc, scripted)
			m := openModel(t, svc, testOptions{Scale: 10})
			m, command := updateModel(t, m, reloadMsg{})

			reloaded := make(chan struct{})
			go func() {
				defer close(reloaded)

				command()
			}()

			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("reload did not start")
			}

			m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: 100, Height: 20})
			m, _ = updateModel(t, m, tea.KeyPressMsg{Code: 'p', Text: "p"})

			m, _ = drive(t, m, success(5))
			if m.width != 100 || m.precIdx != 1 || snapshotAt(t, m, 0).Snt != 1 {
				t.Fatal("UI and monitoring did not progress during reload")
			}

			close(proceed)

			select {
			case <-reloaded:
			case <-time.After(time.Second):
				t.Fatal("reload command did not finish")
			}

			m, next := updateModel(t, m, eventsReady{})
			if len(m.rows()) != 2 || snapshotAt(t, m, 0).Snt != 1 ||
				m.precIdx != 1 {
				t.Fatal("reload lost live history or view preferences")
			}

			// The replacement goes on monitoring the carried row. (That the old
			// generation's timers and results are discarded is the session's contract,
			// tested in monitoring.)
			programOf(t, m).run(next)

			if m, _ = drive(t, m, success(9)); snapshotAt(t, m, 0).Snt != 2 {
				t.Fatal("the replacement did not go on monitoring the carried row")
			}
		})
	}
}

// closeCounter is a never-replying adapter that counts how often it is released.
type closeCounter struct {
	closed   atomic.Int32
	released chan struct{} // closed by the first release.
}

func newCloseCounter() *closeCounter { return &closeCounter{released: make(chan struct{})} }

func (*closeCounter) Send(context.Context) probe.Result { return probe.FailedResult() }
func (c *closeCounter) Close() {
	if c.closed.Add(1) == 1 {
		close(c.released)
	}
}

// A real Bubble Tea program drops command results after quitting. Cleanup must not
// require another Update, unlike a test that manually delivers the late completion.
func TestProgramExitReleasesUndeliveredReload(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)

	proceed := make(chan struct{})
	adapter := newCloseCounter()
	reads := 0
	svc := monitoring.NewService(monitoring.Ports{
		NewPinger: func(probe.Plan, string) (probe.Pinger, error) {
			close(started)

			select {
			case <-proceed:
			case <-release:
			}

			return adapter, nil
		},
		LoadConfig: func(context.Context) (config.Config, error) {
			// The first read opens an empty session; the reload builds one adapter.
			reads++
			if reads == 1 {
				return config.Config{}, nil
			}

			return config.Config{
				Lines: []config.Line{
					config.Target{Name: "late", Addr: "192.0.2.1", Params: probe.Direct{}},
				},
			}, nil
		},
		Host: stubHost{},
	})
	m := idleModel(t, svc, testOptions{})
	program := tea.NewProgram(m, tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutRenderer(), tea.WithoutSignalHandler())
	t.Cleanup(program.Kill)

	done := make(chan error, 1)
	exited := make(chan struct{})

	go func() {
		_, err := program.Run()

		close(exited)

		m.Close() // cmd/deadman's run also closes the model after Program.Run.

		done <- err
	}()

	program.Send(reloadMsg{})

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("reload did not start")
	}

	program.Quit()

	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("program did not exit")
	}

	select {
	case err := <-done:
		t.Fatalf("model closed before the pending reload finished: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(proceed)

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("model did not finish cleanup")
	}

	select {
	case <-adapter.released:
	default:
		t.Fatal("undelivered reload retained its adapter")
	}
}

// countingService is testService whose every built adapter is a closeCounter, recorded in
// build order.
func countingService(src *testSource) (*monitoring.Service, *[]*closeCounter) {
	var built []*closeCounter

	svc := monitoring.NewService(monitoring.Ports{
		NewPinger: func(probe.Plan, string) (probe.Pinger, error) {
			p := newCloseCounter()
			built = append(built, p)

			return p, nil
		},
		LoadConfig: src.load,
		Host:       stubHost{},
	})

	return svc, &built
}

func TestReloadAppliesOnlyLatestRequest(t *testing.T) {
	src := &testSource{} // the session opens with no targets, so no adapter is built.
	svc, built := countingService(src)
	m := idleModel(t, svc, testOptions{})

	src.cfg = config.Config{
		Lines: []config.Line{config.Target{Name: "old", Addr: "192.0.2.1", Params: probe.Direct{}}},
	}
	m, firstCommand := updateModel(t, m, reloadMsg{})
	firstCommand()

	first := m.inbox.take() // delivered only after the second.
	src.cfg = config.Config{
		Lines: []config.Line{config.Target{Name: "new", Addr: "192.0.2.2", Params: probe.Direct{}}},
	}
	m, secondCommand := updateModel(t, m, reloadMsg{})
	m, _ = deliver(t, m, secondCommand)

	late, next := m.handleMonitoring(first)

	m = asModel(t, late)
	if snapshotAt(t, m, 0).Name != "new" || next != nil {
		t.Fatal("older completion replaced the latest config")
	}

	superseded, applied := (*built)[0], (*built)[1]

	// The second request ended the first one's context, which releases its adapter on a
	// goroutine of its own, so the late completion can be handled before that is done.
	select {
	case <-superseded.released:
	case <-time.After(time.Second):
		t.Fatal("the superseded reload kept its adapter")
	}

	// The applied one stays open for the running session.
	if superseded.closed.Load() != 1 || applied.closed.Load() != 0 {
		t.Fatalf("closed: superseded=%d applied=%d, want 1 and 0",
			superseded.closed.Load(), applied.closed.Load())
	}
}

func TestFailedReloadKeepsSessionRunning(t *testing.T) {
	src := sourceOf(
		[]config.Line{config.Target{Name: "kept", Addr: "192.0.2.1", Params: probe.Direct{}}},
		testOptions{},
	)
	m := openModel(t, testService(stubHost{}, src), testOptions{Async: true})

	// Once the row's probe waits for its reply, only the reload has an event to deliver.
	m, _ = drive(t, m, until(func(m Model) bool { return slices.Contains(m.inflight, true) }))

	src.err = errNoConfig
	m, command := updateModel(t, m, reloadMsg{})

	m, next := deliver(t, m, command)
	if next != nil || !strings.Contains(strings.Join(m.warnings, " "), "reload failed") {
		t.Fatal("failed reload disrupted monitoring or hid its error")
	}

	m, _ = drive(t, m, success(5))
	if snapshotAt(t, m, 0).Snt != 1 {
		t.Fatal("monitoring stopped after failed reload")
	}
}

func TestCloseCancelsReplacementAndIgnoresReloadCompletion(t *testing.T) {
	src := sourceOf(
		[]config.Line{config.Target{Name: "h", Addr: "192.0.2.1", Params: probe.Direct{}}},
		testOptions{},
	)
	svc, built := countingService(src)
	m := idleModel(t, svc, testOptions{})
	original := m // run's deferred Close holds this copy throughout the program.
	m, command := updateModel(t, m, reloadMsg{})
	m, _ = deliver(t, m, command)
	m, command = updateModel(t, m, reloadMsg{})
	command() // prepared before the program exits, delivered after.

	original.Close()

	if _, ok := m.session.Start()(); ok {
		t.Fatal("Close did not cancel the replacement generation")
	}

	rows := m.rows()

	m, next := updateModel(t, m, eventsReady{})
	if len(m.rows()) != len(rows) || next != nil {
		t.Fatal("reload completion revived a closed model")
	}

	if last := (*built)[len(*built)-1]; last.closed.Load() != 1 {
		t.Fatalf("a completion after Close released its adapter %d times, want 1",
			last.closed.Load())
	}
}

// The spinner steps once per sync pass (at its start) and twice per async pass (start
// and completion). The session reports completion in both modes; the step is the TUI's.
func TestSpinnerStepsPerRound(t *testing.T) {
	for _, c := range []struct {
		async bool
		want  int
	}{{false, 1}, {true, 2}} {
		m := newModel(
			t,
			[]config.Line{config.Target{Name: "h", Addr: "192.0.2.1", Params: probe.Direct{}}},
			testOptions{Async: c.async},
		)

		// The round starts, probes its one target and completes; the pump stops at the
		// result, leaving the next round unstarted.
		m, _ = drive(t, m, success(5))

		if snapshotAt(t, m, 0).Snt != 1 || m.tick != c.want {
			t.Errorf("async=%v: after one pass Snt=%d tick=%d, want 1 and %d",
				c.async, snapshotAt(t, m, 0).Snt, m.tick, c.want)
		}
	}
}

// A failed reload adds a header line, and the next applied one takes it away: the layout
// (the columns the height fits, the result bar's width, the scroll position) must follow
// either, as it does a resize.
func TestFailedReloadRecomputesTheLayout(t *testing.T) {
	// Twenty-one rows just fit three columns of seven, so one header line more makes the
	// list scroll.
	opts := testOptions{
		Scale:   10,
		Cols:    3,
		Columns: map[string]bool{"MIN": false, "MAX": false, "VIA": false},
	}

	m := sizedModel(t, 21, opts, 320, 12)
	if vp := m.scrollMetrics(); vp.active || vp.cols != 3 {
		t.Fatalf("staged viewport %+v, want three columns that fit", vp)
	}

	m = m.showReload(monitoring.ReloadFailed{Reason: "gone"})

	vp := m.scrollMetrics()
	if want := m.recalcWidths(); !vp.active || m.resW != want.resW {
		t.Fatalf("after a failed reload viewport=%+v resW=%d, want a scrolling list and %d",
			vp, m.resW, want.resW)
	}

	m, _ = drive(t, m.scroll("G"), reloadMsg{})
	if vp = m.scrollMetrics(); vp.active || m.scrollTop != 0 {
		t.Fatalf("after an applied reload viewport=%+v top=%d, want the whole list",
			vp, m.scrollTop)
	}
}

// A reload that cannot read the config goes on with the rows it has, so the warnings
// about them still hold: the failure adds its line to them rather than replacing them.
// The next applied reload takes the failure away.
func TestFailedReloadKeepsTheConfigWarnings(t *testing.T) {
	lines := []config.Line{
		config.Target{Name: "h", Addr: "192.0.2.1", Params: probe.Direct{}},
		config.Malformed{Name: "bad", Addr: "192.0.2.2", Problem: "no relay"},
	}
	src := sourceOf(lines, testOptions{})
	m := openModel(t, testService(stubHost{noDirectICMP: true}, src), testOptions{})
	m, _ = drive(t, m, tea.WindowSizeMsg{Width: 160, Height: 30})

	standing := slices.Clone(m.warnings)
	if len(standing) != 3 {
		t.Fatalf(
			"warnings = %q, want the ICMP diagnosis, its remedy and the build failure",
			standing,
		)
	}

	// Failing again replaces the failure's line; it does not pile up.
	for _, reason := range []string{"gone", "denied"} {
		src.err = errors.New(reason)

		var view string

		m, view = drive(t, m, reloadMsg{})

		want := append([]string{reloadFailedLine(reason)}, standing...)
		if !slices.Equal(m.warnings, want) {
			t.Fatalf("warnings after a failed reload = %q, want %q", m.warnings, want)
		}

		if !strings.Contains(view, "setcap") || !strings.Contains(view, reloadFailedLine(reason)) {
			t.Fatalf("view lacks the remedy or the failure:\n%s", view)
		}
	}

	src.err = nil

	m, _ = drive(t, m, reloadMsg{})
	if !slices.Equal(m.warnings, standing) {
		t.Fatalf("warnings after an applied reload = %q, want %q", m.warnings, standing)
	}

	// The file no longer has the row that did not build, so neither do the warnings.
	src.cfg.Lines = lines[:1]

	m, _ = drive(t, m, reloadMsg{})
	if want := standing[:2]; !slices.Equal(m.warnings, want) {
		t.Fatalf("warnings after the row was fixed = %q, want %q", m.warnings, want)
	}
}

// The failure answers the operator's key press, so a header too short for every warning
// still shows it, whatever the config has to say.
func TestFailedReloadIsShownOnAShortTerminal(t *testing.T) {
	// Up to eight rows leave the warnings a single line.
	for height := nonWarnLines + 1; height <= 12; height++ {
		m := sizedModel(t, 3, testOptions{Scale: 10}, 160, height)

		for i := range 12 {
			m.configWarns = append(m.configWarns, fmt.Sprintf("warning %d", i))
		}

		m = m.showReload(monitoring.ReloadFailed{Reason: "gone"})
		if view := m.screen(); !strings.Contains(view, reloadFailedLine("gone")) {
			t.Errorf("height %d: view lacks the failure:\n%s", height, view)
		}
	}
}

// The only warning line of a small terminal cuts a warning that is wider than it, so the
// number beside the warning leaves room for what it says.
func TestFailedReloadIsShownOnASmallTerminal(t *testing.T) {
	const width = len("! 1/2: reload failed...")

	m := sizedModel(t, 3, testOptions{Scale: 10}, width, nonWarnLines+3)
	m.configWarns = []string{"warning"}

	m = m.showReload(monitoring.ReloadFailed{Reason: "gone"})

	for line := range strings.Lines(m.screen()) {
		if strings.Contains(ansi.Truncate(line, width, ""), "reload failed") {
			return
		}
	}

	t.Errorf("the first %d columns lack the failure:\n%s", width, m.screen())
}
