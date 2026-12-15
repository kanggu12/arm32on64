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

// TestNarrowBarsKeepFeatureKeys holds the order keys leave a bar that has no
// room for them all: the arrows go first, as everyone knows them, the keys
// that open a feature stay as long as they can, and help goes last of all.
func TestNarrowBarsKeepFeatureKeys(t *testing.T) {
	home := press(start(newTestService(), 120, 40), "tab")
	app := press(home, "enter")
	bars := map[string][][2]string{"home": home.homeKeys(), "app": app.appKeys()}
	for name, keys := range bars {
		for w := 30; w <= 160; w++ {
			m := home
			m.width = w
			bar := ansi.Strip(m.keyBar(keys))
			has := func(word string) bool { return strings.Contains(bar, word) }
			for _, feature := range []string{"Signing key", "Reload", "Report"} {
				if inList(keys, feature) && !has(feature) && (has("Select") || has("Choose")) {
					t.Errorf("%s at %d: %q went before the arrows: %q", name, w, feature, bar)
				}
				if inList(keys, feature) && has(feature) && !has("Help") {
					t.Errorf("%s at %d: help went before %q: %q", name, w, feature, bar)
				}
			}
		}
	}
}

// inList reports whether a key's word is in a bar's keys.
func inList(keys [][2]string, word string) bool {
	for _, k := range keys {
		if k[1] == word {
			return true
		}
	}
	return false
}
