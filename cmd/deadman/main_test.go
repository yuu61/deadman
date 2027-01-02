package main

import (
	"errors"
	"flag"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"

	"github.com/yuu61/deadman/internal/application/config"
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
		"-s, --scale N ", "-a, --async-mode ", "-i, --interval SEC ", "-b, --blink-arrow ", "-l, --logging DIR ",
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

	want := []config.Setting{config.Scale(5), config.Split(2)}
	if !slices.Equal(args.Display, want) || !args.Pace.Async || args.LogDir != "logs" {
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

			if args.Pace.Async != c.async {
				t.Errorf("Async = %v, want %v", args.Pace.Async, c.async)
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

	if !slices.Equal(args.Display, []config.Setting{config.Scale(20)}) {
		t.Errorf("Display = %#v, want scale 20", args.Display)
	}

	if !args.Blink {
		t.Error("Blink = false, want true")
	}

	if args.LogDir != "logs" {
		t.Errorf("LogDir = %q, want logs", args.LogDir)
	}
}

// -i gives the time between rounds in seconds, once a second unless it is given; one that
// cannot be used is a usage error.
func TestParseArgsInterval(t *testing.T) {
	for args, want := range map[string]time.Duration{
		"deadman.conf":                     time.Second,
		"-i 10 deadman.conf":               10 * time.Second,
		"deadman.conf --interval 0.5 -a":   500 * time.Millisecond,
		"deadman.conf -i 0.1":              100 * time.Millisecond,
		"deadman.conf --interval=3600":     time.Hour,
		"deadman.conf -i 5 --interval 2.5": 2500 * time.Millisecond,
	} {
		got, err := parseArgs(strings.Fields(args))
		if err != nil || got.Pace.Interval != want {
			t.Errorf(
				"parseArgs(%q) = %v, %v; want the interval %v",
				args,
				got.Pace.Interval,
				err,
				want,
			)
		}
	}

	for _, value := range []string{"0", "0.099", "-1", "3601", "1e300", "nan", "inf", "1s", ""} {
		_, err := parseArgs([]string{"deadman.conf", "-i", value})
		if err == nil || !strings.Contains(err.Error(), "flag -i") {
			t.Errorf("-i %q: error = %v, want one about -i", value, err)
		}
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

			if tc.log == "--" && !got.Pace.Async {
				t.Fatal("a flag value ended option parsing")
			}
		})
	}
}

// Each display option gives its setting, under either name and on either side of the
// configfile, and an option not given gives none.
func TestParseArgsDisplay(t *testing.T) {
	for args, want := range map[string][]config.Setting{
		"deadman.conf":                      nil,
		"-s 5 deadman.conf":                 {config.Scale(5)},
		"deadman.conf --scale=0.5":          {config.Scale(0.5)},
		"-s 0.0001 deadman.conf":            {config.Scale(0.0001)},
		"-s 1e6 deadman.conf":               {config.Scale(1e6)},
		"-c 2 deadman.conf":                 {config.Split(2)},
		"--split 3 deadman.conf":            {config.Split(3)},
		"deadman.conf -c 0x10":              {config.Split(16)},
		"-g digit deadman.conf":             {config.Glyph("digit")},
		"--glyph=ascii deadman.conf":        {config.Glyph("ascii")},
		"deadman.conf -g auto":              {config.Glyph("auto")},
		"-g DIGIT deadman.conf":             {config.Glyph("DIGIT")},
		"-c 2 -s 5 deadman.conf --scale 20": {config.Split(2), config.Scale(5), config.Scale(20)},
	} {
		got, err := parseArgs(strings.Fields(args))
		if err != nil || !slices.Equal(got.Display, want) {
			t.Errorf("parseArgs(%q) = %#v, %v; want %#v", args, got.Display, err, want)
		}
	}
}

// An unusable display option is a usage error, whatever else is given: unlike a directive,
// which falls back to the default, it was typed for this very run.
func TestParseArgsRejectsUnusableDisplay(t *testing.T) {
	for option, values := range map[string][]string{
		"-s": {"0", "-5", "nan", "inf", "1e-300", "1e300", "5ms", ""},
		"-c": {"0", "-3", "1.5", "two", "99999999999999999999", ""},
		"-g": {"digits", ""},
	} {
		for _, value := range values {
			for _, rest := range [][]string{nil, {"--check"}, {"--format"}, {option, "1"}} {
				args := append([]string{"deadman.conf", option, value}, rest...)

				_, err := parseArgs(args)
				if err == nil || !strings.Contains(err.Error(), "flag "+option) {
					t.Errorf("parseArgs(%q) error = %v, want one about %s", args, err, option)
				}
			}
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
