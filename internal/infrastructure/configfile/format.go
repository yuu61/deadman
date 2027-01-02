package configfile

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// Format orders target attributes and aligns target names, addresses and attributes
// with spaces. It keeps comments and blank lines, removes the leading BOM, and emits
// LF line endings with a final newline. Call Check first if invalid settings must be
// rejected; Format does not correct their meaning.
func Format(r io.Reader) (string, error) {
	var lines []formatLine

	err := scanLines(r, func(number int, raw string) {
		lines = append(lines, prepareFormatLine(number, raw))
	})
	if err != nil {
		return "", err
	}

	return alignLines(lines)
}

type formatLine struct {
	body    string
	comment string
	columns []string
}

func prepareFormatLine(number int, raw string) formatLine {
	kind, terminated := readLine(raw)
	if split, ok := kind.(columnBreakLine); ok {
		return formatLine{body: strings.TrimSpace(columnBreakMarker + " " + split.label)}
	}

	// Tabs are one byte, so comment offsets also apply to the original text. Keep
	// that text to preserve tabs and all other content inside quotes and comments.
	body := stripComment(strings.ReplaceAll(raw, "\t", " "))
	line := formatLine{
		body:    formatBody(raw[:len(body)]),
		comment: strings.TrimSpace(raw[len(body):]),
	}
	// Collapsing Unicode spaces can create a comment marker that was not one
	// before (e.g. a separator label containing ";　#"). Keep that body as written.
	verbatim := stripComment(line.body) != line.body
	if verbatim {
		line.body = verbatimBody(raw[:len(body)])
	}

	// A literal BOM in the first name must not become a file marker when its
	// indentation (or the actual file marker before it) is removed.
	if number == 1 && strings.HasPrefix(line.body, "\ufeff") {
		line.body = `""` + line.body
	}

	if target, ok := kind.(targetLine); ok && terminated && !verbatim {
		line.columns = targetColumns(line.body, target.fields)
	}

	return line
}

// verbatimBody keeps a body as written, except for the whitespace after it: alignLines
// puts its own space before a comment. Inside an unclosed quote that whitespace is part of
// the value, and stays.
func verbatimBody(body string) string {
	if _, terminated := tokenize(body); !terminated {
		return body
	}

	return strings.TrimRightFunc(body, unicode.IsSpace)
}

// targetColumns splits the normalized body of a target line of fields into its written
// name, address and optional attribute tail; a line of a name alone has no columns.
// Quoting stays verbatim, including mid-token quotes.
func targetColumns(body string, fields []string) []string {
	if len(fields) < 2 {
		return nil
	}

	columns := writtenFields(body)
	if len(columns) <= 2 {
		return columns
	}

	name, address, attributes := columns[0], columns[1], columns[2:]
	tail := strings.Join(orderedAttributes(attributes, fields[2:]), " ")

	// Moving an attribute that starts with '#' behind a word that ends in ';' would turn it
	// into a comment. Keep the written order, which has none (see prepareFormatLine).
	if line := strings.Join([]string{name, address, tail}, " "); stripComment(line) != line {
		tail = strings.Join(attributes, " ")
	}

	return []string{name, address, tail}
}

func alignLines(lines []formatLine) (string, error) {
	// Full-width characters occupy two cells; combining marks occupy none. Fix
	// ambiguous-width characters at one cell so locale does not change file output.
	width := runewidth.NewCondition()
	width.EastAsianWidth = false
	widths := [2]int{}

	for _, line := range lines {
		for index, column := range line.columns[:min(2, len(line.columns))] {
			widths[index] = max(widths[index], width.StringWidth(column))
		}
	}

	var output strings.Builder

	for index, line := range lines {
		start := output.Len()
		output.WriteString(line.alignedBody(widths, width))

		if line.body != "" && line.comment != "" {
			output.WriteByte(' ')
		}

		output.WriteString(line.comment)
		output.WriteByte('\n')

		// Padding must not produce a file the shared scanner cannot read back.
		if output.Len()-start > bufio.MaxScanTokenSize {
			return "", fmt.Errorf(
				"line %d: aligned line exceeds the configuration line size limit",
				index+1,
			)
		}
	}

	return output.String(), nil
}

func (line formatLine) alignedBody(widths [2]int, width *runewidth.Condition) string {
	if len(line.columns) == 0 {
		return line.body
	}

	var output strings.Builder

	for index, columnWidth := range widths {
		if index >= len(line.columns)-1 {
			break
		}

		column := line.columns[index]
		output.WriteString(column)
		padding := columnWidth - width.StringWidth(column) + 2
		output.WriteString(strings.Repeat(" ", padding))
	}

	output.WriteString(line.columns[len(line.columns)-1])

	return output.String()
}

// formatBody collapses the whitespace outside quotes and copies the rest byte for byte:
// the file may hold bytes that are not UTF-8, which a rune written back would replace.
func formatBody(body string) string {
	var output strings.Builder

	inQuote, space := false, false
	for index, char := range body {
		if !inQuote && unicode.IsSpace(char) {
			space = output.Len() > 0

			continue
		}

		if space {
			output.WriteByte(' ')

			space = false
		}

		_, size := utf8.DecodeRuneInString(body[index:])
		output.WriteString(body[index : index+size])

		if char == '"' {
			inQuote = !inQuote
		}
	}

	return output.String()
}
