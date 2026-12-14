package main

import "runtime/debug"

const developmentVersion = "dev"

// currentVersion preserves the release build's linker override and otherwise
// uses Go's module metadata, including tagged installs and pseudo-versions.
func currentVersion() string {
	return buildVersion(version, debug.ReadBuildInfo)
}

func buildVersion(linked string, readInfo func() (*debug.BuildInfo, bool)) string {
	if linked != developmentVersion {
		return linked
	}

	info, ok := readInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return developmentVersion
	}

	return info.Main.Version
}
