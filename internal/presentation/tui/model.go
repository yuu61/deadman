// Package tui implements the deadman terminal UI with Bubble Tea. It follows the
// Elm architecture: Update mutates model state in a single goroutine (so target
// stats need no locks), View renders the whole screen each frame, and probes run
// in commands (goroutines) that feed results back as messages.
package tui

import (
	"fmt"
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/yuu61/deadman/internal/application/monitoring"
)

// Options holds what the TUI shows besides the monitored rows: facts about this host
// and build, the display flags from the command line, and the terminal's glyph
// capability. The composition root gathers them; the TUI only renders them.
type Options struct {
	Hostname    string
	HostAddress string
	Version     string // build version label shown in the title bar (Makefile -ldflags); "" = "dev".
	Blink       bool   // blink the in-flight arrows in async mode.
	Display     Flags  // display flags from the command line.
	// BlockGlyphsOK reports whether the terminal renders the block elements; it is
	// asked only when the glyph set is auto. nil counts as renderable.
	BlockGlyphsOK func() bool
}

// Model is the Bubble Tea model. Its state is grouped by concern: the link to the
// monitoring session, the view preferences the keys adjust, the layout the terminal size
// and the rows make of them, the probing indicator, and the look the terminal's colors
// make of the styles. The groups are embedded, so their fields and methods read as the
// model's own.
type Model struct {
	link
	viewPrefs
	layout
	indicator
	look

	opts        Options
	hostInfo    string
	fileColumns map[string]bool // the columns directives of the config being monitored, as written.
	flagWarns   []string        // warnings about the command-line flags; kept across reloads.
	configWarns []string        // warnings about the config being monitored (e.g. rp_filter).
	reloadWarns []string        // why the latest reload could not read the config; empty once one is applied.
	logDropped  int             // result lines the log has dropped, as the session last reported.
	logError    string          // the latest storage failure the log reported; "" while none has.
	logFailing  bool            // the log is still in that failure (false once it writes again).
	warnings    []string        // header warnings: reloadWarns, flagWarns, configWarns, then the log's.
}

// link ties the model to monitoring: the session, and the frontend's detached
// snapshots of its rows.
type link struct {
	session *monitoring.Session // owns the rows; schedules, records, reloads and cancels the probes.
	inbox   *inbox              // the events of finished tasks, on their way to the session.
	lines   []monitoring.Line   // the table's lines in config order, with detached snapshots.
	labels  []string            // each line's VIA label; a line's plan changes only with the table.
}

// indicator shows the probing as last reported by the session: the spinner and the
// arrows.
type indicator struct {
	async    bool   // targets are probed in parallel (the session's mode, fixed at start).
	tick     int    // round counter, drives the spinner.
	arrowIdx int    // sync mode: target currently being probed.
	blinkOn  bool   // async + blink: arrow visibility toggle.
	inflight []bool // async mode: which rows are being probed, as last reported.
}

// New builds the model over an open session, with loaded the session's config read:
// its display directives are resolved against the command-line flags, and its warnings
// are shown in the header.
func New(session *monitoring.Session, loaded monitoring.Loaded, opts Options) Model {
	prefs, flagWarns := resolveDisplay(opts.Display, loaded.Display, opts.BlockGlyphsOK)

	m := Model{
		session:     session,
		inbox:       &inbox{},
		viewPrefs:   prefs,
		async:       session.Async(),
		opts:        opts,
		hostInfo:    formatHostInfo(opts.Hostname, opts.HostAddress),
		fileColumns: knownColumns(loaded.Display.Columns),
		flagWarns:   flagWarns,
		configWarns: diagnosticLines(loaded.Warnings),
	}

	return m.composeWarnings().refreshRows()
}

// formatHostInfo renders facts supplied by the composition root.
func formatHostInfo(host, address string) string {
	if host == "" {
		host = "unknown"
	}

	if address != "" {
		return fmt.Sprintf("From: %s (%s)", host, address)
	}

	return "From: " + host
}

// reloadMsg asks for a config reload (SIGHUP on Unix; the R key calls the same
// Session.Reload directly).
type reloadMsg struct{}

// Init starts the first ping round immediately.
func (m Model) Init() tea.Cmd {
	return m.inbox.command(m.session.Start())
}

// Update is the Elm-style state transition. It dispatches each message kind to a
// dedicated handler; the handlers do the real work so this stays a thin router.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m = m.recalcWidths()
		m = m.clampScroll()

		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.ColorProfileMsg:
		return m.handleColorProfile(msg.Profile)
	case tea.BackgroundColorMsg:
		return m.handleBackground(msg), nil
	case reloadMsg:
		return m, m.inbox.command(m.session.Reload())
	case eventsReady:
		return m.handleMonitoring(m.inbox.take())
	}

	return m, nil
}

// Close stops monitoring and any pending reload, including after a program error or
// kill.
func (m Model) Close() { m.session.Close() }

// handleColorProfile restyles the screen for the color profile Bubble Tea detected and,
// when there is color to draw, asks the terminal for its background. The reply comes
// back as a BackgroundColorMsg through Bubble Tea's own input reader, so it is never read
// as a keystroke. Until it comes, and on a terminal that never answers, the background
// counts as dark.
func (m Model) handleColorProfile(p colorprofile.Profile) (tea.Model, tea.Cmd) {
	m.look = newLook(p, m.bg)
	if !m.colored {
		return m, nil
	}

	return m, tea.RequestBackgroundColor
}

// handleBackground restyles the screen for the background the terminal answered with.
func (m Model) handleBackground(msg tea.BackgroundColorMsg) Model {
	bg := darkBackground
	if !msg.IsDark() {
		bg = lightBackground
	}

	m.look = newLook(m.profile, bg)

	return m
}

// composeWarnings builds the header warning list. A failed reload leads: it answers the
// operator's request, and a header too short for every warning cuts the tail. Then come
// the flag warnings (e.g. an invalid -s), the config's startup/build warnings, and the
// log's dropped lines. New, a finished reload and a dropped log line all go through it, so
// a reload that regenerates the config warnings cannot silently drop the flag ones — the
// rejected flag they describe is still in force-by-fallback after a reload — nor the
// log's, which counts over the whole run.
func (m Model) composeWarnings() Model {
	w := slices.Concat(m.reloadWarns, m.flagWarns, m.configWarns)
	if m.logDropped > 0 {
		w = append(w, logDroppedLine(m.logDropped))
	}

	switch {
	case m.logError == "":
	case m.logFailing:
		w = append(w, logFailingLine(m.logError))
	default:
		w = append(w, logRecoveredLine(m.logError))
	}

	m.warnings = w

	return m
}

// refreshRows takes the session's detached table, and labels its lines.
func (m Model) refreshRows() Model {
	m.lines = m.session.Table()

	m.labels = make([]string, len(m.lines))
	for i, line := range m.lines {
		m.labels[i] = rowLabel(line)
	}

	m = m.refreshSections()

	return m
}

// handleMonitoring feeds the finished tasks' events to the session one by one, and runs the
// tasks it answers with.
func (m Model) handleMonitoring(events []monitoring.Event) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	for _, event := range events {
		out := m.session.Update(event, time.Now())
		m = m.showTransition(out)

		for _, task := range out.Tasks {
			cmds = append(cmds, m.inbox.command(task))
		}
	}

	return m, tea.Batch(cmds...)
}

// showTransition adapts what an event changed to visual feedback. Scheduling,
// cancellation, stale-event rejection, result recording and reload sequencing belong to
// Session; the model keeps display copies of what it reports.
func (m Model) showTransition(out monitoring.Transition) Model {
	m = m.showProbing(out)

	if out.Reload != nil {
		m = m.showReload(out.Reload)
	}

	if out.Recorded != nil {
		m = m.showRecorded(*out.Recorded)
	}

	if out.LogDropped > 0 {
		m = m.showLogDropped(out.LogDropped)
	}

	// Only a recorded result carries the log's status; other transitions leave it nil.
	if out.Recorded != nil {
		m = m.showLogHealth(out.LogError)
	}

	return m
}

// showProbing steps the probing indicator as a transition reports it: the spinner, the
// blinking, the sync arrow and the async in-flight rows.
func (m Model) showProbing(out monitoring.Transition) Model {
	if out.RoundStarted {
		m.tick++
		if m.opts.Blink {
			m.blinkOn = !m.blinkOn
		}
	}

	// The spinner takes a second step when an async pass completes; a sync pass
	// advances it once, at its start.
	if out.RoundCompleted && m.async {
		m.tick++
	}

	if out.Probing != nil {
		m.arrowIdx = *out.Probing
	}

	if out.Inflight != nil {
		m.inflight = out.Inflight
	}

	return m
}

// showRecorded follows a recorded row to its new reading, which also ends its probe of
// the round, widening the stat columns if it needs them wider.
func (m Model) showRecorded(r monitoring.Recorded) Model {
	if row, ok := m.lines[r.Index].(monitoring.Monitored); ok {
		row.Target = row.Target.Advance(r.Reading)
		m.lines[r.Index] = row
	}

	if r.Index < len(m.inflight) {
		m.inflight[r.Index] = false
	}

	return m.growStatWidths(r.Reading.Stats)
}

// showLogDropped shows how many result lines the log has dropped. The warning's first
// appearance adds a header line, so only then is the layout recomputed.
func (m Model) showLogDropped(n int) Model {
	first := m.logDropped == 0
	m.logDropped = n
	m = m.composeWarnings()

	if first {
		m = m.recalcWidths().clampScroll()
	}

	return m
}

// showLogHealth shows the log's storage status as a recorded result reports it: a failure
// while it lasts, and once the log writes again, that it failed earlier — the log lacks
// the lines of that time. Nothing changes while the status does not.
func (m Model) showLogHealth(err error) Model {
	failing, text := err != nil, m.logError
	if failing {
		text = err.Error()
	}

	if failing == m.logFailing && text == m.logError {
		return m
	}

	first := m.logError == ""
	m.logError, m.logFailing = text, failing
	m = m.composeWarnings()

	if first {
		m = m.recalcWidths().clampScroll()
	}

	return m
}

// showReload shows a finished reload. When it was applied, its warnings replace the
// config ones, and the model takes the new rows' snapshots. Automatic separator blanks
// are already included in the session's table. Interactive display preferences keep
// their live values (the operator may have changed them with keys), except that columns
// directives edited since the last applied read set the column visibility: they are
// compared as written, not with what the keys made of them. When the config could not be
// read, the rows and the warnings about them stay, and the failure joins them. The
// header's height follows the warnings, so the layout is recomputed either way.
func (m Model) showReload(outcome monitoring.ReloadOutcome) Model {
	switch r := outcome.(type) {
	case monitoring.ReloadApplied:
		m.configWarns, m.reloadWarns = diagnosticLines(r.Warnings), nil
		m = m.refreshRows()

		if columns := knownColumns(r.Display.Columns); !maps.Equal(m.fileColumns, columns) {
			m.fileColumns = columns
			m.visible = buildVisible(columns)
		}
	case monitoring.ReloadFailed:
		m.reloadWarns = []string{reloadFailedLine(r.Reason)}
	default:
		// Unreachable: monitoring.ReloadOutcome is a closed set, each kind cased above.
	}

	m = m.composeWarnings().recalcWidths().clampScroll()

	return m
}

// rows returns the frontend-owned snapshots, refreshed by monitoring events.
func (m Model) rows() []monitoring.Line { return m.lines }

// refreshActiveRows updates snapshots after resetting statistics, preserving static rows.
func (m Model) refreshActiveRows() Model {
	return m.refreshRows().recalcWidths().clampScroll()
}
