package tui

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/domain/probe"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// withColor makes m draw at profile p on background bg, through the messages Bubble Tea
// sends at startup: the color profile, then the terminal's answer to the background query
// the model asks for. A model given no profile draws no style at all, which would hide
// the ramp.
func withColor(tb testing.TB, m Model, p colorprofile.Profile, bg background) Model {
	tb.Helper()

	next, cmd := m.Update(tea.ColorProfileMsg{Profile: p})

	m, ok := next.(Model)
	if !ok {
		tb.Fatalf("unexpected model %T", next)
	}

	if cmd == nil {
		return m
	}

	var answer color.Color = color.Black
	if bg == lightBackground {
		answer = color.White
	}

	next, _ = m.Update(tea.BackgroundColorMsg{Color: answer})

	m, ok = next.(Model)
	if !ok {
		tb.Fatalf("unexpected model %T", next)
	}

	return m
}

// TestResultBarColorsByLevel feeds a fast, a middling and an overflowing RTT plus a
// failure, and checks each cell's color at every depth: the ramp runs from the safe
// cyan through the caution yellow to the warning orange, the light background gets the
// darkened variant, 16 colors fall back to the ANSI cyan/yellow with the normal yellow
// for the orange (the bright yellow on a dark background), and a failure is white on a
// red fill, which no level has. At scale 10 the RTTs 0.5 / 35 / 5000 are levels
// 0 / 3 / 7.
//
// The expected escapes are written out by hand: each is the palette color for that
// depth as is, which the renderer then sends unchanged.
func TestResultBarColorsByLevel(t *testing.T) {
	// 38;2;r;g;b is a 24-bit foreground and 38;5;n an xterm-256 one (48 for the fill);
	// 30–37 and 90–97 are the 16 colors (40–47 for the fill).
	cases := []struct {
		name    string
		profile colorprofile.Profile
		bg      background
		colors  [3]string // SGR of levels 0, 3 and 7 (palette.Ramp(8)).
		fail    string    // SGR of the failure glyph on its fill.
	}{
		{
			name: "truecolor_dark", profile: colorprofile.TrueColor, bg: darkBackground,
			// #00AAAA, #D0E161 and #FF8000; #FFFFFF on #E72300.
			colors: [3]string{"38;2;0;170;170", "38;2;208;225;97", "38;2;255;128;0"},
			fail:   "38;2;255;255;255;48;2;231;35;0",
		},
		{
			name: "truecolor_light", profile: colorprofile.TrueColor, bg: lightBackground,
			// #00A5A5, #838E3A and #BB5C00; the fill is the same on either background.
			colors: [3]string{"38;2;0;165;165", "38;2;131;142;58", "38;2;187;92;0"},
			fail:   "38;2;255;255;255;48;2;231;35;0",
		},
		{
			name: "256_dark", profile: colorprofile.ANSI256, bg: darkBackground,
			colors: [3]string{"38;5;37", "38;5;185", "38;5;208"},
			fail:   "38;5;231;48;5;160",
		},
		{
			name: "256_light", profile: colorprofile.ANSI256, bg: lightBackground,
			colors: [3]string{"38;5;66", "38;5;100", "38;5;130"},
			fail:   "38;5;231;48;5;160",
		},
		{
			name: "ansi_dark", profile: colorprofile.ANSI, bg: darkBackground,
			colors: [3]string{"36", "93", "33"},
			fail:   "97;41",
		},
		{
			name: "ansi_light", profile: colorprofile.ANSI, bg: lightBackground,
			colors: [3]string{"36", "33", "33"},
			fail:   "97;41",
		},
	}

	specs := []config.Line{
		config.Target{Name: "h", Addr: "1.2.3.4", Params: probe.Direct{}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := withColor(t, newModel(t, specs, testOptions{Scale: 10}), c.profile, c.bg)

			_, out := drive(t, m,
				tea.WindowSizeMsg{Width: 200, Height: 40},
				success(0.5), success(35), success(5000), failure(),
				answer{row: 0, res: probe.UnavailableResult()},
			)

			sgr := func(params string) string { return "\x1b[" + params + "m" }

			want := []string{
				sgr(c.colors[0]) + "▁",
				sgr(c.colors[1]) + "▄",
				sgr(c.colors[2]) + "█",
				sgr(c.fail) + "?X",
			}

			row := lineWith(out, "1.2.3.4")
			for _, w := range want {
				if !strings.Contains(row, w) {
					t.Errorf("row lacks %q\n---\n%q", w, row)
				}
			}
		})
	}
}

// TestBackgroundAskedOnlyWithColor checks the model asks the terminal for its background
// once Bubble Tea reports a profile with color, and not without one (NO_COLOR, or not a
// terminal), where the answer would pick nothing.
func TestBackgroundAskedOnlyWithColor(t *testing.T) {
	for _, c := range []struct {
		profile colorprofile.Profile
		ask     bool
	}{
		{colorprofile.NoTTY, false},
		{colorprofile.ASCII, false},
		{colorprofile.ANSI, true},
		{colorprofile.ANSI256, true},
		{colorprofile.TrueColor, true},
	} {
		t.Run(c.profile.String(), func(t *testing.T) {
			m := newModel(t, nil, testOptions{})
			_, cmd := updateModel(t, m, tea.ColorProfileMsg{Profile: c.profile})

			if asked := cmd != nil && cmd() == tea.RequestBackgroundColor(); asked != c.ask {
				t.Errorf("asked for the background = %v, want %v", asked, c.ask)
			}
		})
	}
}

// TestBackgroundDefaultsToDark checks a terminal that never answers the background query
// gets the dark variant: the profile alone styles the screen as on a dark background.
func TestBackgroundDefaultsToDark(t *testing.T) {
	m := newModel(t, nil, testOptions{})
	unanswered, _ := updateModel(t, m, tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	dark := withColor(t, m, colorprofile.TrueColor, darkBackground)
	light := withColor(t, m, colorprofile.TrueColor, lightBackground)

	draw := func(m Model) string { return m.rttStyle(resultbar.BarBlock, 0).Styled("▁") }
	if got, want := draw(unanswered), draw(dark); got != want {
		t.Errorf("unanswered background draws %q, want the dark variant %q", got, want)
	}

	if draw(light) == draw(dark) {
		t.Error("a light background draws the dark variant")
	}
}
