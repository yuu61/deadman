package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/yuu61/deadman/internal/domain/monitor"
	"github.com/yuu61/deadman/internal/domain/probe"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// A full history at one level should fit in one pty read rather than thousands
// of bytes of repeated SGR. Check the glyphs and width at every color depth too.
func TestLongResultBarOutput(t *testing.T) {
	for _, profile := range []colorprofile.Profile{
		colorprofile.ASCII, colorprofile.ANSI, colorprofile.ANSI256, colorprofile.TrueColor,
	} {
		t.Run(profile.String(), func(t *testing.T) {
			m := withColor(t, Model{scale: 10}, profile, darkBackground)
			m.resW = resultHistoryCap

			var snapshot monitor.Snapshot

			for range resultHistoryCap {
				snapshot = snapshot.Advance(monitor.Reading{Result: probe.SuccessResult(0.5)})
			}

			out := m.resultBar(snapshot)
			if got := ansi.Strip(out); got != strings.Repeat("▁", resultHistoryCap) {
				t.Errorf("bar glyphs = %q", got)
			}

			if got := lipgloss.Width(out); got != resultHistoryCap {
				t.Errorf("bar width = %d, want %d", got, resultHistoryCap)
			}

			const maxBytes = 1024
			if len(out) > maxBytes {
				t.Errorf("one-level bar uses %d bytes, want at most %d", len(out), maxBytes)
			}
		})
	}
}

// Runs must preserve newest-first order, all failure codes, color transitions,
// clipping and the reset before the following column or erased line remainder.
func TestResultBarTransitions(t *testing.T) {
	for _, profile := range []colorprofile.Profile{
		colorprofile.ASCII, colorprofile.ANSI, colorprofile.ANSI256, colorprofile.TrueColor,
	} {
		t.Run(profile.String(), func(t *testing.T) {
			for _, bar := range []resultbar.Bar{resultbar.BarBlock, resultbar.BarASCII, resultbar.BarDigit} {
				t.Run(bar.String(), func(t *testing.T) {
					for _, mode := range []struct {
						name          string
						logIdx, level int
					}{
						{"linear", 0, 3},
						{"log", 1, 1},
						{"log_squared", 2, 0},
					} {
						t.Run(mode.name, func(t *testing.T) {
							assertResultBarTransitions(t, profile, bar, mode.logIdx, mode.level)
						})
					}
				})
			}
		})
	}
}

func assertResultBarTransitions(
	t *testing.T,
	profile colorprofile.Profile,
	bar resultbar.Bar,
	logIdx, level int,
) {
	t.Helper()

	m := withColor(t, Model{scale: 10, bar: bar, logIdx: logIdx}, profile, darkBackground)
	m.resW = 8

	var snapshot monitor.Snapshot

	for _, res := range []probe.Result{
		probe.SuccessResult(5000), probe.SuccessResult(35), probe.SuccessResult(35),
		probe.SuccessResult(0.5), probe.FailedResult(), probe.UnavailableResult(),
		probe.RelayFailedResult(), probe.RelayTimeoutResult(), probe.SuccessResult(0.5),
	} {
		snapshot = snapshot.Advance(monitor.Reading{Result: res})
	}

	out := m.resultBar(snapshot)

	fast := m.rttStyle(bar, 0).Styled(bar.GlyphAt(0))

	tail := fast + m.rttStyle(bar, level).Styled(strings.Repeat(bar.GlyphAt(level), 2))
	if level == 0 {
		tail = m.rttStyle(bar, 0).Styled(strings.Repeat(bar.GlyphAt(0), 3))
	}

	want := fast + m.styleFail.Styled("ts?X") + tail
	if out != want {
		t.Errorf("bar = %q, want %q", out, want)
	}

	if m.colored && !strings.HasSuffix(out, ansi.ResetStyle) {
		t.Error("bar leaves the terminal style active")
	}
}
