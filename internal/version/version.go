// Package version says which build this is. make build and make dist set Version with
// -ldflags; a build without make reads the module's own build information.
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
const Release = "0.2.0"

// pseudo matches a Go pseudo-version, which go build stamps on a commit that is not a
// release: v0.0.0-20261209115501-cbe9b0bbef22. It names no release.
var pseudo = regexp.MustCompile(`[-.](0\.)?\d{14}-[0-9a-f]{12}(\+dirty)?$`)

// Version is set by make: make dist to Release or the version it was given, make build to
// what scripts/build-version.sh says (Release on a clean checkout of its tag, else
// Release-dev+<commit>):
// -X github.com/kanggu12/arm32on64/internal/version.Version=0.1.0
var Version = ""

// String returns the version: the one make stamped, the module's tag, or for any other
// build Release-dev with the commit Go recorded, such as 0.1.0-dev+5ae44d5. It is written
// without a v, as the release's file names write it.
func String() string {
	// A binary make built.
	if Version != "" {
		return Version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return dev(Release, nil)
	}
	// go install …@v0.1.0 stamps the module's tag; a commit after a tag gets a
	// pseudo-version, which is no release.
	if v := info.Main.Version; v != "" && v != "(devel)" && !pseudo.MatchString(v) {
		return strings.TrimPrefix(v, "v")
	}
	return dev(Release, info.Settings)
}

// dev names a build that is no release: the release it leads to, marked -dev, and as
// build metadata the commit and whether the tree had changes, when Go recorded them
// (go build in a git checkout does; go run and a source archive do not).
func dev(release string, settings []debug.BuildSetting) string {
	commit, dirty := "", false
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	// Without a commit there is nothing to add: Release-dev alone.
	if commit == "" {
		return release + "-dev"
	}
	// Seven characters, as git's short form writes a commit.
	if len(commit) > 7 {
		commit = commit[:7]
	}
	v := release + "-dev+" + commit
	if dirty {
		v += ".dirty"
	}
	return v
}
