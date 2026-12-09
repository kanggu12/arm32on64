package version

import (
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
)

// TestPseudo tells Go's pseudo-versions from releases.
func TestPseudo(t *testing.T) {
	for v, want := range map[string]bool{
		"v0.0.0-20261209115501-cbe9b0bbef22":         true,
		"v0.2.1-0.20261209115501-cbe9b0bbef22":       true,
		"v0.2.1-0.20261209115501-cbe9b0bbef22+dirty": true,
		"v0.2.1":      false,
		"v0.3.0-rc.1": false,
	} {
		if pseudo.MatchString(v) != want {
			t.Errorf("%s: pseudo = %v", v, !want)
		}
	}
}

// TestRelease keeps Release a plain semantic version: make dist and the release workflow
// read it with a pattern, and it becomes part of every file name a release carries.
func TestRelease(t *testing.T) {
	if !regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`).MatchString(Release) {
		t.Fatalf("Release %q is not X.Y.Z", Release)
	}
}

// TestDev names a build that is no release by the release it leads to and its commit.
func TestDev(t *testing.T) {
	for _, c := range []struct {
		settings []debug.BuildSetting
		want     string
	}{
		{nil, "1.2.0-dev"}, // go run, or no git
		{[]debug.BuildSetting{{Key: "vcs.revision", Value: "5ae44d576280918e134044e0ad14af77d0e97907"}, {Key: "vcs.modified", Value: "false"}}, "1.2.0-dev+5ae44d5"},
		{[]debug.BuildSetting{{Key: "vcs.revision", Value: "5ae44d576280918e134044e0ad14af77d0e97907"}, {Key: "vcs.modified", Value: "true"}}, "1.2.0-dev+5ae44d5.dirty"},
		{[]debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}, "1.2.0-dev"}, // no commit, nothing to mark
	} {
		if got := dev("1.2.0", c.settings); got != c.want {
			t.Errorf("%v: %q, want %q", c.settings, got, c.want)
		}
	}
	// Whatever it is built as, a test binary is no release: it is Release-dev, or the
	// version make stamped.
	if got := String(); Version == "" && !strings.HasPrefix(got, Release+"-dev") {
		t.Errorf("String() = %q, want %s-dev…", got, Release)
	}
}
