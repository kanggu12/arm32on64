// Package version says which build this is. Release builds set Version with -ldflags; a
// build from source reads the module's own build information.
package version

import "runtime/debug"

// Version is set at release build time:
// -X github.com/kanggu12/arm32on64/internal/version.Version=0.1.0
var Version = ""

// String returns the version: the release's, the module's, or "dev" for a build from a
// working tree.
func String() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
