// Package configfile reads deadman configuration files into a config.Config.
//
// The grammar: tabs become spaces, full-line "#" comments and ";#" trailers are
// stripped, blank lines are skipped, and the remaining "NAME ADDRESS
// key=value..." line is split into fields on whitespace. A field may be wrapped in
// double quotes to include spaces — most usefully the name ("My Host" 1.2.3.4) —
// and the quotes are removed. A lone "#blank" requests an empty display row, and
// "#pane [description]" marks where a split column begins. A first field that is a
// directive's keyword or matches ^-+$ (a visual separator, whose remaining fields form the
// label) makes the line that; one that opens with a double quote is always a target's name.
package configfile

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/yuu61/deadman/internal/application/config"
)

const (
	blankMarker       = "#blank"
	columnBreakMarker = "#pane"
)

// errUnknownBool reports a word that is neither a truthy nor a falsy spelling.
var errUnknownBool = errors.New("configfile: unrecognized boolean word")

// parseBool reads a boolean word of the config language, case-insensitively: truthy
// on/true/yes/1, falsy off/false/no/0. Any other word (including "") returns
// errUnknownBool, so a caller keeps its own default and can tell "explicitly set" from
// "absent". The "columns" directive and the boolean target attributes (verify=) share
// it, so the file has one boolean vocabulary.
func parseBool(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "on", "true", "yes", "1":
		return true, nil
	case "off", "false", "no", "0":
		return false, nil
	default:
		return false, errUnknownBool
	}
}

// Parse reads a deadman config from r and returns the parsed targets plus the display
// directives.
func Parse(r io.Reader) (config.Config, error) {
	cfg := config.Config{Display: config.Display{Columns: map[string]bool{}}}

	err := scanLines(r, func(_ int, raw string) {
		line, terminated := readLine(raw)

		switch l := line.(type) {
		case emptyLine:
			// Nothing to show.
		case blankLine:
			cfg.Lines = append(cfg.Lines, config.Blank{})
		case columnBreakLine:
			cfg.Lines = append(cfg.Lines, config.ColumnBreak{Label: l.label})
		case directiveLine:
			applyReadings(&cfg.Display, l.readings)
		case separatorLine:
			cfg.Lines = append(cfg.Lines, config.Separator{Label: l.label})
		case targetLine:
			target := parseTarget(l.fields)
			if !terminated {
				target = malformed(l.fields, openQuoteProblem)
			}

			cfg.Lines = append(cfg.Lines, target)
		default:
			panic("unhandled config line")
		}
	})

	return cfg, err
}

// scanLines shares physical line numbering, CRLF handling and the scanner's size
// limit between parsing, checking and formatting. Strip only the first-line BOM:
// Windows editors commonly emit it, but it is not part of the first token. All carriage
// returns before the newline belong to the line ending: the scanner drops only one, so
// text kept from an open quote would lose another each time it is formatted.
func scanLines(r io.Reader, visit func(int, string)) error {
	scanner := bufio.NewScanner(r)
	for number := 1; scanner.Scan(); number++ {
		line := strings.TrimRight(scanner.Text(), "\r")
		if number == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}

		visit(number, line)
	}

	return scanner.Err()
}

// isBlankMarker checks the entire physical line before comment stripping or
// tokenization can turn other content into a standalone marker.
func isBlankMarker(line string) bool {
	return strings.EqualFold(strings.TrimSpace(line), blankMarker)
}

// columnBreakLabel reads a description as plain text. Keeping the
// marker comment-shaped avoids reserving another possible target name.
func columnBreakLabel(line string) (string, bool) {
	marker, label := strings.TrimSpace(line), ""
	if index := strings.IndexFunc(marker, unicode.IsSpace); index >= 0 {
		marker, label = marker[:index], strings.TrimSpace(marker[index:])
	}

	return label, strings.EqualFold(marker, columnBreakMarker)
}

// stripComment removes a comment from a config line: a whole-line comment (the
// first non-blank rune is '#', after any indentation) yields "", and a ';#' trailer
// (a ';' followed by optional spaces and a '#', outside any double-quoted span)
// truncates the line at the ';'. It is quote-aware, so a '#'/';#' inside a quoted
// attribute value is preserved — quote a value to keep a literal ';#'. Tabs are
// already collapsed to spaces by the caller before this runs. A standalone #blank
// marker is preserved as an explicit display row rather than removed as a comment.
func stripComment(line string) string {
	if isBlankMarker(line) {
		return line
	}

	if t := strings.TrimSpace(line); t == "" || t[0] == '#' {
		return "" // blank line or whole-line comment.
	}

	inQuote := false

	for i, r := range line {
		switch r {
		case '"':
			inQuote = !inQuote
		case ';':
			if inQuote {
				continue
			}

			if rest := strings.TrimLeft(line[i+1:], " "); strings.HasPrefix(rest, "#") {
				return line[:i]
			}
		default:
			// Ordinary content rune.
		}
	}

	return line
}

// tokenize splits a config line into whitespace-separated fields, honoring
// double-quoted spans so a field (typically the name) may contain spaces:
//
//	"Cloudflare via MGMT" 1.1.1.1 nexthop=10.98.38.9
//
// The surrounding quotes are removed and whitespace inside them is preserved;
// quoting works mid-token too (key="/a b" yields key=/a b). It replaces
// [strings.Fields] and behaves identically for unquoted input. stripComment is
// quote-aware, so quotes DO protect a '#'/';#' comment marker inside a value. Only
// the double quote is special; a single quote is a literal character.
//
// terminated is false when an opening quote had no closing one: the rest of the
// line is then absorbed into the final field, so a target line is refused rather than
// mis-bound (openQuoteProblem).
func tokenize(line string) ([]string, bool) {
	var (
		tokens  []string
		cur     strings.Builder
		inQuote bool
		started bool // current token has begun (covers an empty quoted "").
	)

	for _, r := range line {
		switch {
		case r == '"':
			inQuote = !inQuote

			started = true
		case inQuote:
			cur.WriteRune(r)
		case unicode.IsSpace(r):
			if started {
				tokens = append(tokens, cur.String())
				cur.Reset()

				started = false
			}
		default:
			cur.WriteRune(r)

			started = true
		}
	}

	if started {
		tokens = append(tokens, cur.String())
	}

	return tokens, !inQuote
}

// openQuoteProblem is what is wrong with a line whose double quote was left open.
const openQuoteProblem = "unterminated double quote"

// malformed refuses the target line of fields for problem, keeping its name and address as
// written.
func malformed(fields []string, problem string) config.Line {
	return config.Malformed{Name: fields[0], Addr: addrOf(fields), Problem: problem}
}

// addrOf is the address of a target line of fields, "" if it was left out altogether.
func addrOf(fields []string) string {
	if len(fields) < 2 {
		return ""
	}

	return fields[1]
}

// parseTarget reads the fields of a target line. A line that describes no probe is refused
// with its first problem. An address left out altogether is Compile's to report.
func parseTarget(fields []string) config.Line {
	addr := addrOf(fields)

	// No address or host name holds a "=", so this is an attribute of a line whose address
	// was left out. Taken as the address, it would be looked up as a host name. The problem
	// names the attribute alone, since its value may be a password.
	if key, _, attribute := strings.Cut(addr, "="); attribute {
		return malformed(fields, fmt.Sprintf(
			"address is missing: found attribute %q where the address goes", key,
		))
	}

	attrs, problem := parseAttributes(fields[min(2, len(fields)):])
	if problem != "" {
		return malformed(fields, problem)
	}

	params, err := parseProbe(attrs)
	if err != nil {
		return malformed(fields, err.Error())
	}

	return config.Target{Name: fields[0], Addr: addr, Params: params}
}

// parseAttributes collects a target line's key=value fields. The first bare word (no "="),
// repeated key or empty value is the line's problem. A value is never empty, so an
// attribute is either written with one or omitted — no attribute has a third, "written
// empty" state that a default could silently take over.
func parseAttributes(fields []string) (map[string]string, string) {
	attrs := map[string]string{}

	for i, kv := range fields {
		key, value, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, bareWordProblem(fields[:i], kv)
		}

		if _, duplicate := attrs[key]; duplicate {
			return nil, "duplicate attribute: " + key
		}

		if value == "" {
			return nil, fmt.Sprintf("attribute %q needs a value", key)
		}

		attrs[key] = value
	}

	return attrs, ""
}

// bareWordProblem says where word, a field without a "=", follows the attributes before it.
// After an attribute it is not quoted: it may be the rest of a password written with a
// space, and --check's output ends up in logs.
func bareWordProblem(before []string, word string) string {
	if len(before) == 0 {
		return fmt.Sprintf(
			"unexpected word %q after the address; attributes are key=value, "+
				"and a name with spaces needs double quotes", word,
		)
	}

	key, _, _ := strings.Cut(before[len(before)-1], "=")

	return fmt.Sprintf(
		"unexpected word after attribute %q; attributes are key=value, "+
			"and a value with spaces needs double quotes", key,
	)
}

// Load opens and parses the config file at path. Its errors are the file's open and
// read errors as they are, so the CLI and a failed reload report them unchanged.
func Load(ctx context.Context, path string) (config.Config, error) {
	err := ctx.Err()
	if err != nil {
		return config.Config{}, err
	}

	// #nosec G304 -- path is the operator-supplied config file, not remote input.
	f, err := os.Open(path)
	if err != nil {
		return config.Config{}, err
	}
	defer func() { _ = f.Close() }()

	// A local file reads in an instant, and a read that blocks could not be interrupted
	// by a check between reads anyway: a reload canceled meanwhile is discarded by its
	// caller.
	return Parse(f)
}
