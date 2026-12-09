package version

import (
	"regexp"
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
