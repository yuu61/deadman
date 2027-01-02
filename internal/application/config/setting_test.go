package config

import (
	"math"
	"slices"
	"testing"
)

// The last setting of a kind is in effect, whatever its value: whether it is usable is the
// frontend's call, and an unusable one does not bring an earlier one back. Each column is a
// kind of its own.
func TestEffective(t *testing.T) {
	for _, c := range []struct {
		name           string
		settings, want []Setting
	}{
		{"none", nil, nil},
		{"the last scale", []Setting{Scale(5), Split(2), Scale(0)}, []Setting{Split(2), Scale(0)}},
		{"after a value not equal to itself", []Setting{Scale(math.NaN()), Scale(2)}, []Setting{Scale(2)}},
		{
			"each column",
			[]Setting{Column{"MIN", false}, Column{"MAX", false}, Column{"MIN", true}},
			[]Setting{Column{"MAX", false}, Column{"MIN", true}},
		},
		{
			"one of every kind",
			[]Setting{
				Scale(1), Split(1), Precision("ms"), Glyph("auto"), CompactHeader(true),
				Timeline(true), SeparatorBlank(true),
			},
			[]Setting{
				Scale(1), Split(1), Precision("ms"), Glyph("auto"), CompactHeader(true),
				Timeline(true), SeparatorBlank(true),
			},
		},
	} {
		if got := Effective(c.settings); !slices.Equal(got, c.want) {
			t.Errorf("%s: Effective = %#v, want %#v", c.name, got, c.want)
		}
	}
}
