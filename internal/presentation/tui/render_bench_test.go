package tui

import (
	"context"
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/application/monitoring"
	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
)

// Cover both long same-level runs and a separate style for every cell.
func BenchmarkResultBar(b *testing.B) {
	for _, profile := range []colorprofile.Profile{colorprofile.ASCII, colorprofile.TrueColor} {
		for _, logIdx := range []int{0, 1} {
			for _, failureEvery := range []int{0, 2} {
				name := fmt.Sprintf(
					"%s/log=%d/alternating=%t",
					profile.String(),
					logIdx,
					failureEvery > 0,
				)
				b.Run(name, func(b *testing.B) {
					m := withColor(b, Model{scale: 10, logIdx: logIdx}, profile, darkBackground)
					m.resW = resultHistoryCap
					snapshot := benchmarkHistory(failureEvery)

					b.ReportAllocs()

					for b.Loop() {
						m.resultBar(snapshot)
					}
				})
			}
		}
	}
}

// A full visible table measures whether bar changes help the complete redraw too.
func BenchmarkView(b *testing.B) {
	for _, profile := range []colorprofile.Profile{colorprofile.ASCII, colorprofile.TrueColor} {
		b.Run(profile.String(), func(b *testing.B) {
			m := withColor(b, Model{
				width: 200, height: 40,
				scale: 10, cols: 1,
			}, profile, darkBackground)

			plan, err := probe.Compile(probe.Spec{Addr: "192.0.2.1", Params: probe.Direct{}})
			if err != nil {
				b.Fatal(err)
			}

			for i := range 24 {
				snapshot := benchmarkHistory(2 * ((i + 1) % 2))
				snapshot.Name, snapshot.Addr = fmt.Sprintf("host-%d", i), "192.0.2.1"
				m.lines = append(m.lines, monitoring.Monitored{Target: snapshot, Plan: plan})
				m.labels = append(m.labels, "icmp")
			}

			m = m.measureColumns().arrange()

			b.ReportAllocs()

			for b.Loop() {
				m.screen()
			}
		})
	}
}

// The header's warnings are wrapped on every redraw, and for every count of its lines.
func BenchmarkWarningsView(b *testing.B) {
	m := withColor(b, Model{
		width: 80, height: 40,
		scale: 10, cols: 1,
		configWarns: diagnosticLines([]monitoring.Diagnostic{
			monitoring.DirectICMPUnavailable{Platform: probe.OSLinux},
			monitoring.NexthopICMPUnavailable{Platform: probe.OSLinux},
			monitoring.StrictRPFilter{},
			monitoring.SNMPDeprecated{Targets: []string{"core-sw1", "core-sw2", "edge-rtr1"}},
			monitoring.BuildFailures{Count: 2},
		}),
	}, colorprofile.TrueColor, darkBackground).composeWarnings().measureColumns().arrange()

	b.ReportAllocs()

	for b.Loop() {
		m.screen()
	}
}

// Keep visible content constant while scaling the rows outside the viewport. Explicit
// breaks should not require rebuilding all column indices on each redraw.
func BenchmarkPaneView(b *testing.B) {
	for _, count := range []int{1000, 10000} {
		for _, pane := range []bool{false, true} {
			b.Run(fmt.Sprintf("rows=%d/pane=%v", count, pane), func(b *testing.B) {
				m := Model{
					width: 180, height: 40,
					scale: 1, cols: 1,
				}

				for index := range count {
					if pane && index == count/2 {
						m.lines = append(m.lines, monitoring.ColumnBreak{})
					}

					m.lines = append(m.lines, monitoring.Blank{})
				}

				m = m.refreshSections().measureColumns().arrange()

				b.ReportAllocs()

				for b.Loop() {
					m.screen()
				}
			})
		}
	}
}

// An async round finishes every row's probe at about the same time, and Bubble Tea calls
// View after each message. One op is one round on a 200x50 terminal, its rows' histories
// full and every reply there at once; views/op is the frames it took.
func BenchmarkAsyncRound(b *testing.B) {
	bars := []struct {
		name  string
		reply func(i int) probe.Result // a row's i-th result.
	}{
		{"uniform", func(int) probe.Result { return probe.SuccessResult(35) }},
		{"tenth", func(i int) probe.Result {
			if i%10 == 0 {
				return probe.SuccessResult(45)
			}

			return probe.SuccessResult(35)
		}},
		{"alternating", func(i int) probe.Result {
			if i%2 == 0 {
				return probe.FailedResult()
			}

			return probe.SuccessResult(35)
		}},
	}

	for _, profile := range []colorprofile.Profile{colorprofile.ASCII, colorprofile.TrueColor} {
		for _, bar := range bars {
			for _, rows := range []int{50, 200, 1000} {
				b.Run(fmt.Sprintf("%s/%s/rows=%d", profile, bar.name, rows), func(b *testing.B) {
					round := newAsyncRound(b, rows, profile, bar.reply)

					for range resultHistoryCap {
						round.run(b)
					}

					b.ReportAllocs()

					round.views = 0
					for b.Loop() {
						round.run(b)
					}

					b.ReportMetric(float64(round.views)/float64(b.N), "views/op")
				})
			}
		}
	}
}

// asyncRound drives an async session's rounds as the Bubble Tea program would: each command
// on its own goroutine, and one loop that updates the model with each message and renders it.
type asyncRound struct {
	model Model
	msgs  chan tea.Msg // unbuffered, like the program's.
	views int
}

// repliesInTurn answers its row's i-th probe with reply(i).
type repliesInTurn struct {
	reply func(i int) probe.Result
	sent  int
}

func (p *repliesInTurn) Send(context.Context) probe.Result {
	p.sent++

	return p.reply(p.sent)
}

func newAsyncRound(
	b *testing.B,
	rows int,
	profile colorprofile.Profile,
	reply func(i int) probe.Result,
) *asyncRound {
	b.Helper()

	lines := make([]config.Line, rows)
	for i := range lines {
		lines[i] = config.Target{
			Name: fmt.Sprintf("host-%d", i), Addr: "192.0.2.1", Params: probe.Direct{},
		}
	}

	o := testOptions{Async: true, Scale: 10}
	svc := monitoring.NewService(monitoring.Ports{
		NewPinger: func(probe.Plan, string) (probe.Pinger, error) {
			return &repliesInTurn{reply: reply}, nil
		},
		LoadConfig: sourceOf(lines, o).load,
		Host:       stubHost{},
		Wait:       noWait,
	})

	session, loaded, err := svc.Open(b.Context(), monitoring.Pace{
		Async: o.Async, Interval: monitoring.DefaultInterval,
	})
	if err != nil {
		b.Fatal(err)
	}

	m := withColor(b, New(session, loaded, o.options()), profile, darkBackground)
	b.Cleanup(m.Close)

	round := &asyncRound{model: m, msgs: make(chan tea.Msg)}
	round.update(b, tea.WindowSizeMsg{Width: 200, Height: 50})
	round.start(m.Init())

	return round
}

// start runs cmd in the background until the benchmark ends.
func (r *asyncRound) start(cmd tea.Cmd) {
	if cmd == nil {
		return
	}

	go func() {
		switch msg := cmd().(type) {
		case nil:
		case tea.BatchMsg:
			for _, cmd := range msg {
				r.start(cmd)
			}
		default:
			r.msgs <- msg
		}
	}()
}

func (r *asyncRound) update(b *testing.B, msg tea.Msg) {
	b.Helper()

	next, cmd := r.model.Update(msg)

	m, ok := next.(Model)
	if !ok {
		b.Fatalf("Update returned %T, want Model", next)
	}

	r.model = m
	r.start(cmd)
}

// run delivers one round. The spinner steps as an async round starts and as it completes.
func (r *asyncRound) run(b *testing.B) {
	b.Helper()

	for completed := r.model.tick + 2; r.model.tick < completed; {
		r.update(b, <-r.msgs)
		r.model.View()
		r.views++
	}
}

func benchmarkHistory(failureEvery int) monitor.Snapshot {
	target := monitor.NewTarget("row#1", "web", "example.com")

	for i := range resultHistoryCap {
		result := probe.SuccessResult(35)
		if failureEvery > 0 && i%failureEvery == 0 {
			result = probe.FailedResult()
		}

		target.Consume(result)
	}

	return target.Snapshot()
}
