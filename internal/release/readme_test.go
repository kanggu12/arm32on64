package release

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// shownWidth is how much of a code line GitHub shows beside its README on a desktop; the rest is scrolled to.
const shownWidth = 90

// TestInstallCommandsShowWhatRunsThem holds the README's install commands to what is seen of them: that the download
// is run, by the shell or by PowerShell, stands where GitHub shows it, however long the address is.
func TestInstallCommandsShowWhatRunsThem(t *testing.T) {
	page, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, block := range regexp.MustCompile("(?s)```(sh|powershell)\n(.*?)```").FindAllStringSubmatch(string(page), -1) {
		for _, installer := range regexp.MustCompile(`(linux|macos|windows)-installer`).FindAllString(block[2], -1) {
			runs := map[string]string{"sh": "| sh", "powershell": "iex ("}[block[1]]
			for _, line := range strings.Split(block[2], "\n") {
				if at := strings.Index(line, runs); at >= 0 && at+len(runs) <= shownWidth {
					seen[installer] = true
				}
			}
			if !seen[installer] {
				t.Errorf("the command with the %s does not show %q in the first %d letters of a line:\n%s", installer, runs, shownWidth, block[2])
			}
		}
	}
	if len(seen) != 3 {
		t.Errorf("the README installs with %v, want one command for each of three systems", seen)
	}
}
