package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/kanggu12/arm32on64/internal/core"
)

// listService lists the devices and the apps it is given, the same apps on
// every device.
type listService struct {
	*testService
	apps []core.InstalledApp
}

// List lists the apps given.
func (s *listService) List(ctx context.Context, serial string) ([]core.InstalledApp, error) {
	return s.apps, nil
}

// manyRows is a service with devs phones and n apps on each, named
// "Phone 00" and "App 00" on.
func manyRows(devs, n int) *listService {
	s := &listService{testService: newTestService()}
	var names []string
	for i := range devs {
		names = append(names, fmt.Sprintf("Phone %02d", i))
	}
	s.devices = phones(names...)
	for i := range n {
		s.apps = append(s.apps, core.InstalledApp{Package: fmt.Sprintf("com.example.a%02d", i), Label: fmt.Sprintf("App %02d", i),
			VersionName: "1.0", RuntimeVersion: "0.1.0", Settings: core.Settings{}, Sources: map[string]string{}})
	}
	return s
}

// tableRows counts the rows of the two home tables in a frame: a row is a
// name led by its square.
func tableRows(frame string) (devs, apps int) {
	for _, l := range strings.Split(ansi.Strip(frame), "\n") {
		devs += strings.Count(l, block+" Phone ")
		apps += strings.Count(l, block+" App ")
	}
	return devs, apps
}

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

// TestABoxKeepsItsPlaceWhenAnErrorComes holds a form in place when it says
// what is wrong: the row for the error is there from the start, so neither
// border moves when the error comes.
func TestABoxKeepsItsPlaceWhenAnErrorComes(t *testing.T) {
	// edges are the rows of a box's top and bottom borders.
	edges := func(m model) (int, int) {
		top, bottom := -1, -1
		for i, l := range strings.Split(ansi.Strip(m.render()), "\n") {
			if strings.Contains(l, "┌") {
				top = i
			}
			if strings.Contains(l, "└") {
				bottom = i
			}
		}
		return top, bottom
	}
	for _, sz := range [][2]int{{60, 18}, {80, 24}, {100, 30}, {120, 40}} {
		// Where the box stands before anything is typed. Each try opens a
		// box of its own: a box is shared by the models that have it.
		t0, b0 := edges(press(start(newTestService(), sz[0], sz[1]), "k", "e"))
		// A short password, then two that differ.
		short := press(start(newTestService(), sz[0], sz[1]), "k", "e", "tab", "type:abc", "enter")
		differ := press(start(newTestService(), sz[0], sz[1]), "k", "e", "tab", "type:abcdefgh", "tab", "type:abcdefgx", "enter")
		for name, m := range map[string]model{"short": short, "differ": differ} {
			if m.dlg == nil || m.dlg.err == "" {
				t.Fatalf("%dx%d %s: no error to show", sz[0], sz[1], name)
			}
			if t1, b1 := edges(m); t1 != t0 || b1 != b0 {
				t.Errorf("%dx%d %s: the box moved from rows %d-%d to %d-%d:\n%s", sz[0], sz[1], name, t0, b0, t1, b1, ansi.Strip(m.render()))
			}
		}
	}
}

// TestWideTablesShareTheRows holds the two home tables on a wide screen to
// every row there is: each gets what it needs, and when both have more than
// that, they get half each, the odd row to the table with the keys. Only
// one column keeps rows for the details under the tables.
func TestWideTablesShareTheRows(t *testing.T) {
	cases := []struct {
		devs, apps int
		keys       []string
		w, h       int
		want       [2]int
	}{
		// 36 rows of body: three for the titles and the blank between.
		{40, 40, nil, 120, 40, [2]int{17, 16}},
		{40, 40, []string{"tab"}, 120, 40, [2]int{16, 17}},
		{40, 2, nil, 120, 40, [2]int{31, 2}},
		{2, 40, nil, 120, 40, [2]int{2, 31}},
		{3, 3, nil, 120, 40, [2]int{3, 3}},
		// One column: four rows stay for the details.
		{40, 40, nil, 80, 24, [2]int{7, 6}},
	}
	for _, c := range cases {
		m := press(start(manyRows(c.devs, c.apps), c.w, c.h), c.keys...)
		if d, a := tableRows(m.render()); d != c.want[0] || a != c.want[1] {
			t.Errorf("%d devices, %d apps at %dx%d %v: %d and %d rows, want %v:\n%s", c.devs, c.apps, c.w, c.h, c.keys, d, a, c.want, ansi.Strip(m.render()))
		}
	}
}

// TestATableSaysWhichRowsItShows holds a table with more rows than room: its
// title row says, on its right, which rows are in sight and of how many;
// a table with every row in sight says nothing.
func TestATableSaysWhichRowsItShows(t *testing.T) {
	// title is the frame's row with a table's title.
	title := func(m model, word string) string {
		for _, l := range strings.Split(ansi.Strip(m.render()), "\n") {
			if strings.Contains(l, word) {
				return l
			}
		}
		return ""
	}
	m := start(manyRows(40, 40), 160, 40)
	if l := title(m, "DEVICES"); !strings.HasSuffix(strings.TrimRight(l[:strings.Index(l, "│")], " "), "1–17 of 40") {
		t.Errorf("the devices' title is %q", l)
	}
	if l := title(m, "PACKED APPS"); !strings.Contains(l, "1–16 of 40") {
		t.Errorf("the apps' title is %q", l)
	}
	// Twenty rows down, the rows around the selected one.
	if l := title(press(m, strings.Fields(strings.Repeat("down ", 20))...), "DEVICES"); !strings.Contains(l, "13–29 of 40") {
		t.Errorf("twenty rows down, the devices' title is %q", l)
	}
	// At 120 columns the pane makes room for it.
	if l := title(start(manyRows(40, 40), 120, 40), "PACKED APPS"); !strings.Contains(l, "1–16 of 40") {
		t.Errorf("at 120 columns the apps' title is %q", l)
	}
	few := start(manyRows(3, 3), 120, 40)
	for _, w := range []string{"DEVICES", "PACKED APPS"} {
		if l := title(few, w); strings.Contains(l, " of ") {
			t.Errorf("every row is in sight and the title says %q", l)
		}
	}
	SetMarks(MarksASCII)
	defer SetMarks(MarksUnicode)
	if l := title(m, "DEVICES"); !strings.Contains(l, "1-17 of 40") {
		t.Errorf("in ASCII the devices' title is %q", l)
	}
}

// TestLongValuesKeepWholeWords holds the version column to the longest
// version, up to a cap, so a long one shows whole; and a line of pieces
// between dots to whole pieces, the last ones left out where there is no
// room, not one cut in a word.
func TestLongValuesKeepWholeWords(t *testing.T) {
	s := manyRows(2, 2)
	s.apps[0].VersionName = "2.14.0-beta.3"
	s.apps[0].Package = "com.example.puzzle.deluxe"
	s.apps[0].Engine = core.EngineNative
	home := start(s, 120, 40)
	if page := ansi.Strip(home.render()); !strings.Contains(page, "2.14.0-beta.3") {
		t.Errorf("the version is cut:\n%s", page)
	}
	// Where the pane is short of room, the names come first: a long
	// version is cut before a name is.
	s.apps[1].Label = "Seventeen letters"
	if page := ansi.Strip(start(s, 100, 30).render()); !strings.Contains(page, block+" Seventeen letters") {
		t.Errorf("a name is cut for a long version:\n%s", page)
	}
	s.apps[1].Label = "App 01"
	// The app's page on a narrow screen: what it is in a line over the tiles.
	for _, w := range []int{60, 70, 80, 99} {
		m := press(start(s, w, 24), "tab", "enter")
		lines := strings.Split(ansi.Strip(m.render()), "\n")
		what := strings.TrimSpace(lines[2])
		if !strings.HasPrefix(what, "com.example.puzzle.deluxe") || strings.Contains(what, "…") {
			t.Errorf("%d: the app's line is %q", w, what)
		}
		// Every piece in it is a whole one.
		whole := map[string]bool{"com.example.puzzle.deluxe": true, "2.14.0-beta.3": true, "Native code": true, "packed with arm32on64 0.1.0": true}
		for _, piece := range strings.Split(what, " "+sep()+" ") {
			if !whole[piece] {
				t.Errorf("%d: %q is not a whole piece of %q", w, piece, what)
			}
		}
	}
}

// TestTheListPaneFitsItsNames holds the home screen's left pane to what its
// columns need on a wide screen, so a wider screen shows more of a name,
// not less: from its least width up to six tenths of the screen, the right
// pane keeping its own least width.
func TestTheListPaneFitsItsNames(t *testing.T) {
	long := "Example Phone With A Long Name"
	for _, sz := range [][2]int{{100, 30}, {120, 40}, {160, 50}, {220, 60}} {
		// paneRule is the cell of the rule between the panes, on the row of
		// the devices' title.
		paneRule := func(m model) int {
			for _, l := range strings.Split(ansi.Strip(m.render()), "\n") {
				if i := strings.Index(l, "DEVICES"); i >= 0 {
					return ansi.StringWidth(l[:strings.Index(l, "│")])
				}
			}
			return -1
		}
		short := start(manyRows(2, 2), sz[0], sz[1])
		if got := paneRule(short); got != 58 {
			t.Errorf("%dx%d: short names, the rule is at %d, want 58", sz[0], sz[1], got)
		}
		s := manyRows(2, 2)
		s.devices[0].Model = long
		m := start(s, sz[0], sz[1])
		col := paneRule(m)
		if col > sz[0]*6/10 || sz[0]-col-1 < 41 {
			t.Errorf("%dx%d: the rule is at %d", sz[0], sz[1], col)
		}
		// From 120 columns on, there is room for the name whole.
		if page := ansi.Strip(m.render()); sz[0] >= 120 && !strings.Contains(page, block+" "+long) {
			t.Errorf("%dx%d: the name is cut:\n%s", sz[0], sz[1], page)
		}
	}
}

// TestNoDescriptionEndsInALoneWord holds every setting's description, at
// every width a page or a sheet gives it, to a last line of two words at
// least: one word alone on a line reads as left over.
func TestNoDescriptionEndsInALoneWord(t *testing.T) {
	for _, c := range catalogue {
		for w := 24; w <= 90; w++ {
			lines := wrap(c.about, w)
			if last := lines[len(lines)-1]; len(lines) > 1 && !strings.Contains(last, " ") {
				t.Errorf("%s at %d ends in %q: %q", c.name, w, last, lines)
			}
			for _, l := range lines {
				if ansi.StringWidth(l) > w {
					t.Errorf("%s at %d: %q is wider", c.name, w, l)
				}
			}
		}
	}
}

// TestTheScreenIsDrawnAsOftenAsTheAnimationNeeds holds the renderer to a
// rate well under its default of 60 frames a second, which wakes an idle
// screen hundreds of times a second, and to one whose frames fall evenly
// on the animation's: each of its frames waits as long for the screen.
func TestTheScreenIsDrawnAsOftenAsTheAnimationNeeds(t *testing.T) {
	frame := time.Second / time.Duration(frameRate)
	if frameRate > 30 || frameRate < 20 {
		t.Errorf("the screen is drawn %d times a second", frameRate)
	}
	if animationStep%frame != 0 {
		t.Errorf("a step of the animation, %v, is not a whole number of frames of %v", animationStep, frame)
	}
}
