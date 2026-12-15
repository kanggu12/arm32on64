package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestHelpListsEveryKey holds that help names the keys the screens take
// besides those on their bars: the folder a report went to, a page at a
// time, space for ⏎, and help itself.
func TestHelpListsEveryKey(t *testing.T) {
	// listed is every key help names, a key column of several keys split.
	listed := map[string]bool{}
	for _, s := range helpSections {
		for _, k := range s.keys {
			for _, name := range strings.Fields(k[0]) {
				listed[name] = true
			}
		}
	}
	for _, k := range []string{"o", "pgup", "pgdown", "space", "?"} {
		if !listed[k] {
			t.Errorf("help does not list %q", k)
		}
	}
	// The page shows them too, at the size most screens have.
	page := ansi.Strip(press(start(newTestService(), 120, 40), "?").render())
	for _, w := range []string{"Open the folder", "A page down"} {
		if !strings.Contains(page, w) {
			t.Errorf("help does not say %q:\n%s", w, page)
		}
	}
}
