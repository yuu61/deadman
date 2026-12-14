package tui

import (
	"fmt"
	"testing"

	"github.com/charmbracelet/colorprofile"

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
					m := withColor(b, Model{
						resW:  resultHistoryCap,
						scale: 10, logIdx: logIdx,
					}, profile, darkBackground)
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

			m = m.recalcWidths()

			b.ReportAllocs()

			for b.Loop() {
				m.screen()
			}
		})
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

				m = m.refreshSections().recalcWidths()

				b.ReportAllocs()

				for b.Loop() {
					m.screen()
				}
			})
		}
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
