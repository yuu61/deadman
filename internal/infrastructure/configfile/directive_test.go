package configfile

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yuu61/deadman/internal/application/config"
)

// checkedSettings runs Check over a config, and returns its diagnostics and the settings
// it asked checkSetting about.
func checkedSettings(t *testing.T, input string) ([]Diagnostic, []config.Setting) {
	t.Helper()

	var asked []config.Setting

	diagnostics, err := Check(strings.NewReader(input), func(s config.Setting) error {
		asked = append(asked, s)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return diagnostics, asked
}

func parsedDisplay(t *testing.T, input string) []config.Setting {
	t.Helper()

	cfg, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}

	if len(cfg.Lines) != 0 {
		t.Fatalf("%q became %+v", input, cfg.Lines)
	}

	return cfg.Display
}

// Every directive reads the same setting for monitoring and for --check. A value too many
// is --check's one complaint about its line, whatever the first value is worth, while
// monitoring takes the first value.
func TestDirectivesReadOneSettingForParseAndCheck(t *testing.T) {
	samples := map[string]struct {
		word    string
		setting config.Setting
	}{
		"columns":         {"min=off", config.Column{Key: "MIN"}},
		"scale":           {"2.5", config.Scale(2.5)},
		"precision":       {"ms.1", config.Precision("ms.1")},
		"split":           {"3", config.Split(3)},
		"glyph":           {"digit", config.Glyph("digit")},
		"compact_header":  {"on", config.CompactHeader(true)},
		"timeline":        {"on", config.Timeline(true)},
		"separator_blank": {"on", config.SeparatorBlank(true)},
	}

	for keyword, d := range directives {
		t.Run(keyword, func(t *testing.T) {
			c, ok := samples[keyword]
			if !ok {
				t.Fatal("no sample for this directive")
			}

			line := strings.ToUpper(keyword) + " " + c.word
			want := []config.Setting{c.setting}

			got, asked := checkedSettings(t, line)
			if len(got) != 0 || !slices.Equal(asked, want) {
				t.Errorf("Check(%q) = %+v, asking about %#v", line, got, asked)
			}

			if display := parsedDisplay(t, line); !slices.Equal(display, want) {
				t.Errorf("Parse(%q) = %#v, want %#v", line, display, want)
			}

			if d.many {
				return
			}

			line += " extra"

			got, asked = checkedSettings(t, line)
			if len(got) != 1 || !strings.Contains(got[0].Problem, "exactly one value") ||
				len(asked) != 0 {
				t.Errorf("Check(%q) = %+v, asking about %#v", line, got, asked)
			}

			if display := parsedDisplay(t, line); !slices.Equal(display, want) {
				t.Errorf("Parse(%q) = %#v, want %#v", line, display, want)
			}
		})
	}
}

// The words of a columns line are read each on its own, in order: a wrong one is reported
// and ignored, and does not keep the others from being checked and applied.
func TestColumnsReadsEachWord(t *testing.T) {
	const line = "columns min=off MAX =on avg=maybe jit=on"

	got, asked := checkedSettings(t, line)

	problems := make([]string, len(got))
	for i, d := range got {
		problems[i] = d.Problem
	}

	want := []string{
		"columns expects KEY=on|off attributes",
		"columns expects KEY=on|off attributes",
		"columns avg: " + errUnknownBool.Error(),
	}
	if !reflect.DeepEqual(problems, want) {
		t.Errorf("Check(%q) = %q, want %q", line, problems, want)
	}

	settings := []config.Setting{
		config.Column{Key: "MIN"},
		config.Column{Key: "JIT", Visible: true},
	}
	if !slices.Equal(asked, settings) {
		t.Errorf("Check(%q) asked about %#v, want %#v", line, asked, settings)
	}

	if display := parsedDisplay(t, line); !slices.Equal(display, settings) {
		t.Errorf("Parse(%q) = %#v, want %#v", line, display, settings)
	}
}
