package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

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

// background is the terminal's background as the palette needs it: dark or light. A
// terminal that does not answer the query counts as dark.
type background uint8

const (
	darkBackground background = iota
	lightBackground
)

// look is how the screen is styled on this terminal: the styles for its color profile and
// background, both as Bubble Tea reports them (see handleColorProfile). The zero look
// styles nothing, which is how a frame is drawn before the profile is known; the
// renderer is therefore never left to down-convert a color the palette did not choose.
//
// The styles are bare SGR rather than lipgloss styles. Every styled string is a single
// line, where a lipgloss style adds nothing but weight: it takes hundreds of bytes in every
// copy of the model, and it underlines each grapheme in its own escape.
type look struct {
	profile colorprofile.Profile // Unknown until Bubble Tea reports it.
	bg      background

	// colored reports whether the profile draws color. Without it the RESULT bar's
	// styles would all be plain, so plainResultBar skips them.
	colored bool

	styleBold sgr
	styleDown sgr // red: warning lines.
	// styleFail draws failed probes (X/t/s/?) as white on a red fill, which no ramp level
	// has.
	styleFail sgr
	// styleMark underlines the name of a target that answers again but still shows a
	// failure in its RESULT bar: milder than the bold of a target not answering, and,
	// like bold, the same at every color depth, background and color vision.
	styleMark sgr
	// rttStyles holds the RESULT bar's per-level styles, colored safe → caution →
	// warning by palette.Ramp. They are keyed by level count, so block and ascii, which
	// share their thresholds, also share their colors ('b' between them recolors
	// nothing).
	rttStyles map[int][]sgr
}

// sgr is a style as the escape sequence that turns it on, "" for the plain style. It is
// written out once, when the look is built: a RESULT bar can change style at every cell, and
// a frame draws thousands of them.
type sgr string

// newSGR writes out style.
func newSGR(style ansi.Style) sgr {
	if len(style) == 0 {
		return ""
	}

	return sgr(style.String())
}

// Styled returns text in the style, which ends with it.
func (s sgr) Styled(text string) string {
	if s == "" {
		return text
	}

	return string(s) + text + ansi.ResetStyle
}

// newLook builds the styles for profile p on background bg.
//
// The colors are chosen here for p's color depth, each one a palette color the renderer
// sends as is: left to the renderer, a 24-bit color would be converted to the nearest
// entry, which may fail the palette's contrast or take a color the theme redefines.
// Without color (NO_COLOR: the Ascii profile) the screen keeps its bold and underline,
// which are not color; with no terminal (NoTTY) it is unstyled, as the renderer would
// make it anyway.
func newLook(p colorprofile.Profile, bg background) look {
	out := look{profile: p, bg: bg}
	if p < colorprofile.ASCII {
		return out
	}

	out.styleBold = newSGR(ansi.Style{}.Bold())
	out.styleMark = newSGR(ansi.Style{}.Underline(true))

	if p < colorprofile.ANSI {
		return out
	}

	pick := func(c palette.Adaptive) color.Color {
		depth := c.Dark
		if bg == lightBackground {
			depth = c.Light
		}

		return lipgloss.Complete(p)(
			lipgloss.Color(depth.ANSI),
			lipgloss.Color(depth.ANSI256),
			lipgloss.Color(depth.TrueColor),
		)
	}

	f := palette.Failure()

	out.colored = true
	out.styleDown = newSGR(ansi.Style{}.ForegroundColor(lipgloss.Red))
	out.styleFail = newSGR(ansi.Style{}.ForegroundColor(pick(f.Fg)).BackgroundColor(pick(f.Bg)))
	out.rttStyles = map[int][]sgr{}

	for _, name := range resultbar.BarNames() {
		bar, _ := resultbar.ParseBar(name)

		n := bar.Levels()
		if _, ok := out.rttStyles[n]; ok {
			continue
		}

		styles := make([]sgr, n)
		for i, c := range palette.Ramp(n) {
			styles[i] = newSGR(ansi.Style{}.ForegroundColor(pick(c)))
		}

		out.rttStyles[n] = styles
	}

	return out
}

// rttStyle returns the style for a success at level (resultbar.Level) on bar, clamping
// the level like Bar.GlyphAt so a stale index can never panic the render. A look without
// color has no level styles and returns the plain style.
func (l *look) rttStyle(bar resultbar.Bar, level int) sgr {
	styles := l.rttStyles[bar.Levels()]
	if len(styles) == 0 {
		return ""
	}

	return styles[min(max(level, 0), len(styles)-1)]
}
