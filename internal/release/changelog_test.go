package release

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/version"
)

// The changelog is each release's notes (the release workflow publishes a tag's section as
// its body), so its shape is checked like code: Keep a Changelog 1.1.0, newest first, each
// section opening with a line that says what the release is, one link per version.
var (
	versionHead  = regexp.MustCompile(`^## \[(\d+)\.(\d+)\.(\d+)\] - (\d{4}-\d{2}-\d{2})$`)
	subHead      = regexp.MustCompile(`^### (.+)$`)
	linkLine     = regexp.MustCompile(`^\[([^\]]+)\]: (\S+)$`)
	knownSubHead = map[string]bool{"Added": true, "Changed": true, "Deprecated": true, "Removed": true, "Fixed": true, "Security": true}
)

// repo is where the repository's releases live, as the links name it.
const repo = "https://github.com/kanggu12/arm32on64"

// semver turns "1.2.3" into numbers that compare.
func semver(v string) [3]int {
	var out [3]int
	for i, p := range strings.SplitN(v, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

// older reports whether a is an earlier version than b.
func older(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// TestChangelogIsInShape reads CHANGELOG.md as the release workflow and a person on the
// release page will.
func TestChangelogIsInShape(t *testing.T) {
	b, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may turn line ends into CRLF; the shape is the same.
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	var versions []string
	links := map[string]string{}
	unreleased := false
	// The heading of the section being read, and whether its first line has been seen yet.
	section, opened := "", true
	for i, l := range lines {
		// A section's first line that is not blank must be a sentence, not a group or a list.
		if !opened && strings.TrimSpace(l) != "" && !strings.HasPrefix(l, "## ") && !linkLine.MatchString(l) {
			if strings.HasPrefix(l, "#") || strings.HasPrefix(l, "- ") {
				t.Errorf("line %d: %s does not open with a line saying what the release is", i+1, section)
			}
			opened = true
		}
		switch {
		case l == "## [Unreleased]":
			if len(versions) > 0 || unreleased {
				t.Errorf("line %d: [Unreleased] must come first, once", i+1)
			}
			unreleased = true
			section, opened = "[Unreleased]", false
		case strings.HasPrefix(l, "## "):
			m := versionHead.FindStringSubmatch(l)
			if m == nil {
				t.Errorf("line %d: %q is not ## [X.Y.Z] - YYYY-MM-DD", i+1, l)
				continue
			}
			v := m[1] + "." + m[2] + "." + m[3]
			// Newest first: every version is below the one above it.
			if len(versions) > 0 && !older(semver(v), semver(versions[len(versions)-1])) {
				t.Errorf("line %d: %s is not older than the version above it", i+1, v)
			}
			versions = append(versions, v)
			section, opened = "["+v+"]", false
		case subHead.MatchString(l):
			if name := subHead.FindStringSubmatch(l)[1]; !knownSubHead[name] {
				t.Errorf("line %d: ### %s is not a Keep a Changelog heading", i+1, name)
			}
		case linkLine.MatchString(l):
			m := linkLine.FindStringSubmatch(l)
			links[m[1]] = m[2]
		}
	}
	if !unreleased {
		t.Error("no [Unreleased] section")
	}
	// Every version links to its release, and Unreleased compares the newest one with HEAD,
	// or lists the commits while there is no release yet.
	for _, v := range versions {
		if want := repo + "/releases/tag/v" + v; links[v] != want {
			t.Errorf("[%s] links to %q, want %q", v, links[v], want)
		}
	}
	want := repo + "/commits/main"
	if len(versions) > 0 {
		want = repo + "/compare/v" + versions[0] + "...HEAD"
	}
	if links["Unreleased"] != want {
		t.Errorf("[Unreleased] links to %q, want %q", links["Unreleased"], want)
	}
	// The code's version is the newest release or the one after it: a section for a newer
	// release than the code says would publish notes for a version no binary reports.
	if len(versions) > 0 && older(semver(version.Release), semver(versions[0])) {
		t.Errorf("CHANGELOG.md has %s, newer than version.Release %s", versions[0], version.Release)
	}
}
