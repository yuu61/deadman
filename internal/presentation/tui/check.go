package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/yuu61/deadman/internal/application/config"
	"github.com/yuu61/deadman/internal/presentation/resultbar"
)

// CheckSetting validates one explicitly written display value, a directive's or an option's,
// against the same registries and bounds used by the TUI. It does not query the terminal.
func CheckSetting(setting config.Setting) error {
	switch value := setting.(type) {
	case config.Scale:
		if !resultbar.ValidScale(float64(value)) {
			// Plain decimals: %g would write the upper bound as 1e+06.
			return fmt.Errorf(
				"scale must be between %s and %s ms",
				strconv.FormatFloat(resultbar.MinScale, 'f', -1, 64),
				strconv.FormatFloat(resultbar.MaxScale, 'f', -1, 64),
			)
		}
	case config.Split:
		if value <= 0 {
			return fmt.Errorf("split must be a positive integer, got %d", value)
		}
	case config.Precision:
		return checkPrecision(string(value))
	case config.Glyph:
		return checkGlyph(string(value))
	case config.SeparatorBlank:
		// Both boolean values are valid; monitoring builds the static display rows.
		return nil
	case config.Column:
		return checkColumn(value.Key)
	default:
		panic("unhandled display setting")
	}

	return nil
}

func checkColumn(key string) error {
	if _, ok := buildVisible(nil)[key]; !ok {
		return fmt.Errorf("unknown or non-configurable column %q", key)
	}

	return nil
}

func checkPrecision(value string) error {
	if !strings.EqualFold(precisionModes[precisionIndex(value)].Label, value) {
		return fmt.Errorf("unknown precision %q", value)
	}

	return nil
}
