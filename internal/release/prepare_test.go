package release

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// checkout makes a folder with what the release scripts read and write: the scripts and the pages of this repository,
// with this code's version, this changelog, and every page naming the release that the pages should.
func checkout(t *testing.T, code, changelog, pages string) string {
	t.Helper()
	linuxOnly(t)
	dir := t.TempDir()
	root := filepath.Join("..", "..")
	for _, name := range []string{"scripts/release-check.sh", "scripts/release-prepare.sh", "scripts/release-notes.sh",
		"scripts/app-key-check.sh", "internal/version/version.go", "README.md", "docs/setup.md", "docs/assets/badges/release.svg"} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, map[string]string{name: string(b)})
	}
	write(t, dir, map[string]string{"CHANGELOG.md": changelog})
	edit(t, dir, "internal/version/version.go", releaseLine(t, dir), `const Release = "`+code+`"`)
	for _, page := range []string{"README.md", "docs/setup.md", "docs/assets/badges/release.svg"} {
		edit(t, dir, page, "v"+releaseNow(t), "v"+pages)
		edit(t, dir, page, "arm32on64-"+releaseNow(t), "arm32on64-"+pages)
	}
	return dir
}

// releaseNow is the release the repository's pages name.
func releaseNow(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "assets", "badges", "release.svg"))
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(b), "<title>release: v")
	version, _, end := strings.Cut(after, "<")
	if !ok || !end {
		t.Fatal("the badge has no title with the release")
	}
	return version
}

// releaseLine is the line of version.go with the version.
func releaseLine(t *testing.T, dir string) string {
	t.Helper()
	for _, l := range strings.Split(text(t, dir, "internal/version/version.go"), "\n") {
		if strings.HasPrefix(l, "const Release = ") {
			return l
		}
	}
	t.Fatal("no const Release in version.go")
	return ""
}

// text is a file of the checkout.
func text(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// edit replaces every one of these words in a file of the checkout.
func edit(t *testing.T, dir, name, old, with string) {
	t.Helper()
	write(t, dir, map[string]string{name: strings.ReplaceAll(text(t, dir, name), old, with)})
}

// released is a changelog whose last release is 1.9.0, with these notes gathered since.
func released(since string) string {
	return "# Changelog\n\nIntro.\n\n## [Unreleased]\n\n" + since + "## [1.9.0] - 2026-12-01\n\nThe release before.\n\n### Fixed\n\n- a fix\n\n" +
		"[Unreleased]: https://github.com/kanggu12/arm32on64/compare/v1.9.0...HEAD\n" +
		"[1.9.0]: https://github.com/kanggu12/arm32on64/releases/tag/v1.9.0\n"
}

// notes are what the next release says.
const notes = "A release that adds things.\n\n### Added\n\n- one thing\n\n"

// releaseScript runs one of the checkout's scripts. go is a stand-in that writes down what it was asked: the tests of a
// release are this package's own.
func releaseScript(t *testing.T, dir, zone, name string, args ...string) (string, int) {
	t.Helper()
	tools := t.TempDir()
	write(t, tools, map[string]string{"go": "#!/bin/sh\necho \"go $*\"\n"})
	if err := os.Chmod(filepath.Join(tools, "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	// They run each other by their names.
	for _, s := range []string{"release-check.sh", "release-notes.sh", "release-prepare.sh"} {
		if err := os.Chmod(filepath.Join(dir, "scripts", s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return start(t, exec.Command(filepath.Join(dir, "scripts", name), args...),
		[]string{"PATH=" + tools + ":" + os.Getenv("PATH"), "TZ=" + zone})
}

// TestReleaseCheckNamesEveryMismatch says in one run all that stands between a tag and its release.
func TestReleaseCheckNamesEveryMismatch(t *testing.T) {
	// A tag on a commit where nothing was prepared: every place, with the lines of the pages.
	dir := checkout(t, "1.9.0", released(notes), "1.9.0")
	out, code := releaseScript(t, dir, "UTC", "release-check.sh", "v1.10.0")
	for _, want := range []string{
		"internal/version/version.go: const Release is 1.9.0, not 1.10.0",
		"CHANGELOG.md: no dated section ## [1.10.0] - YYYY-MM-DD",
		"CHANGELOG.md: no line [1.10.0]: https://github.com/kanggu12/arm32on64/releases/tag/v1.10.0",
		"CHANGELOG.md: no line [Unreleased]: https://github.com/kanggu12/arm32on64/compare/v1.10.0...HEAD",
		"README.md: names another release than 1.10.0 in line ",
		"docs/setup.md: names another release than 1.10.0 in line ",
		"docs/assets/badges/release.svg: names another release than 1.10.0 in line 1:v1.9.0",
		"7 of these to set for v1.10.0: make release-prepare VERSION=1.10.0 does it",
	} {
		if code != 1 || !strings.Contains(out, want) {
			t.Errorf("exit %d, no %q:\n%s", code, want, out)
		}
	}
	// Prepared, it agrees.
	if out, code := releaseScript(t, dir, "UTC", "release-prepare.sh", "1.10.0"); code != 0 {
		t.Fatalf("release-prepare: %d %s", code, out)
	}
	if out, code := releaseScript(t, dir, "UTC", "release-check.sh", "v1.10.0"); code != 0 || !strings.Contains(out, "agree") {
		t.Fatalf("prepared: %d %s", code, out)
	}
	// One thing wrong, and only that is named.
	for _, c := range []struct{ name, file, old, with, says string }{
		{"a page with a file of the release before", "docs/setup.md", "arm32on64-1.10.0-checksums.txt", "arm32on64-1.9.0-checksums.txt", "docs/setup.md: names another release than 1.10.0 in line "},
		{"a page with its address", "README.md", "download/v1.10.0/", "download/v1.1.0/", "v1.1.0"},
		{"a page with more than the release's name", "README.md", "download/v1.10.0/", "download/v1.10.01/", "v1.10.01"},
		{"notes that open with a group", "CHANGELOG.md", "A release that adds things.\n\n", "", "CHANGELOG.md: the notes for 1.10.0 do not open with a line saying what the release is"},
		{"a section with no date", "CHANGELOG.md", "## [1.10.0] - ", "## [1.10.0] soon ", "no dated section"},
		{"the code of another", "internal/version/version.go", `const Release = "1.10.0"`, `const Release = "1.10.1"`, "const Release is 1.10.1, not 1.10.0"},
	} {
		before := text(t, dir, c.file)
		edit(t, dir, c.file, c.old, c.with)
		out, code := releaseScript(t, dir, "UTC", "release-check.sh", "v1.10.0")
		if code != 1 || !strings.Contains(out, c.says) || !strings.Contains(out, "1 of these to set") {
			t.Errorf("%s: %d %s", c.name, code, out)
		}
		write(t, dir, map[string]string{c.file: before})
	}
	// What is no tag of a release has nothing to compare.
	for _, tag := range []string{"1.10.0", "v1.10", "v1.10.0-rc1", "v01.10.0"} {
		if out, code := releaseScript(t, dir, "UTC", "release-check.sh", tag); code != 1 || !strings.Contains(out, "not a release tag") {
			t.Errorf("%s: %d %s", tag, code, out)
		}
	}
}

// TestReleaseCheckNamesTheAppsCertificate stops a release from a tree with the phone app in the first minute when the
// certificate its app is to be signed with is not named, and names nothing more where it is.
func TestReleaseCheckNamesTheAppsCertificate(t *testing.T) {
	dir := checkout(t, "1.10.0", released(notes), "1.10.0")
	if out, code := releaseScript(t, dir, "UTC", "release-prepare.sh", "1.10.0"); code != 0 {
		t.Fatalf("release-prepare without the app: %d %s", code, out)
	}
	write(t, dir, map[string]string{"app/build.sh": "#!/bin/sh\n"})
	for _, c := range []struct {
		cert string
		ok   bool
	}{
		{"", false},
		{"0123", false},
		{strings.Repeat("AB", 32) + "\n", false},
		{"a note\n" + strings.Repeat("ab", 32) + "\n", false},
		{strings.Repeat("ab", 32) + "\n" + strings.Repeat("cd", 32) + "\n", false},
		{strings.Repeat("ab", 32) + "\n", true},
	} {
		if c.cert != "" {
			write(t, dir, map[string]string{"app/release-certificate.txt": c.cert})
		}
		out, code := releaseScript(t, dir, "UTC", "release-check.sh", "v1.10.0")
		if c.ok != (code == 0) || !c.ok && !strings.Contains(out, "app/release-certificate.txt: no SHA-256 of the certificate the phone app is signed with") {
			t.Errorf("%q: %d %s", c.cert, code, out)
		}
		// No command writes that line.
		if strings.Contains(out, "release-prepare") {
			t.Errorf("%q: sent to release-prepare: %s", c.cert, out)
		}
	}
}

// TestAppKeyCheck stops a release whose secrets cannot sign the phone app with the release's key, before CI runs.
func TestAppKeyCheck(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil || runtime.GOOS != "linux" {
		t.Skip("the release runs it on Linux, with openssl")
	}
	dir := checkout(t, "1.10.0", released(notes), "1.10.0")
	if err := os.Chmod(filepath.Join(dir, "scripts", "app-key-check.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Two keystores as keytool makes them, and the digest of each one's certificate.
	keystore := func(name string) (b64, digest string) {
		at := func(ext string) string { return filepath.Join(dir, name+ext) }
		for _, args := range [][]string{
			{"req", "-x509", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=" + name, "-days", "30", "-keyout", at(".key"), "-out", at(".pem")},
			{"pkcs12", "-export", "-name", "arm32on64", "-inkey", at(".key"), "-in", at(".pem"), "-passout", "pass:a password", "-out", at(".p12")},
		} {
			if out, err := exec.Command("openssl", args...).CombinedOutput(); err != nil {
				t.Fatalf("openssl %s: %v\n%s", args[0], err, out)
			}
		}
		p, err := os.ReadFile(at(".p12"))
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode([]byte(text(t, dir, name+".pem")))
		return base64.StdEncoding.EncodeToString(p), fmt.Sprintf("%x", sha256.Sum256(block.Bytes))
	}
	b64, digest := keystore("release")
	other, _ := keystore("other")
	run := func(b64, password string) (string, int) {
		return start(t, exec.Command(filepath.Join(dir, "scripts", "app-key-check.sh")),
			[]string{"PATH=" + os.Getenv("PATH"), "ARM32ON64_APP_KEYSTORE_BASE64=" + b64, "ARM32ON64_APP_KEYSTORE_PASSWORD=" + password})
	}
	// A tree without the app needs none of it.
	if out, code := run("", ""); code != 0 || !strings.Contains(out, "no app in this tree") {
		t.Errorf("without the app: %d %s", code, out)
	}
	write(t, dir, map[string]string{"app/release-certificate.txt": digest + "\n"})
	for _, c := range []struct {
		name, b64, password string
		code                int
		says                string
	}{
		{"the release's key", b64, "a password", 0, "the secrets hold the key"},
		{"no secret", "", "", 1, "no secret ARM32ON64_APP_KEYSTORE_BASE64 ARM32ON64_APP_KEYSTORE_PASSWORD"},
		{"no password", b64, "", 1, "no secret ARM32ON64_APP_KEYSTORE_PASSWORD"},
		{"another password", b64, "another", 1, "does not open"},
		{"not base64", "%%%", "a password", 1, "not base64"},
		{"another key", other, "a password", 1, "not the release's " + digest},
	} {
		if out, code := run(c.b64, c.password); code != c.code || !strings.Contains(out, c.says) {
			t.Errorf("%s: %d %s", c.name, code, out)
		}
	}
}

// TestReleaseCheckWithoutATag is CI's: the notes of the code's version are there, or the next one's have begun.
func TestReleaseCheckWithoutATag(t *testing.T) {
	for _, c := range []struct {
		code, since string
		exit        int
		says        string
	}{
		{"1.9.0", "", 0, "1.9.0 has its notes"},
		{"1.10.0", notes, 0, "gathering under Unreleased"},
		{"1.10.0", "", 1, "neither 1.10.0 nor Unreleased"},
	} {
		dir := checkout(t, c.code, released(c.since), "1.9.0")
		if out, code := releaseScript(t, dir, "UTC", "release-check.sh"); code != c.exit || !strings.Contains(out, c.says) {
			t.Errorf("code %s: %d %s", c.code, code, out)
		}
	}
}

// TestReleasePrepare changes all the files a release is made of, with this computer's date, and says what comes next.
func TestReleasePrepare(t *testing.T) {
	// Two places on earth whose dates always differ: the one the release is made in counts.
	for zone, hours := range map[string]int{"AAA-14": 14, "BBB12": -12} {
		dir := checkout(t, "1.9.0", released(notes), "1.9.0")
		there := time.FixedZone(zone, hours*3600)
		before := time.Now().In(there).Format("2006-01-02")
		out, code := releaseScript(t, dir, zone, "release-prepare.sh", "v1.10.0")
		// Midnight may come while it runs.
		date := time.Now().In(there).Format("2006-01-02")
		if strings.Contains(text(t, dir, "CHANGELOG.md"), before) {
			date = before
		}
		if code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		want := "# Changelog\n\nIntro.\n\n## [Unreleased]\n\n## [1.10.0] - " + date + "\n\n" + notes +
			"## [1.9.0] - 2026-12-01\n\nThe release before.\n\n### Fixed\n\n- a fix\n\n" +
			"[Unreleased]: https://github.com/kanggu12/arm32on64/compare/v1.10.0...HEAD\n" +
			"[1.10.0]: https://github.com/kanggu12/arm32on64/releases/tag/v1.10.0\n" +
			"[1.9.0]: https://github.com/kanggu12/arm32on64/releases/tag/v1.9.0\n"
		if got := text(t, dir, "CHANGELOG.md"); got != want {
			t.Errorf("CHANGELOG.md is now\n%s\nwant\n%s", got, want)
		}
		if got := releaseLine(t, dir); got != `const Release = "1.10.0"` {
			t.Errorf("version.go has %s", got)
		}
		for page, words := range map[string]string{
			"README.md":                      "releases/download/v1.10.0/arm32on64-1.10.0-linux-installer.sh \\\n  | sh\n",
			"docs/setup.md":                  "`arm32on64-1.10.0-checksums.txt`",
			"docs/assets/badges/release.svg": "<title>release: v1.10.0</title>",
		} {
			if got := text(t, dir, page); !strings.Contains(got, words) || strings.Contains(got, "1.9.0") {
				t.Errorf("%s lacks %q, or still names 1.9.0", page, words)
			}
		}
		// The badge grew with its text: whole boxes, and a picture still.
		badge := text(t, dir, "docs/assets/badges/release.svg")
		for _, size := range []string{`<svg xmlns="http://www.w3.org/2000/svg" width="101"`, `<rect x="49" width="52"`, `<text x="740" y="140" textLength="420">v1.10.0`} {
			if !strings.Contains(badge, size) {
				t.Errorf("the badge lacks %s:\n%s", size, badge)
			}
		}
		for d := xml.NewDecoder(strings.NewReader(badge)); ; {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("the badge: %v", err)
			}
		}
		// It checked what it made, and ends with what to do: the tag goes out alone, and main after the release.
		at := -1
		for _, want := range []string{"notes and the pages agree", "go test -count=1 ./internal/release ./internal/version", "nothing is committed",
			`git commit -am "Release 1.10.0"`, "git tag -a v1.10.0", "git push origin v1.10.0", "Once the release is out", "git push origin main"} {
			i := strings.Index(out, want)
			if i <= at {
				t.Errorf("no %q after the one before it:\n%s", want, out)
			}
			at = i
		}
		// Again, after a release that failed: the date alone is new.
		edit(t, dir, "CHANGELOG.md", "## [1.10.0] - "+date, "## [1.10.0] - 2026-01-02")
		if out, code := releaseScript(t, dir, zone, "release-prepare.sh", "1.10.0"); code != 0 {
			t.Errorf("again: %d %s", code, out)
		}
		if got := text(t, dir, "CHANGELOG.md"); strings.Contains(got, "2026-01-02") || strings.Count(got, "[1.10.0]: ") != 1 {
			t.Errorf("again: CHANGELOG.md is now\n%s", got)
		}
		if got := text(t, dir, "docs/assets/badges/release.svg"); got != badge {
			t.Errorf("again: the badge is now\n%s", got)
		}
	}
}

// TestReleasePrepareRefuses leaves every file as it was when the release cannot be made of them.
func TestReleasePrepareRefuses(t *testing.T) {
	const prepared = "## [1.10.0] - 2026-12-09\n\nA release that adds things.\n\n"
	for _, c := range []struct{ name, since, version, says string }{
		{"no notes", "", "1.10.0", "write the notes for 1.10.0 under Unreleased"},
		{"notes that open with a group", "### Added\n\n- one thing\n\n", "1.10.0", "do not open with a line saying what the release is"},
		{"a version that is none", notes, "1.10", "1.10 is not a version"},
		{"words for the shell", notes, `1.10.0"; echo x; "`, "is not a version"},
		{"an older release", notes, "1.8.9", "1.8.9 is older than 1.9.0"},
		{"notes that came after it was prepared", notes + prepared, "1.10.0", "move them into the section"},
		{"no version", notes, "", "usage: make release-prepare VERSION=X.Y.Z"},
	} {
		dir := checkout(t, "1.9.0", released(c.since), "1.9.0")
		out, code := releaseScript(t, dir, "UTC", "release-prepare.sh", c.version)
		if code == 0 || !strings.Contains(out, c.says) {
			t.Errorf("%s: %d %s, want %q", c.name, code, out, c.says)
		}
		if got := text(t, dir, "CHANGELOG.md"); got != released(c.since) || releaseLine(t, dir) != `const Release = "1.9.0"` {
			t.Errorf("%s: the files were changed:\n%s", c.name, got)
		}
	}
}
