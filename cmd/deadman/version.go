package main

import "runtime/debug"

// displayVersion is the version the TUI title bar shows for this binary.
func displayVersion() string { return buildVersion(version, debug.ReadBuildInfo) }

// buildVersion is the version the TUI title bar shows: the one the linker set, or else
// the main module's version as the go command recorded it (readBuildInfo is
// [debug.ReadBuildInfo]), or else "dev". `go install …@v0.11.0` records the tag; a build
// of a commit between tags records a pseudo-version, with +dirty for local changes. It is
// shown as recorded, as `go version -m` prints it, so a report names the exact build.
// `go run`, -buildvcs=false and a build outside version control record "(devel)" or
// nothing, which stay "dev".
func buildVersion(linked string, readBuildInfo func() (*debug.BuildInfo, bool)) string {
	if linked != "dev" {
		return linked
	}

	info, ok := readBuildInfo()
	if !ok {
		return linked
	}

	switch module := info.Main.Version; module {
	case "", "(devel)":
		return linked
	default:
		return module
	}
}
