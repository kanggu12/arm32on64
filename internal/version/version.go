// Package version says which build this is. Release builds set Version with -ldflags; a
// build from source reads the module's own build information.
package version

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// Release is the version of this source: the release it is, or the next one while changes
// gather for it. It is the one place the version is written: make dist reads it and stamps
// it into the binaries, the release workflow refuses a tag that differs from it, and a test
// keeps CHANGELOG.md from naming a newer release.
const Release = "0.1.0"

// pseudo matches a Go pseudo-version, which go build stamps on a commit that is not a
// release: v0.0.0-20261209115501-cbe9b0bbef22. It names no release.
var pseudo = regexp.MustCompile(`[-.](0\.)?\d{14}-[0-9a-f]{12}(\+dirty)?$`)

// Version is set by make dist, to Release or the version it was given:
// -X github.com/kanggu12/arm32on64/internal/version.Version=0.1.0
var Version = ""

// String returns the version: the release's, the module's, or "dev" for a build from a
// working tree. It is written without a v, as the release's file names write it.
func String() string {
	// A binary make dist built.
	if Version != "" {
		return Version
	}
	// go install …@v0.1.0 stamps the module's tag; a commit after a tag gets a
	// pseudo-version, which is no release.
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" &&
		!pseudo.MatchString(info.Main.Version) {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	// go build in a working tree: not a release, whatever Release says.
	return "dev"
}
