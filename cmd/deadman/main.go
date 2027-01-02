// Command deadman is a cross-platform (Windows/Linux/macOS) TUI host-status
// monitor that probes hosts with ICMP echo (or a relay) and renders their
// reachability, loss, and RTT as a live result bar.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/application/monitoring"
	"github.com/yuu61/deadman/internal/infrastructure/configfile"
	"github.com/yuu61/deadman/internal/infrastructure/hostinfo"
	"github.com/yuu61/deadman/internal/infrastructure/logfile"
	"github.com/yuu61/deadman/internal/infrastructure/prober"
	"github.com/yuu61/deadman/internal/infrastructure/termfont"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
	"github.com/yuu61/deadman/internal/presentation/tui"
)

// version is the build version shown in the TUI title bar. It is overridden at build
// time via -ldflags "-X main.version=..." (see the Makefile, which derives it from git
// describe); a plain `go install`/`go build` leaves it at "dev".
var version = "dev"

// usageLine is the command's synopsis, shown by -h and before a usage error.
const usageLine = "usage: deadman [options] configfile"

// flagValues are where the options land as they are parsed.
type flagValues struct {
	pace    monitoring.Pace
	blink   bool
	logDir  string
	check   bool
	format  bool
	write   bool
	display []config.Setting // the display settings given, in order.
}

// cliOption is one option: its long name and, if it has one, its short name, both naming
// the same flag. define registers it under name with usage. A backquoted word in usage
// names the option's value in -h, as [flag.UnquoteUsage] reads it.
type cliOption struct {
	short, long string
	usage       string
	define      func(fs *flag.FlagSet, name, usage string)
}

// typedOption is an option whose value lands in *p by one of the flag set's typed Var
// methods, such as (*flag.FlagSet).BoolVar, with the zero value as its default.
func typedOption[T any](
	short, long, usage string,
	define func(fs *flag.FlagSet, p *T, name string, value T, usage string),
	p *T,
) cliOption {
	var zero T

	return cliOption{
		short: short, long: long, usage: usage,
		define: func(fs *flag.FlagSet, name, usage string) { define(fs, p, name, zero, usage) },
	}
}

// settingOption is an option that gives a display setting: a word that read makes one of,
// added to *given. It is checked as it is parsed, so an unusable value is a usage error like
// any other wrong option, where a directive's falls back to the default.
func settingOption(
	short, long, usage string,
	read func(word string) (config.Setting, error),
	given *[]config.Setting,
) cliOption {
	set := func(word string) error {
		setting, err := read(word)
		if err == nil {
			err = tui.CheckSetting(setting)
		}

		if err == nil {
			*given = append(*given, setting)
		}

		return err
	}

	return readOption(short, long, usage, set)
}

// readOption is an option whose value set reads and stores, or refuses with an error.
func readOption(short, long, usage string, set func(word string) error) cliOption {
	return cliOption{
		short: short, long: long, usage: usage,
		define: func(fs *flag.FlagSet, name, usage string) { fs.Func(name, usage, set) },
	}
}

// numberError words a failed number as the flag package does for its own options.
func numberError(err error) error {
	if errors.Is(err, strconv.ErrRange) {
		return errors.New("value out of range")
	}

	return errors.New("parse error")
}

func readScale(word string) (config.Setting, error) {
	number, err := strconv.ParseFloat(word, 64)
	if err != nil {
		return nil, numberError(err)
	}

	return config.Scale(number), nil
}

func readSplit(word string) (config.Setting, error) {
	number, err := strconv.ParseInt(word, 0, strconv.IntSize)
	if err != nil {
		return nil, numberError(err)
	}

	return config.Split(number), nil
}

// readInterval is the set of an option that gives *interval in seconds.
func readInterval(interval *time.Duration) func(word string) error {
	return func(word string) error {
		seconds, err := strconv.ParseFloat(word, 64)
		if err != nil {
			return numberError(err)
		}

		given, err := monitoring.IntervalOf(seconds)
		if err == nil {
			*interval = given
		}

		return err
	}
}

func readGlyph(word string) (config.Setting, error) { return config.Glyph(word), nil }

// cliOptions are the command's options, landing in values, in the order -h lists them.
// Both the flag set and -h are made from them, so the two cannot disagree.
func cliOptions(values *flagValues) []cliOption {
	scaleUsage := fmt.Sprintf(
		"scale of ping RTT bar gap: `N` ms (default %g, decimals allowed)",
		resultbar.DefaultScale,
	)
	intervalUsage := fmt.Sprintf(
		"time between rounds: `SEC` seconds (default %g, decimals allowed)",
		monitoring.DefaultInterval.Seconds(),
	)
	glyphUsage := "RESULT bar glyph set `MODE`: " + tui.GlyphChoices() +
		" (default " + tui.GlyphAuto + ")"

	return []cliOption{
		settingOption("s", "scale", scaleUsage, readScale, &values.display),
		typedOption(
			"a", "async-mode", "send ping asynchronously",
			(*flag.FlagSet).BoolVar, &values.pace.Async,
		),
		readOption("i", "interval", intervalUsage, readInterval(&values.pace.Interval)),
		typedOption(
			"b", "blink-arrow", "blink arrow in async mode",
			(*flag.FlagSet).BoolVar, &values.blink,
		),
		typedOption(
			"l", "logging", "write log files under directory `DIR`",
			(*flag.FlagSet).StringVar, &values.logDir,
		),
		settingOption(
			"c", "split", "split the host list into `N` side-by-side columns (default 1)",
			readSplit, &values.display,
		),
		settingOption("g", "glyph", glyphUsage, readGlyph, &values.display),
		typedOption(
			"", "check", "check configuration without starting monitoring",
			(*flag.FlagSet).BoolVar, &values.check,
		),
		typedOption(
			"", "format", "check and format configuration to standard output",
			(*flag.FlagSet).BoolVar, &values.format,
		),
		typedOption(
			"w", "write", "write formatted configuration to file (requires --format)",
			(*flag.FlagSet).BoolVar, &values.write,
		),
	}
}

// newFlagSet registers options on a flag set, each short name as another name for its
// long one's value. The set prints nothing itself: execute reports a usage error and -h
// once, in its own form.
func newFlagSet(options []cliOption) *flag.FlagSet {
	fs := flag.NewFlagSet("deadman", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	for _, o := range options {
		o.define(fs, o.long, o.usage)

		if o.short != "" {
			fs.Var(fs.Lookup(o.long).Value, o.short, o.usage)
		}
	}

	return fs
}

// helpText is what -h prints: the synopsis, then each option under both its names with
// its value's name, as "-s, --scale N", and its usage.
func helpText() string {
	options := cliOptions(new(flagValues))
	fs := newFlagSet(options)

	names := make([]string, len(options))
	usages := make([]string, len(options))
	width := 0

	for i, o := range options {
		arg, usage := flag.UnquoteUsage(fs.Lookup(o.long))

		// A long-only option lines up under the long names, as GNU --help does.
		names[i] = "    --" + o.long
		if o.short != "" {
			names[i] = "-" + o.short + ", --" + o.long
		}

		if arg != "" {
			names[i] += " " + arg
		}

		usages[i] = usage
		width = max(width, len(names[i]))
	}

	var b strings.Builder

	b.WriteString(usageLine + "\n\noptions:\n")

	for i := range options {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, names[i], usages[i])
	}

	return b.String()
}

// cliArgs is the parsed command line: what to monitor and log (for the composition
// root), how to probe, and the display settings given (resolved by the TUI against the
// config).
type cliArgs struct {
	ConfigPath string
	LogDir     string
	Pace       monitoring.Pace
	Blink      bool
	Check      bool
	Format     bool
	Write      bool
	Display    []config.Setting
}

// parseArgs parses the command line. Flags may appear before or after the configfile;
// Go's flag package stops at the first non-flag argument, so parseIntermixed passes it
// each option and its value while collecting positionals and honoring the -- terminator.
func parseArgs(args []string) (cliArgs, error) {
	values := flagValues{pace: monitoring.Pace{Interval: monitoring.DefaultInterval}}

	fs := newFlagSet(cliOptions(&values))

	positional, err := parseIntermixed(fs, args)
	if err != nil {
		return cliArgs{}, err
	}

	if len(positional) < 1 {
		return cliArgs{}, errors.New("configfile is required")
	}
	// Exactly one configfile is accepted. Erroring on extras (rather than silently
	// using the first) also closes a `--` foot-gun: `deadman -- -a cfg.conf` previously
	// dropped cfg.conf and ran the nonexistent file "-a".
	if len(positional) > 1 {
		return cliArgs{}, fmt.Errorf(
			"only one configfile may be given, got %d: %v",
			len(positional), positional,
		)
	}

	if values.check && values.format {
		return cliArgs{}, errors.New("--check and --format cannot be combined")
	}

	if values.write && !values.format {
		return cliArgs{}, errors.New("--write requires --format")
	}

	return cliArgs{
		ConfigPath: positional[0],
		LogDir:     values.logDir,
		Pace:       values.pace,
		Blink:      values.blink,
		Check:      values.check,
		Format:     values.format,
		Write:      values.write,
		Display:    values.display,
	}, nil
}

func parseIntermixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string

	for len(args) > 0 {
		arg := args[0]
		if arg == "--" {
			return append(positional, args[1:]...), nil
		}

		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			args = args[1:]

			continue
		}

		count := min(optionArgCount(fs, arg), len(args))

		err := fs.Parse(args[:count])
		if err != nil {
			return nil, err
		}

		args = args[count:]
	}

	return positional, nil
}

// optionArgCount includes a separate value only for a known non-boolean flag. Parse
// itself remains responsible for invalid options, missing values and value syntax.
func optionArgCount(fs *flag.FlagSet, arg string) int {
	name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
	name, _, inline := strings.Cut(name, "=")

	option := fs.Lookup(name)
	if option == nil || inline {
		return 1
	}

	boolean, ok := option.Value.(interface{ IsBoolFlag() bool })
	if ok && boolean.IsBoolFlag() {
		return 1
	}

	return 2
}

// newService wires the application service to the real adapters (see newPorts). The
// returned LogWriter (nil without -l) must be closed once monitoring has stopped, to flush
// its queued lines.
func newService(configPath, logDir string) (*monitoring.Service, *logfile.LogWriter) {
	ports, logWriter := newPorts(configPath, logDir)

	return monitoring.NewService(ports), logWriter
}

// newPorts binds the application's ports to the real adapters: the probing modes, the
// config file at configPath (read at start and reread by a reload), this host's probing
// capabilities, and — with -l — the per-probe log files, written by the returned
// LogWriter. The session waits in real time.
func newPorts(configPath, logDir string) (monitoring.Ports, *logfile.LogWriter) {
	ports := monitoring.Ports{
		NewPinger:  prober.New,
		LoadConfig: func(ctx context.Context) (config.Config, error) { return configfile.Load(ctx, configPath) },
		Host:       prober.Host{},
	}

	var logWriter *logfile.LogWriter

	// Set Log only with a writer: a nil *LogWriter stored in the interface would not be
	// a nil ResultLog, and recording a result would call it.
	if logDir != "" {
		logWriter = logfile.NewLogWriter(logDir)
		ports.Log = logWriter
	}

	return ports, logWriter
}

// closeLog drains the queued log lines, if logging, reporting a write error. Monitoring
// has stopped, so no Log call races this Close.
func closeLog(w *logfile.LogWriter) error {
	if w == nil {
		return nil
	}

	return w.Close()
}

// run starts the TUI on m and blocks until it exits.
func run(m tui.Model) error {
	return runWithOptions(context.Background(), m)
}

// runWithOptions accepts program options for a controlled input/output surface.
func runWithOptions(parent context.Context, m tui.Model, options ...tea.ProgramOption) error {
	defer m.Close()

	ctx, cancel := context.WithCancel(parent)
	options = append([]tea.ProgramOption{
		tea.WithContext(ctx),
		tea.WithEnvironment(teaEnviron(os.Environ())),
	}, options...)
	p := tea.NewProgram(m, options...)
	done := tui.WatchTerminal(ctx, p)

	_, err := p.Run()

	cancel()

	terminalErr := <-done

	if err != nil {
		err = fmt.Errorf("run the terminal UI: %w", err)
	}

	return errors.Join(err, terminalErr)
}

// teaEnviron returns a copy of env for Bubble Tea's color detection, with the choice to
// draw without colors spelled as NO_COLOR=1. Colors go off for any non-empty NO_COLOR
// (no-color.org), and for CLICOLOR=0 unless CLICOLOR_FORCE is set to other than 0
// (bixense.com/clicolors), as termenv judged in v1. colorprofile reads NO_COLOR with
// [strconv.ParseBool], so "yes" or "0" would leave colors on, and ignores CLICOLOR=0.
func teaEnviron(env []string) []string {
	force := envValue(env, "CLICOLOR_FORCE")
	colorOff := envValue(env, "NO_COLOR") != "" ||
		(envValue(env, "CLICOLOR") == "0" && (force == "" || force == "0"))

	out := make([]string, 0, len(env)+1)

	for _, kv := range env {
		if !strings.HasPrefix(kv, "NO_COLOR=") {
			out = append(out, kv)
		}
	}

	if colorOff {
		out = append(out, "NO_COLOR=1")
	}

	return out
}

// envValue returns the value of name in env, from its last entry, or "" if it has none.
func envValue(env []string, name string) string {
	for _, kv := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(kv, name+"="); ok {
			return value
		}
	}

	return ""
}

// execute runs the command and returns its exit status after all cleanup.
func execute(
	argv []string,
	service func(string, string) (*monitoring.Service, *logfile.LogWriter),
	runUI func(tui.Model) error,
) int {
	args, err := parseArgs(argv)
	if errors.Is(err, flag.ErrHelp) {
		// -h/--help asked for the text, so it is the output, and success: on standard
		// output, as the GNU Coding Standards ask of --help.
		_, err = os.Stdout.WriteString(helpText())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)

			return 1
		}

		return 0
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, usageLine)
		fmt.Fprintln(os.Stderr, err)

		return 2
	}

	if args.Check || args.Format {
		err = processConfig(args, os.Stdout)
	} else {
		err = runMonitoring(args, service, runUI)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	return 0
}

func runMonitoring(
	args cliArgs,
	service func(string, string) (*monitoring.Service, *logfile.LogWriter),
	runUI func(tui.Model) error,
) error {
	svc, logWriter := service(args.ConfigPath, args.LogDir)

	session, loaded, err := svc.Open(context.Background(), args.Pace)
	if err != nil {
		return errors.Join(err, closeLog(logWriter))
	}

	host := hostinfo.Lookup(context.Background())
	m := tui.New(session, loaded, tui.Options{
		Hostname:    host.Name,
		HostAddress: host.Address,
		Version:     displayVersion(),
		Blink:       args.Blink,
		Display:     args.Display,
		// Bubble Tea draws on stdout, so that is the terminal whose font auto inspects.
		BlockGlyphsOK: func() bool {
			return termfont.CanRender(os.Stdout, resultbar.BarBlock.Chars())
		},
	})

	err = runUI(m)

	return errors.Join(err, closeLog(logWriter))
}

func main() {
	os.Exit(execute(os.Args[1:], newService, run))
}
