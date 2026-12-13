package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// script runs one of the repository's shell scripts with args and extra environment, and
// returns what it printed and its exit status. The scripts are POSIX sh: a system without
// sh (Windows without Git's tools) skips.
func script(t *testing.T, env []string, name string, args ...string) (string, int) {
	t.Helper()
	// The release scripts run on the Linux release runner and on the computers of people
	// who install with them, never on Windows, which has its own installer.
	if runtime.GOOS == "windows" {
		t.Skip("the release scripts run on Linux and macOS")
	}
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

// TestReleaseNotesLines joins what the changelog breaks over several lines, as a release
// page shows each line end as a break, and leaves lists, tables, headings and code alone.
func TestReleaseNotesLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "CHANGELOG.md")
	if err := os.WriteFile(path, []byte(`## [1.0.0] - 2026-12-09

A release that
does things.

### Added
- one thing, told
  over **three**
  *long* lines
  - a part
    of it
- another

1. first
2. second

| a | b |
|:--|:--|
| 1 | 2 |

`+"```sh\nrun this\n  and this\n```\nAfter the\ncode.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := script(t, []string{"CHANGELOG=" + path}, "release-notes.sh", "1.0.0")
	want := `A release that does things.

### Added
- one thing, told over **three** *long* lines
  - a part of it
- another

1. first
2. second

| a | b |
|:--|:--|
| 1 | 2 |

` + "```sh\nrun this\n  and this\n```\nAfter the code.\n"
	if code != 0 || out != want {
		t.Fatalf("%d\n%s\nwant\n%s", code, out, want)
	}
}

// TestInstallers writes the installers for a release: each installs that release and shows
// the commands that fetch it, and a version that could break out of the scripts' quotes is
// refused.
func TestInstallers(t *testing.T) {
	dir := t.TempDir()
	if out, code := script(t, nil, "installers.sh", "v1.2.3", dir); code != 0 {
		t.Fatalf("installers.sh: %d %s", code, out)
	}
	for name, want := range map[string][]string{
		"linux-installer.sh": {"\nrelease=\"v1.2.3\"\n",
			"releases/download/v1.2.3/arm32on64-1.2.3-linux-installer.sh | sh"},
		// The same script: it installs for the system it runs on.
		"macos-installer.sh": {"\nrelease=\"v1.2.3\"\n",
			"releases/download/v1.2.3/arm32on64-1.2.3-macos-installer.sh | sh"},
		"windows-installer.ps1": {"\n  $release = 'v1.2.3'\n",
			"releases/download/v1.2.3/arm32on64-1.2.3-windows-installer.ps1 | iex"},
	} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(string(b), w) {
				t.Errorf("%s has no %q", name, w)
			}
		}
		// No placeholder left: a usage line with X.Y.Z fetches nothing.
		if strings.Contains(string(b), "X.Y.Z") {
			t.Errorf("%s still says X.Y.Z", name)
		}
	}
	// The repository's own copies install the latest: their release lines are empty.
	for name, line := range map[string]string{"install.sh": "\nrelease=\"\"\n", "install.ps1": "\n  $release = ''\n"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.ReplaceAll(string(b), "\r\n", "\n"), line) {
			t.Errorf("scripts/%s has no empty release line %q", name, line)
		}
	}
	for _, bad := range []string{"1.2.3", "v1.2.3'; rm -rf /", "v1.2.3\"", "vX"} {
		if out, code := script(t, nil, "installers.sh", bad, t.TempDir()); code == 0 {
			t.Errorf("installers.sh took %q: %s", bad, out)
		}
	}
}

// TestReleaseCheck lets a tag through only when it, the code's version and a dated section
// of the changelog agree.
func TestReleaseCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "CHANGELOG.md")
	if err := os.WriteFile(path, []byte(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		release, tag string
		code         int
		says         string
	}{
		{"1.10.0", "v1.10.0", 0, "agree"},
		{"1.10.0", "v1.10.1", 1, "differ"},                // the tag is not the code's version
		{"1.10.1", "v1.10.1", 1, "no dated section"},      // no notes for it yet
		{"1.10.0", "1.10.0", 1, "not a release tag"},      // no v
		{"1.10.0", "v1.10", 1, "not a release tag"},       // not X.Y.Z
		{"1.2.0", "v1.2.0", 1, "saying what the release"}, // notes that open with a group
		{"1.10.0", "", 0, "has its notes"},                // CI, released
		{"1.11.0", "", 1, "neither"},                      // CI, next release with no notes anywhere
	} {
		args := []string{}
		if c.tag != "" {
			args = append(args, c.tag)
		}
		out, code := script(t, []string{"CHANGELOG=" + path, "RELEASE=" + c.release, "PAGES="}, "release-check.sh", args...)
		if code != c.code || !strings.Contains(out, c.says) {
			t.Errorf("Release %s, tag %q: %d %q, want %d and %q", c.release, c.tag, code, out, c.code, c.says)
		}
	}
	// The pages that say how to install: each names this release and no other.
	for body, says := range map[string]string{
		"curl https://example.com/v1.10.0/arm32on64-1.10.0-linux-installer.sh\nSince adb 1.0.41.\n": "agree",
		"no release at all\n":                         "agree",
		"v1.10.0\narm32on64-1.1.0-linux-x64.tar.gz\n": "line 2:arm32on64-1.1.0", // a file of the release before
		"curl https://example.com/v1.1.0/x\n":         "line 1:v1.1.0",          // its address
		"v1.10.01\n":                                  "names another release",  // more than this release's name
	} {
		page := filepath.Join(t.TempDir(), "README.md")
		if err := os.WriteFile(page, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		out, code := script(t, []string{"CHANGELOG=" + path, "RELEASE=1.10.0", "PAGES=" + page}, "release-check.sh", "v1.10.0")
		if (code == 0) != (says == "agree") || !strings.Contains(out, says) {
			t.Errorf("a page with %q: %d %q, want %q", body, code, out, says)
		}
	}
}

// TestBuildVersion names a make build: the release on a clean checkout of its tag, and
// the release-dev with the commit anywhere else. It runs a copy of the script in a git
// repository of its own, with a version.go of its own.
func TestBuildVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("make runs on Linux and macOS")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	body, err := os.ReadFile(filepath.Join("..", "..", "scripts", "build-version.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"scripts/build-version.sh":    string(body),
		"internal/version/version.go": "package version\n\nconst Release = \"1.2.0\"\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// run runs a command in the repository; git gets a name to commit under, and nothing
	// from the user's own configuration. Nor does it look for a repository above the folder:
	// the one for temporary files can lie in one.
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.org", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.org")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	version := func() string { return run("sh", "scripts/build-version.sh") }

	// Not a git checkout yet: no commit to name.
	if got := version(); got != "1.2.0-dev" {
		t.Errorf("outside git: %q", got)
	}
	run("git", "init", "-q")
	run("git", "add", ".")
	run("git", "commit", "-q", "-m", "one")
	commit := run("git", "rev-parse", "--short=7", "HEAD")
	if got := version(); got != "1.2.0-dev+"+commit {
		t.Errorf("a commit before the tag: %q", got)
	}
	// Another tag than the release's does not make it the release.
	run("git", "tag", "v1.1.0")
	if got := version(); got != "1.2.0-dev+"+commit {
		t.Errorf("another tag: %q", got)
	}
	run("git", "tag", "-a", "v1.2.0", "-m", "1.2.0")
	if got := version(); got != "1.2.0" {
		t.Errorf("the release's tag: %q", got)
	}
	// A change on the tag is no longer the release.
	if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := version(); got != "1.2.0-dev+"+commit+".dirty" {
		t.Errorf("a change on the tag: %q", got)
	}
}
