package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// script runs one of the repository's shell scripts with args and extra environment, and
// returns what it printed and its exit status. The scripts are POSIX sh: a system without
// sh (Windows without Git's tools) skips.
func script(t *testing.T, env []string, name string, args ...string) (string, int) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh to run the scripts with")
	}
	cmd := exec.Command(sh, append([]string{filepath.Join("..", "..", "scripts", name)}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	// An exit status is an answer; failing to start is a broken test.
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), 0
}

// fixture is a changelog with a release, an older one, and one whose notes start with a
// group instead of a line saying what it is.
const fixture = `# Changelog

Intro.

## [Unreleased]

## [1.10.0] - 2026-12-09

A release that adds things.

### Added

- one thing

## [1.2.0] - 2026-12-01

### Fixed

- a fix

## [1.1.0] - 2026-11-30

The release before.

[Unreleased]: https://example.com/compare/v1.10.0...HEAD
[1.10.0]: https://example.com/releases/tag/v1.10.0
`

// TestReleaseNotes prints a section's body, and stops a release whose section is missing,
// empty or does not open with what the release is.
func TestReleaseNotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "CHANGELOG.md")
	if err := os.WriteFile(path, []byte(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"CHANGELOG=" + path}
	// The section, from its first line to its last, nothing of the next one.
	out, code := script(t, env, "release-notes.sh", "v1.10.0")
	if want := "A release that adds things.\n\n### Added\n\n- one thing\n"; code != 0 || out != want {
		t.Fatalf("1.10.0: %d %q", code, out)
	}
	// The last section ends at the links.
	if out, code := script(t, env, "release-notes.sh", "1.1.0"); code != 0 || out != "The release before.\n" {
		t.Fatalf("1.1.0: %d %q", code, out)
	}
	for _, c := range []struct {
		version string
		code    int
		says    string
	}{
		{"1.3.0", 1, "no notes"},                // no section
		{"1.1", 1, "no notes"},                  // a prefix of 1.10.0 is not 1.10.0
		{"1x10x0", 2, "not a version"},          // dots are dots, not any character
		{"Unreleased", 1, "no notes"},           // nothing gathered for the next release
		{"1.2.0", 1, "saying what the release"}, // starts with ### Fixed
	} {
		out, code := script(t, env, "release-notes.sh", c.version)
		if code != c.code || !strings.Contains(out, c.says) {
			t.Errorf("%s: %d %q, want %d and %q", c.version, code, out, c.code, c.says)
		}
	}
}
