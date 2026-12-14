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
	"strings"

	tea "github.com/charmbracelet/bubbletea"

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

// cliArgs is the parsed command line: what to monitor and log (for the composition
// root), how to probe, and the display flags (resolved by the TUI against the config).
type cliArgs struct {
	ConfigPath string
	LogDir     string
	Async      bool
	Blink      bool
	Check      bool
	Format     bool
	Write      bool
	Display    tui.Flags
}

const cliUsage = "usage: deadman [options] configfile"

type cliOptions struct {
	flags *flag.FlagSet
	args  cliArgs
	help  []string
}

func (o *cliOptions) add(short, long, value, usage string, bind func(string, string)) {
	bind(long, usage)

	label := "--" + long

	if short != "" {
		bind(short, usage)
		label = "-" + short + ", " + label
	}

	if value != "" {
		label += " " + value
	}

	o.help = append(o.help, "  "+label+"\t"+usage)
}

func (o *cliOptions) boolFlag(target *bool, short, long, usage string) {
	o.add(short, long, "", usage, func(name, help string) {
		o.flags.BoolVar(target, name, false, help)
	})
}

func (o *cliOptions) displayFlags() {
	scaleUsage := fmt.Sprintf(
		"scale of ping RTT bar gap (ms, default %g, decimals allowed)",
		resultbar.DefaultScale,
	)
	o.add("s", "scale", "N", scaleUsage, func(name, usage string) {
		o.flags.Float64Var(&o.args.Display.Scale, name, 0, usage)
	})

	columnUsage := "split the host list into N side-by-side columns (default 1)"
	o.add("c", "split", "N", columnUsage, func(name, usage string) {
		o.flags.IntVar(&o.args.Display.Cols, name, 0, usage)
	})

	glyphUsage := "RESULT bar glyph: " + tui.GlyphChoices() + " (default " + tui.GlyphAuto + ")"
	o.add("g", "glyph", "MODE", glyphUsage, func(name, usage string) {
		o.flags.Func(name, usage, o.setGlyph)
	})
}

func (o *cliOptions) setGlyph(value string) error {
	err := tui.CheckGlyph(value)
	if err != nil {
		return err
	}

	o.args.Display.Glyph = value

	return nil
}

// newCLIOptions registers the accepted spellings and describes each option once in help.
func newCLIOptions() *cliOptions {
	o := &cliOptions{flags: flag.NewFlagSet("deadman", flag.ContinueOnError)}
	o.flags.SetOutput(io.Discard) // execute owns all CLI diagnostics.
	o.displayFlags()
	o.boolFlag(&o.args.Async, "a", "async-mode", "send ping asynchronously")
	o.boolFlag(&o.args.Blink, "b", "blink-arrow", "blink arrow in async mode")
	o.add("l", "logging", "DIR", "directory for log files", func(name, usage string) {
		o.flags.StringVar(&o.args.LogDir, name, "", usage)
	})
	o.boolFlag(&o.args.Check, "", "check", "check configuration without starting monitoring")
	o.boolFlag(&o.args.Format, "", "format", "check and format configuration to standard output")
	o.boolFlag(
		&o.args.Write,
		"w",
		"write",
		"write formatted configuration to file (requires --format)",
	)

	return o
}

// parseArgs parses the command line. Flags may appear before or after the configfile;
// Go's flag package stops at the first non-flag argument, so parseIntermixed passes it
// each option and its value while collecting positionals and honoring the -- terminator.
func parseArgs(argv []string) (cliArgs, error) {
	options := newCLIOptions()
	args := &options.args

	positional, err := parseIntermixed(options.flags, argv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return cliArgs{}, cliHelpError(strings.Join(options.help, "\n"))
		}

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

	if args.Check && args.Format {
		return cliArgs{}, errors.New("--check and --format cannot be combined")
	}

	if args.Write && !args.Format {
		return cliArgs{}, errors.New("--write requires --format")
	}

	args.ConfigPath = positional[0]
	args.Display.ScaleSet = flagGiven(options.flags, "s", "scale")
	args.Display.ColsSet = flagGiven(options.flags, "c", "split")

	return *args, nil
}

// cliHelpError carries the registered options to execute without printing during parsing.
type cliHelpError string

func (h cliHelpError) Error() string { return string(h) }
func (cliHelpError) Unwrap() error   { return flag.ErrHelp }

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

// flagGiven reports whether a flag under any of names was actually given on the command
// line. It distinguishes an explicit `-s 0` or `-c 0` (a rejected value the TUI warns
// about) from an unset flag — the parsed value cannot, since both leave it at the flag's
// 0 default — by asking the flag set which flags were set.
func flagGiven(fs *flag.FlagSet, names ...string) bool {
	given := false

	fs.Visit(func(f *flag.Flag) {
		given = given || slices.Contains(names, f.Name)
	})

	return given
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
	// Ask the terminal for its background now, while nothing else reads stdin.
	tui.DetectBackground()

	ctx, cancel := context.WithCancel(parent)
	options = append([]tea.ProgramOption{tea.WithAltScreen(), tea.WithContext(ctx)}, options...)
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

// execute runs the command and returns its exit status after all cleanup.
func execute(
	argv []string,
	service func(string, string) (*monitoring.Service, *logfile.LogWriter),
	runUI func(tui.Model) error,
) int {
	args, err := parseArgs(argv)
	if err != nil {
		help, isHelp := errors.AsType[cliHelpError](err)
		if isHelp {
			fmt.Fprintln(os.Stderr, cliUsage)
			fmt.Fprintln(os.Stderr, help.Error())

			return 0
		}

		fmt.Fprintln(os.Stderr, cliUsage)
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

	session, loaded, err := svc.Open(context.Background(), args.Async)
	if err != nil {
		return errors.Join(err, closeLog(logWriter))
	}

	host := hostinfo.Lookup(context.Background())
	m := tui.New(session, loaded, tui.Options{
		Hostname:    host.Name,
		HostAddress: host.Address,
		Version:     version,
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
