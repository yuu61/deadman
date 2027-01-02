// Package config defines application input DTOs: the lines of the target list as parsed
// and the display settings as written.
// These are transport data, not monitoring entities. Target.ProbeSpec maps a target line
// to the domain's input; whether a display setting's value is usable is the frontend's
// call.
package config

// Config is the parsed configuration: the target list and the display settings.
type Config struct {
	Lines []Line
	// Display is the settings of the display directives, in the order written. The parser
	// checks only their syntax, and leaves out what it cannot read.
	Display []Setting
}
