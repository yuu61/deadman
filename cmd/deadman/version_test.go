package main

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	for _, tc := range []struct {
		name      string
		linked    string
		module    string
		available bool
		want      string
	}{
		{"release_override", "v0.10.0-4-g1cbdd04", "v0.10.0", true, "v0.10.0-4-g1cbdd04"},
		{"tagged_install", developmentVersion, "v0.10.0", true, "v0.10.0"},
		{
			"pseudo_version", developmentVersion, "v0.10.1-0.20261214040203-1cbdd0482914+dirty",
			true, "v0.10.1-0.20261214040203-1cbdd0482914+dirty",
		},
		{"devel", developmentVersion, "(devel)", true, developmentVersion},
		{"empty_metadata", developmentVersion, "", true, developmentVersion},
		{"unavailable_metadata", developmentVersion, "", false, developmentVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := buildVersion(tc.linked, func() (*debug.BuildInfo, bool) {
				if tc.linked != developmentVersion {
					t.Fatal("a linker override must not read module metadata")
				}

				if !tc.available {
					return nil, false
				}

				return &debug.BuildInfo{Main: debug.Module{Version: tc.module}}, true
			})
			if got != tc.want {
				t.Errorf("buildVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}
