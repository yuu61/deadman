package main

import (
	"runtime/debug"
	"testing"
)

// The title bar shows the version the linker set, else the main module's version as the
// go command recorded it, as recorded, else "dev".
func TestBuildVersion(t *testing.T) {
	const pseudo = "v0.10.1-0.20261214040203-1cbdd0482914"

	recorded := func(v string) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) {
			return &debug.BuildInfo{
				Main: debug.Module{Path: "github.com/yuu61/deadman", Version: v},
			}, true
		}
	}

	for _, c := range []struct {
		name, linked string
		read         func() (*debug.BuildInfo, bool)
		want         string
	}{
		{"tag", "dev", recorded("v0.11.0"), "v0.11.0"},
		{"pseudo_version", "dev", recorded(pseudo), pseudo},
		{"modified", "dev", recorded(pseudo + "+dirty"), pseudo + "+dirty"},
		{"devel", "dev", recorded("(devel)"), "dev"},
		{"unrecorded", "dev", recorded(""), "dev"},
		{"no_build_info", "dev", func() (*debug.BuildInfo, bool) { return nil, false }, "dev"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := buildVersion(c.linked, c.read); got != c.want {
				t.Errorf("buildVersion(%q) = %q, want %q", c.linked, got, c.want)
			}
		})
	}

	// The linker's version wins without reading the build information.
	got := buildVersion("v0.11.0", func() (*debug.BuildInfo, bool) {
		t.Error("read the build information for a linked version")

		return nil, false
	})
	if got != "v0.11.0" {
		t.Errorf("buildVersion(linked) = %q, want v0.11.0", got)
	}
}
