package app

import "runtime/debug"

const develVersion = "devel"

// version is set by release builds with -ldflags "-X github.com/marshallku/go-mutants/internal/app.version=vX.Y.Z".
var version string

func currentVersion() string {
	var built string
	if info, ok := debug.ReadBuildInfo(); ok {
		built = info.Main.Version
	}
	return versionOf(version, built)
}

// versionOf returns the linked version when there is one, else the main module version that go install records,
// else devel.
func versionOf(linked, built string) string {
	if linked != "" {
		return linked
	}
	if built == "" || built == "(devel)" {
		return develVersion
	}
	return built
}
