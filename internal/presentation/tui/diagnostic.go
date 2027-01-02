package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/yuu61/deadman/internal/application/monitoring"
	"github.com/yuu61/deadman/internal/domain/probe"
)

// diagnosticLines words the application's diagnostics as header warnings. A remedy is a
// warning of its own, so a header too crowded to wrap them all still shows its start.
func diagnosticLines(diagnostics []monitoring.Diagnostic) []string {
	lines := make([]string, 0, len(diagnostics))
	for _, d := range diagnostics {
		lines = append(lines, formatDiagnostic(d)...)
	}

	return lines
}

// buildFailedLine words n targets that could not be built. Each shows its own reason in its
// RESULT column, so they share one line here.
func buildFailedLine(n int) string {
	what := "1 target"
	if n != 1 {
		what = fmt.Sprintf("%d targets", n)
	}

	return what + " could not be built and show a permanent failure, each with its reason " +
		"in RESULT; fix the config and reload (R)"
}

// reloadFailedLine words a reload whose config could not be read.
func reloadFailedLine(reason string) string { return "reload failed: " + reason }

// overflowLine words n warnings the header has no room for.
func overflowLine(n int) string {
	return fmt.Sprintf("... and %d more warnings; a taller terminal shows them", n)
}

// firstWarningLine words the only line of a header that has room for no other. The number
// leads, since a warning can be wider than the line, which cuts its end, and is short, so
// that a narrow terminal still shows what the warning is about.
func firstWarningLine(warnings []string) string {
	return fmt.Sprintf("1/%d: %s", len(warnings), warnings[0])
}

const (
	warningMark   = "! "  // leads the first line of a warning.
	warningIndent = "  "  // leads the lines it continues on.
	cutMark       = "..." // ends a warning that has more to say than its lines hold.
)

// warningLines is a warning as at most rows header lines of a terminal width cells wide.
func warningLines(warning string, width, rows int) []string {
	width -= len(warningMark)

	lines := wrapWords(warning, width)
	if len(lines) > rows {
		rest := strings.Join(lines[rows-1:], " ")
		lines = append(lines[:rows-1], ansi.Truncate(rest, width, cutMark))
	}

	for i := range lines {
		if i == 0 {
			lines[i] = warningMark + lines[i]
		} else {
			lines[i] = warningIndent + lines[i]
		}
	}

	return lines
}

// wrapWords breaks text at its spaces into lines of at most width cells. Only a word wider
// than a whole line is broken itself. ansi.Wrap always breaks at a hyphen too, which would
// split the names of targets and the commands of remedies.
func wrapWords(text string, width int) []string {
	var (
		lines []string
		line  string
		used  int // the cells line takes.
	)

	for word := range strings.FieldsSeq(text) {
		cells := ansi.StringWidth(word)

		if line != "" {
			if used+1+cells <= width {
				line += " " + word
				used += 1 + cells

				continue
			}

			lines = append(lines, line)
		}

		if cells > width {
			parts := strings.Split(ansi.Hardwrap(word, width, true), "\n")
			lines = append(lines, parts[:len(parts)-1]...)
			word = parts[len(parts)-1]
			cells = ansi.StringWidth(word)
		}

		line, used = word, cells
	}

	return append(lines, line)
}

// logDroppedLine words the result lines the log has dropped.
func logDroppedLine(n int) string {
	return fmt.Sprintf(
		"log: %d result lines dropped; the log directory cannot keep up with the probes", n,
	)
}

// logFailingLine words a storage failure the log is still in.
func logFailingLine(err string) string { return "log write failed: " + err }

// logRecoveredLine words a storage failure the log has recovered from, which left its
// lines of that time missing.
func logRecoveredLine(err string) string {
	return "log write failed earlier (writing again now): " + err
}

// formatDiagnostic words one diagnostic.
func formatDiagnostic(d monitoring.Diagnostic) []string {
	switch d := d.(type) {
	case monitoring.ProbeWarning:
		return probeWarningLines(d)
	case monitoring.BuildFailures:
		return []string{buildFailedLine(d.Count)}
	default:
		return []string{"unknown monitoring diagnostic"}
	}
}

// probeWarningLines words the warnings about how the targets will be probed.
func probeWarningLines(w monitoring.ProbeWarning) []string {
	switch d := w.(type) {
	case monitoring.DirectICMPUnavailable:
		return directICMPLines(d.Platform)
	case monitoring.NexthopICMPUnavailable:
		return nexthopICMPLines(d.Platform)
	case monitoring.SNMPDeprecated:
		return []string{
			"probe=snmp is deprecated; few agents implement its RFC 4560 remote ping: " +
				strings.Join(d.Targets, ", "),
		}
	case monitoring.StrictRPFilter:
		return []string{
			"rp_filter is strict: replies to cross-interface next-hop probes may be dropped " +
				"(set net.ipv4.conf.*.rp_filter to 2/loose or 0/off)",
		}
	default:
		return []string{"unknown probing diagnostic"}
	}
}

// nativeICMPUnknown is the ICMP diagnostic off Linux, where no specific remedy is known.
const nativeICMPUnknown = "native ICMP unavailable on this host; check socket permissions and platform support"

func directICMPLines(platform probe.OS) []string {
	if platform != probe.OSLinux {
		return []string{nativeICMPUnknown}
	}

	return []string{
		"native ICMP unavailable: neither raw nor datagram sockets can be opened; direct probes show ?",
		"fix: `sudo setcap cap_net_raw+ep <deadman>`, or check the datagram range with " +
			"`sysctl net.ipv4.ping_group_range`",
	}
}

func nexthopICMPLines(platform probe.OS) []string {
	if platform != probe.OSLinux {
		return []string{nativeICMPUnknown}
	}

	return []string{
		"native ICMP unavailable: raw sockets cannot be opened; next-hop probes show ?",
		"fix: `sudo setcap cap_net_raw+ep <deadman>`, or run deadman as root " +
			"(a next-hop needs CAP_NET_RAW; ping_group_range does not help it)",
	}
}
