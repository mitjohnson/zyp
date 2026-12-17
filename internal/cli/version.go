package cli

import "runtime/debug"

// version is set at release time with -ldflags "-X zyp/internal/cli.version=...".
var version = ""

// resolvedVersion returns the release version, falling back to the module
// version recorded by `go install`, then to "dev" for local builds.
func resolvedVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
