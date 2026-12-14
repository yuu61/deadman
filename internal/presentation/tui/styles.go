package tui

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/yuu61/deadman/internal/presentation/palette"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// Layout constants for the TUI screen.
const (
	titleProgName = "Dead Man"

	// defaultVersion labels the build when Options.Version is empty. cmd/deadman always
	// passes one (the -ldflags version, the module version the go command recorded, or
	// "dev"), so this only covers an Options built without it.
	defaultVersion = "dev"

	arrow = " > "
	rear  = "   "

	maxHostnameLength = 20
	maxAddressLength  = 40
	maxViaLength      = 24

	// minResultWidth is the floor for the result-bar column when the terminal is
	// too narrow to give it the leftover space.
	minResultWidth = 10

	// colGutter separates adjacent newspaper columns in the multi-column ('['/']')
	// layout; colGutterWidth is its display width. The rule is an ASCII '|' (not the
	// box-drawing '│', which is East-Asian-Ambiguous and renders at width 2 under a
	// CJK terminal, skewing the grid); ASCII keeps the gutter exactly 3 columns by
	// every width ruler and terminal. The column-fit math (effectiveCols) and the
	// per-column content width both reference this single constant.
	colGutter      = " | "
	colGutterWidth = 3
)

// spinnerChars is the wheel shown in the title bar in async mode.
const spinnerChars = `|/-\`

var (
	styleBold = lipgloss.NewStyle().Bold(true)
	styleDown = lipgloss.NewStyle().Foreground(lipgloss.Color("1")) // red: warning lines.
	// styleFail draws failed probes (X/t/s/?) as white on a red fill, which no ramp level
	// has.
	styleFail = failStyle()
)

// markRecentFail underlines the name of a target that answers again but still shows a
// failure in its RESULT bar: milder than the bold of a target not answering, and, like
// bold, the same at every color depth, background and color vision. It is a termenv
// style at lipgloss's color profile rather than a lipgloss style, which would wrap every
// rune of an underlined string in its own escape; NO_COLOR still drops it like the rest.
func markRecentFail(s string) string {
	return lipgloss.ColorProfile().String().Underline().Styled(s)
}

func failStyle() lipgloss.Style {
	f := palette.Failure()

	return lipgloss.NewStyle().Foreground(f.Fg).Background(f.Bg)
}

// rttStyles holds the RESULT bar's per-level styles, colored safe → caution → warning
// by palette.Ramp. They are keyed by level count, so block and ascii, which share
// their thresholds, also share their colors ('b' between them recolors nothing).
var rttStyles = buildRTTStyles()

func buildRTTStyles() map[int][]lipgloss.Style {
	out := map[int][]lipgloss.Style{}

	for _, name := range resultbar.BarNames() {
		bar, _ := resultbar.ParseBar(name)

		n := bar.Levels()
		if _, ok := out[n]; ok {
			continue
		}

		styles := make([]lipgloss.Style, n)
		for i, c := range palette.Ramp(n) {
			styles[i] = lipgloss.NewStyle().Foreground(c)
		}

		out[n] = styles
	}

	return out
}

// rttStyle returns the style for a success at level (resultbar.Level) on bar, clamping
// the level like Bar.GlyphAt so a stale index can never panic the render.
func rttStyle(bar resultbar.Bar, level int) lipgloss.Style {
	styles := rttStyles[bar.Levels()]

	return styles[min(max(level, 0), len(styles)-1)]
}

// DetectBackground settles whether the terminal background is dark, which picks the RTT
// ramp's dark or light variant. Call it before the Bubble Tea program starts: lipgloss
// otherwise asks the terminal (OSC 11) at the first render, even with color off, and
// the reply would race Bubble Tea's key reader and could be read as keystrokes. lipgloss
// caches the answer, and a terminal that does not answer counts as dark. With no color
// to draw (NO_COLOR, or not a terminal) it records "dark" without asking.
func DetectBackground() {
	if lipgloss.ColorProfile() == termenv.Ascii {
		lipgloss.SetHasDarkBackground(true)

		return
	}

	lipgloss.HasDarkBackground()
}
