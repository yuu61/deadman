package configfile

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yuu61/deadman/internal/application/config"
)

// reservedWords are the first words that make a line something other than a target: every
// directive, in both cases, and separators.
func reservedWords() []string {
	keywords := slices.Sorted(maps.Keys(directives))
	upper := strings.Fields(strings.ToUpper(strings.Join(keywords, " ")))

	return slices.Concat([]string{"-", "---"}, keywords, upper)
}

// A first word that opens with a quote is a target's name whatever it spells, for
// monitoring, --check and --format alike.
func TestQuotedFirstWordNamesATarget(t *testing.T) {
	for _, word := range reservedWords() {
		// The quote may close before the word ends; what counts is that the word opens
		// with it.
		for _, written := range []string{`"` + word + `"`, `""` + word, `"` + word[:1] + `"` + word[1:]} {
			t.Run(written, func(t *testing.T) {
				input := " \t　" + written + " 192.0.2.1 port=80 probe=tcp\n"

				cfg, err := Parse(strings.NewReader(input))
				if err != nil {
					t.Fatal(err)
				}

				if got := target(t, cfg, 0); got.Name != word || got.Addr != "192.0.2.1" {
					t.Errorf("target = %+v, want %q at 192.0.2.1", got, word)
				}

				none := config.Display{Columns: map[string]bool{}}
				if len(cfg.Lines) != 1 || !reflect.DeepEqual(cfg.Display, none) {
					t.Errorf("config = %+v, want one target and no display setting", cfg)
				}

				diagnostics, asked := checkedSettings(t, input)
				if len(diagnostics) != 0 || len(asked) != 0 {
					t.Errorf("Check = %+v, asking about %#v", diagnostics, asked)
				}

				want := written + "  192.0.2.1  probe=tcp port=80\n"

				formatted, err := Format(strings.NewReader(input))
				if err != nil || formatted != want {
					t.Errorf("Format = %q, %v; want %q", formatted, err, want)
				}
			})
		}
	}
}

// Without a quote at its start, the first word keeps its meaning: a quote further into it
// or in a later word changes nothing.
func TestUnquotedFirstWordKeepsItsMeaning(t *testing.T) {
	const input = "sp\"lit\" 3\nscale \"5\"\n-\"--\" Servers\n--- \"192.0.2.1\"\n"

	cfg, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}

	want := []config.Line{
		config.Separator{Label: "Servers"}, config.Separator{Label: "192.0.2.1"},
	}
	if !reflect.DeepEqual(cfg.Lines, want) || cfg.Display.Cols != 3 || cfg.Display.Scale != 5 {
		t.Errorf("config = %+v, want two separators, split 3 and scale 5", cfg)
	}

	diagnostics, asked := checkedSettings(t, input)

	settings := []config.Setting{config.Split(3), config.Scale(5)}
	if len(diagnostics) != 0 || !reflect.DeepEqual(asked, settings) {
		t.Errorf("Check = %+v, asking about %#v; want %#v", diagnostics, asked, settings)
	}

	formatted, err := Format(strings.NewReader(input))
	if err != nil || formatted != input {
		t.Errorf("Format = %q, %v; want it unchanged", formatted, err)
	}
}
