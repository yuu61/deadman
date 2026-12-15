package main

import (
	"errors"
	"flag"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

// -h/--help must surface [flag.ErrHelp] so main can exit 0 (success) rather than the
// generic exit-2 error path.
func TestParseArgsHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		_, err := parseArgs([]string{arg})
		if !errors.Is(err, flag.ErrHelp) {
			t.Errorf("parseArgs(%q) error = %v, want flag.ErrHelp", arg, err)
		}
	}
}

// -h lists every option once, under both its names and its value's name, from the same
// table the flag set is made from.
func TestHelpListsEachOptionOnce(t *testing.T) {
	help := helpText()

	for _, want := range []string{
		"-s, --scale N ", "-a, --async-mode ", "-b, --blink-arrow ", "-l, --logging DIR ",
		"-c, --split N ", "-g, --glyph MODE ", "    --check ", "    --format ", "-w, --write ",
	} {
		if n := strings.Count(help, want); n != 1 {
			t.Errorf("help lists %q %d times, want once:\n%s", want, n, help)
		}
	}

	if !strings.HasPrefix(help, usageLine+"\n") {
		t.Errorf("help does not start with the synopsis:\n%s", help)
	}
}

// The long forms keep working with a single dash, as Go's flag package reads them.
func TestParseArgsSingleDashLongForms(t *testing.T) {
	args, err := parseArgs(
		strings.Fields("-scale 5 -split 2 -async-mode -logging logs deadman.conf"),
	)
	if err != nil {
		t.Fatal(err)
	}

	if args.Display.Scale != 5 || args.Display.Cols != 2 || !args.Async || args.LogDir != "logs" {
		t.Errorf("parseArgs = %+v, want scale 5, split 2, async and logs", args)
	}
}

func TestParseArgsAsync(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		async bool
		path  string
	}{
		{"flag before config", []string{"-a", "deadman.conf"}, true, "deadman.conf"},
		{"flag after config", []string{"deadman.conf", "-a"}, true, "deadman.conf"},
		{"long form", []string{"--async-mode", "deadman.conf"}, true, "deadman.conf"},
		{"no flag", []string{"deadman.conf"}, false, "deadman.conf"},
		{"mixed", []string{"-s", "20", "deadman.conf", "-a", "-l", "logs"}, true, "deadman.conf"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			args, err := parseArgs(c.args)
			if err != nil {
				t.Fatal(err)
			}

			if args.Async != c.async {
				t.Errorf("Async = %v, want %v", args.Async, c.async)
			}

			if args.ConfigPath != c.path {
				t.Errorf("ConfigPath = %q, want %q", args.ConfigPath, c.path)
			}
		})
	}
}

func TestParseArgsScaleBlinkLog(t *testing.T) {
	args, err := parseArgs([]string{"deadman.conf", "-s", "20", "-b", "-l", "logs"})
	if err != nil {
		t.Fatal(err)
	}

	if args.Display.Scale != 20 {
		t.Errorf("Scale = %g, want 20", args.Display.Scale)
	}

	if !args.Blink {
		t.Error("Blink = false, want true")
	}

	if args.LogDir != "logs" {
		t.Errorf("LogDir = %q, want logs", args.LogDir)
	}
}

func TestParseArgsScaleFractional(t *testing.T) {
	// A fractional -s is accepted (sub-ms scale); the flag parses as float64.
	args, err := parseArgs([]string{"deadman.conf", "-s", "0.5"})
	if err != nil {
		t.Fatal(err)
	}

	if args.Display.Scale != 0.5 {
		t.Errorf("Scale = %g, want 0.5", args.Display.Scale)
	}
}

func TestParseArgsMissingConfig(t *testing.T) {
	_, err := parseArgs([]string{"-a"})
	if err == nil {
		t.Error("expected error when configfile is missing")
	}
}

// Exactly one configfile is accepted; extra positionals are an error rather than a
// silent drop. This also makes `--` foot-guns explicit instead of losing a config path.
func TestParseArgsRejectsMultipleConfigs(t *testing.T) {
	cases := [][]string{
		{"a.conf", "b.conf"},
		{"--", "-a", "cfg.conf"}, // previously dropped cfg.conf and ran "-a".
		{"--", "cfg.conf", "-a"},
		{"--", "cfg.conf", "--format", "-w"},
		{"cfg.conf", "--", "--format", "-w"},
	}
	for _, args := range cases {
		_, err := parseArgs(args)
		if err == nil {
			t.Errorf("parseArgs(%v) = nil error, want rejection of multiple configfiles", args)
		}
	}
}

func TestParseArgsTerminatorAndFlagValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		path string
		log  string
	}{
		{"option-like path", []string{"--", "-a"}, "-a", ""},
		{"terminator after flags", []string{"-l", "logs", "--", "-w"}, "-w", "logs"},
		{"terminator as value", []string{"-l", "--", "cfg.conf", "-a"}, "cfg.conf", "--"},
		{"inline value", []string{"--logging=--", "cfg.conf", "-a"}, "cfg.conf", "--"},
		{"single dash path", []string{"-"}, "-", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseArgs(tc.args)
			if err != nil {
				t.Fatal(err)
			}

			if got.ConfigPath != tc.path || got.LogDir != tc.log {
				t.Fatalf("path=%q log=%q, want %q/%q", got.ConfigPath, got.LogDir, tc.path, tc.log)
			}

			if tc.log == "--" && !got.Async {
				t.Fatal("a flag value ended option parsing")
			}
		})
	}
}

func TestParseArgsSplit(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"short flag", []string{"-c", "2", "deadman.conf"}, 2},
		{"long flag", []string{"--split", "3", "deadman.conf"}, 3},
		{"after config", []string{"deadman.conf", "-c", "2"}, 2},
		{"unset defaults to 0", []string{"deadman.conf"}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			args, err := parseArgs(c.args)
			if err != nil {
				t.Fatal(err)
			}

			if args.Display.Cols != c.want {
				t.Errorf("Cols = %d, want %d", args.Display.Cols, c.want)
			}
		})
	}
}

func TestParseArgsGlyph(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"short flag", []string{"-g", "digit", "deadman.conf"}, "digit"},
		{"long flag", []string{"--glyph=ascii", "deadman.conf"}, "ascii"},
		{"after config", []string{"deadman.conf", "-g", "block"}, "block"},
		{"explicit auto", []string{"-g", "auto", "deadman.conf"}, "auto"},
		{"case-insensitive", []string{"-g", "DIGIT", "deadman.conf"}, "DIGIT"},
		{"unset stays empty", []string{"deadman.conf"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			args, err := parseArgs(c.args)
			if err != nil {
				t.Fatal(err)
			}

			if args.Display.Glyph != c.want {
				t.Errorf("Glyph = %q, want %q", args.Display.Glyph, c.want)
			}
		})
	}
}

// An unknown -g value is a usage error, not a silent fallback: unlike the lenient
// config directive, the operator typed it on this very invocation.
func TestParseArgsGlyphRejectsUnknown(t *testing.T) {
	// flag reports the error and usage on os.Stderr; keep the test output quiet.
	orig := os.Stderr

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	os.Stderr = w

	defer func() {
		os.Stderr = orig
		_ = w.Close()
		_ = r.Close()
	}()

	for _, args := range [][]string{{"-g", "digits", "deadman.conf"}, {"--glyph", "", "deadman.conf"}} {
		_, perr := parseArgs(args)
		if perr == nil {
			t.Errorf("parseArgs(%v) = nil error, want an unknown glyph set rejection", args)
		}
	}
}

// parseArgs records whether -s was given at all, which the TUI needs to warn about an
// explicit but unusable value: an explicit `-s 0` and an unset -s both parse to 0, so
// only fs.Visit can tell them apart.
func TestParseArgsScaleSet(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"unset", []string{"deadman.conf"}, false},
		{"usable -s", []string{"-s", "5", "deadman.conf"}, true},
		{"explicit zero -s", []string{"-s", "0", "deadman.conf"}, true},
		{"explicit zero --scale", []string{"--scale=0", "deadman.conf"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			args, err := parseArgs(c.args)
			if err != nil {
				t.Fatal(err)
			}

			if args.Display.ScaleSet != c.want {
				t.Errorf("ScaleSet = %v, want %v", args.Display.ScaleSet, c.want)
			}
		})
	}
}

// parseArgs records whether -c was given at all, for the same reason as -s.
func TestParseArgsColsSet(t *testing.T) {
	for args, want := range map[string]bool{
		"deadman.conf":           false,
		"-c 2 deadman.conf":      true,
		"-c 0 deadman.conf":      true,
		"--split=0 deadman.conf": true,
	} {
		got, err := parseArgs(strings.Fields(args))
		if err != nil {
			t.Fatal(err)
		}

		if got.Display.ColsSet != want {
			t.Errorf("%s: ColsSet = %v, want %v", args, got.Display.ColsSet, want)
		}
	}
}

// Colors go off for any non-empty NO_COLOR, and for CLICOLOR=0 unless CLICOLOR_FORCE
// asks for them, as termenv judged in v1; colorprofile alone keeps them for NO_COLOR
// values other than true ones and ignores CLICOLOR=0.
func TestColorOffByEnv(t *testing.T) {
	for _, tc := range []struct {
		env  []string
		want colorprofile.Profile
	}{
		{env: []string{"NO_COLOR=1"}, want: colorprofile.ASCII},
		{env: []string{"NO_COLOR=enabled"}, want: colorprofile.ASCII},
		{env: []string{"NO_COLOR=0"}, want: colorprofile.ASCII},
		{env: []string{"NO_COLOR="}, want: colorprofile.ANSI256},
		{env: []string{"NO_COLOR=1", "CLICOLOR_FORCE=1"}, want: colorprofile.ASCII},
		{env: []string{"CLICOLOR=0"}, want: colorprofile.ASCII},
		{env: []string{"CLICOLOR=0", "CLICOLOR_FORCE=0"}, want: colorprofile.ASCII},
		{env: []string{"CLICOLOR=0", "CLICOLOR_FORCE=1"}, want: colorprofile.ANSI256},
		{env: []string{"CLICOLOR=1"}, want: colorprofile.ANSI256},
		{env: nil, want: colorprofile.ANSI256},
	} {
		env := append([]string{"TERM=xterm-256color", "HOME=/home/x"}, tc.env...)

		got := colorprofile.Env(teaEnviron(env))
		if got != tc.want {
			t.Errorf("%q: profile = %v, want %v", tc.env, got, tc.want)
		}
	}
}

// teaEnviron keeps the other variables and does not touch the caller's slice.
func TestTeaEnvironKeepsOthers(t *testing.T) {
	env := []string{"TERM=xterm-256color", "NO_COLOR=yes", "HOME=/home/x", "CLICOLOR=0"}

	got := teaEnviron(env)

	want := []string{"TERM=xterm-256color", "HOME=/home/x", "CLICOLOR=0", "NO_COLOR=1"}
	if !slices.Equal(got, want) {
		t.Errorf("teaEnviron = %q, want %q", got, want)
	}

	if env[1] != "NO_COLOR=yes" {
		t.Errorf("teaEnviron changed its argument: %q", env)
	}
}
