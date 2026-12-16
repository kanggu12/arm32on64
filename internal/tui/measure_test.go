package tui

import (
	"errors"
	"fmt"
	"image/color"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// measureSizes are the sizes every frame is measured at: the least the
// interface lays out on, the common ones, and a large one.
var measureSizes = [][2]int{{60, 18}, {80, 24}, {99, 30}, {100, 30}, {120, 40}, {160, 50}}

// eachFrame calls f with every scene's frame at every measured size, on a
// dark and a light background.
func eachFrame(t *testing.T, f func(t *testing.T, name string, w, h int, frame string)) {
	for _, sc := range scenes {
		for _, sz := range measureSizes {
			for _, dark := range []bool{true, false} {
				name := sc.name + "-" + itoa(sz[0]) + "x" + itoa(sz[1])
				if !dark {
					name += "-light"
				}
				f(t, name, sz[0], sz[1], sc.draw(sz[0], sz[1], dark))
			}
		}
	}
}

// TestEveryFrameIsExactlyTheScreen holds that every line of every frame is
// the screen's width, no more and no less, and there are as many lines as
// rows: nothing wraps, nothing is left over from a frame before.
func TestEveryFrameIsExactlyTheScreen(t *testing.T) {
	eachFrame(t, func(t *testing.T, name string, w, h int, frame string) {
		lines := strings.Split(frame, "\n")
		if len(lines) != h {
			t.Errorf("%s: %d lines, want %d", name, len(lines), h)
		}
		for i, l := range lines {
			if got := lipgloss.Width(l); got != w {
				t.Errorf("%s: line %d is %d cells, want %d: %q", name, i, got, w, ansi.Strip(l))
			}
		}
	})
}

// TestNothingTouchesTheScreensEdges holds the page's margin: no text in the
// first or the last column of any frame.
func TestNothingTouchesTheScreensEdges(t *testing.T) {
	eachFrame(t, func(t *testing.T, name string, w, h int, frame string) {
		for i, l := range strings.Split(ansi.Strip(frame), "\n") {
			r := []rune(l)
			if len(r) == 0 {
				continue
			}
			if r[0] != ' ' || r[len(r)-1] != ' ' {
				t.Errorf("%s: line %d touches an edge: %q", name, i, l)
			}
		}
	})
}

// TestBoxesStandClear holds that a box over the screen has a cleared row
// above and below it, a blank row inside its border at its top and its
// foot, and two cells of room inside each side: nothing touches its border.
func TestBoxesStandClear(t *testing.T) { eachFrame(t, boxStandsClear) }

// TestALongBoxIsCut holds a box whose words or path are longer than the
// screen: it stands clear as any other, and says as much as there is room
// for, from its start.
func TestALongBoxIsCut(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("the device answered something else ", 60))
	path := "/home/user" + strings.Repeat("/a-folder-in-a-folder", 60) + "/app.apk"
	for name, d := range map[string]*dialog{
		"error": errorBox("Could not start "+long, errors.New(long)),
		"path":  {cat: catNative, mark: "✓", title: "Saved the report", path: path},
		"both":  {cat: catFail, mark: "✗", title: "Could not open the folder", text: []string{long}, path: path},
		"form":  {cat: catNeeds, mark: block, title: "Go to a folder", fields: []field{{label: "Path"}}, err: "Nothing is at " + path + ".", yes: "Go"},
	} {
		for _, sz := range measureSizes {
			m := start(newTestService(), sz[0], sz[1])
			m.dlg = d
			frame, at := m.render(), name+" "+itoa(sz[0])+"x"+itoa(sz[1])
			boxStandsClear(t, at, sz[0], sz[1], frame)
			page := ansi.Strip(frame)
			// A path alone has the whole of a tall screen.
			if !strings.Contains(page, "…") && (name != "path" || sz[1] < 40) {
				t.Errorf("%s: nothing says it was cut", at)
			}
			for _, want := range map[string][]string{"error": {"The device answered something"}, "path": {"/home/user/a-folder", "/app.apk"},
				"both": {"the device answered something", "/home/user/a-folder", "/app.apk"}, "form": {"Nothing is at", "Path"}}[name] {
				if !strings.Contains(page, want) {
					t.Errorf("%s: no %q:\n%s", at, want, page)
				}
			}
		}
	}
}

// boxStandsClear checks one frame's box, if it has one.
func boxStandsClear(t *testing.T, name string, w, h int, frame string) {
	lines := strings.Split(ansi.Strip(frame), "\n")
	top, foot := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "┌") {
			top = i
		}
		if strings.Contains(l, "└") {
			foot = i
		}
	}
	if top < 0 && foot < 0 {
		return
	}
	if top < 1 || foot < 0 || foot >= len(lines)-1 {
		t.Errorf("%s: the box does not fit the screen (rows %d to %d)", name, top, foot)
		return
	}
	left := strings.Index(lines[top], "┌")
	right := left + len([]rune(strings.TrimSpace(lines[top]))) - 1
	at := func(i, col int) rune { return []rune(lines[i])[col] }
	for _, i := range []int{top - 1, foot + 1} {
		if strings.TrimSpace(lines[i]) != "" {
			t.Errorf("%s: the row by the box, %d, is not clear: %q", name, i, lines[i])
		}
	}
	for _, i := range []int{top + 1, foot - 1} {
		inner := string([]rune(lines[i])[utf8.RuneCountInString(lines[i][:left])+1 : right])
		if strings.TrimSpace(inner) != "" {
			t.Errorf("%s: the box's row %d inside its border is not blank: %q", name, i, inner)
		}
	}
	col := utf8.RuneCountInString(lines[top][:left])
	for i := top + 1; i < foot; i++ {
		if at(i, col) != '│' || at(i, col+right-left) != '│' {
			t.Errorf("%s: the box's border is broken at row %d: %q", name, i, lines[i])
			continue
		}
		for _, c := range []int{col + 1, col + 2, col + right - left - 2, col + right - left - 1} {
			if at(i, c) != ' ' {
				t.Errorf("%s: text touches the box's border at row %d: %q", name, i, lines[i])
				break
			}
		}
	}
}

// TestTheDonePageKeepsItsChoices holds the page a pack ends on at every size
// from the least: every choice is on it, whole, whatever else there is to
// say, and how it ended.
func TestTheDonePageKeepsItsChoices(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("the device answered something else ", 60))
	for name, setup := range map[string]func(*testService){
		"installed": func(s *testService) { s.noKey = true },
		"failed":    func(s *testService) { s.noKey = true; s.Fail["Install"] = long },
	} {
		for _, keys := range []string{"p down down down enter enter enter p", "p enter enter down down enter p", "p down down enter enter enter"} {
			for w := 60; w <= 124; w += 8 {
				for h := 18; h <= 30; h++ {
					s := newTestService()
					setup(s)
					m := snapshot(s, newMemFS(), w, h, true, strings.Fields(keys))
					if m.wiz.step != wDone {
						t.Fatalf("%s, %s: step %d", name, keys, m.wiz.step)
					}
					page := ansi.Strip(m.render())
					for _, want := range append(m.doneActions(), map[bool]string{true: "✓ ", false: "✗ "}[m.wiz.runErr == nil]) {
						if !strings.Contains(page, want) {
							t.Errorf("%s, %s, %dx%d: no %q:\n%s", name, keys, w, h, want, page)
						}
					}
				}
			}
		}
	}
}

// TestShortScreensSayWhatIsLeftOut holds the pages with more to say than a
// short screen has rows: every key in the help is reached by scrolling, and
// every one of an app's settings is on its page.
func TestShortScreensSayWhatIsLeftOut(t *testing.T) {
	for _, sz := range [][2]int{{60, 18}, {80, 18}, {80, 20}} {
		at := itoa(sz[0]) + "x" + itoa(sz[1])
		m := press(start(newTestService(), sz[0], sz[1]), "?")
		seen := ansi.Strip(m.render())
		if !strings.Contains(seen, "more lines") || !strings.Contains(seen, "Scroll") {
			t.Errorf("%s: help does not say there is more:\n%s", at, seen)
		}
		for range 60 {
			m = press(m, "down")
			seen += ansi.Strip(m.render())
		}
		for _, s := range helpSections {
			for _, k := range s.keys {
				if !strings.Contains(seen, k[1]) {
					t.Errorf("%s: help never shows %q", at, k[1])
				}
			}
		}
		// The end is the end: one row up from it shows at once.
		if end := m.helpAt; press(m, "up").helpAt != end-1 {
			t.Errorf("%s: scrolled past the end of the help", at)
		}
		// Marble Run, a Unity app, has one setting more than the others.
		page := ansi.Strip(press(start(newTestService(), sz[0], sz[1]), "tab", "down", "enter").render())
		for _, c := range tilesFor(shownSettings(false, "unity-il2cpp")) {
			if !strings.Contains(page, c.name) {
				t.Errorf("%s: no %q on the app's page:\n%s", at, c.name, page)
			}
		}
	}
}

// TestManyDevicesKeepTheSelectedOneInSight holds both lists of devices with
// more of them than rows: the one the keys are on is always drawn, and so
// are the apps' table and the choice of only a file under them.
func TestManyDevicesKeepTheSelectedOneInSight(t *testing.T) {
	var names []string
	for i := range 30 {
		names = append(names, "Phone "+itoa(100+i))
	}
	for _, sz := range measureSizes {
		s := newTestService()
		s.devices = phones(names...)
		m := start(s, sz[0], sz[1])
		at := itoa(sz[0]) + "x" + itoa(sz[1])
		wizard := press(m, "p", "enter", "enter")
		for _, n := range names {
			row := block + " " + n
			if page := ansi.Strip(m.render()); !strings.Contains(page, row) || !strings.Contains(page, "PACKED APPS") || !strings.Contains(page, "Nothing packed") {
				t.Fatalf("%s: %s is selected and not in sight:\n%s", at, n, page)
			}
			if page := ansi.Strip(wizard.render()); !strings.Contains(page, "● "+n) || !strings.Contains(page, "Only pack it") {
				t.Fatalf("%s: %s is chosen and not in sight:\n%s", at, n, page)
			}
			m, wizard = press(m, "down"), press(wizard, "down")
		}
		// A click takes the device drawn on its row, not the one that would
		// be there with every device in sight.
		for _, list := range []model{m, wizard} {
			for y, l := range strings.Split(ansi.Strip(list.render()), "\n") {
				i := strings.Index(l, " Phone 1")
				if i < 0 || !strings.Contains(l, "needs arm32on64") {
					continue
				}
				name := l[i+1 : i+1+len("Phone 100")]
				next, _ := list.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: ansi.StringWidth(l[:i+1]), Y: y})
				got := next.(model)
				d, _ := got.device()
				if list.screen == scrWizard {
					d = got.wiz.to.dev
				}
				if d.Model != name {
					t.Errorf("%s: a click on %s took %s", at, name, d.Model)
				}
			}
		}
		if page := ansi.Strip(wizard.render()); !strings.Contains(page, "● Only pack it") {
			t.Errorf("%s: only a file is chosen and not in sight:\n%s", at, page)
		}
	}
}

// TestALongNameIsCutInTheHeader holds an app's page for an app with a long
// name: the header has its start at every size, ending in ….
func TestALongNameIsCutInTheHeader(t *testing.T) {
	for _, sz := range measureSizes {
		m := press(start(newTestService(), sz[0], sz[1]), "tab", "enter")
		m.ap.app.Label = strings.TrimSpace(strings.Repeat("The Long Voyage of ", 12))
		frame := m.render()
		head, _, _ := strings.Cut(ansi.Strip(frame), "\n")
		if !strings.Contains(head, "The Long Voy") || !strings.Contains(head, "…") || lipgloss.Width(head) != sz[0] || !strings.HasSuffix(head, " ") {
			t.Errorf("%dx%d: the header is %q", sz[0], sz[1], head)
		}
		for i, l := range strings.Split(ansi.Strip(frame), "\n") {
			if !strings.HasSuffix(l, " ") {
				t.Errorf("%dx%d: line %d touches the edge: %q", sz[0], sz[1], i, l)
			}
		}
	}
}

// TestTablesLineUp holds the home screen's columns: each header word over
// the values under it, and the two tables' second and third columns under
// each other. find looks for the names whole: no common size cuts them.
func TestTablesLineUp(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {100, 24}, {110, 30}, {120, 40}} {
		lines := strings.Split(ansi.Strip(scenes[1].draw(sz[0], sz[1], true)), "\n")
		col := func(line, word string) int {
			i := strings.Index(line, word)
			if i < 0 {
				return -1
			}
			return utf8.RuneCountInString(line[:i])
		}
		find := func(word string) string {
			for _, l := range lines {
				// A table's row: its square, then the name.
				if strings.Contains(l, word) && (strings.Contains(l, block+" "+word) || strings.ToUpper(word) == word) {
					return l
				}
			}
			t.Fatalf("%dx%d: no line has %q", sz[0], sz[1], word)
			return ""
		}
		head, app := find("DEVICES"), find("PACKED APPS")
		checks := []struct{ line, head, row, value string }{
			{head, "ANDROID", find("Example Phone X9"), "17"},
			{head, "32-BIT APPS", find("Example Phone X9"), "needs arm32on64"},
			{app, "VERSION", find("Pixel Farm"), "3.0.1"},
			{app, "SETTINGS", find("Pixel Farm"), "60 fps"},
			{head, "DEVICES", find("Example Phone X9"), "Example"},
			{app, "PACKED APPS", find("Pixel Farm"), "Pixel Farm"},
		}
		for _, c := range checks {
			if h, v := col(c.line, c.head), col(c.row, c.value); h != v {
				t.Errorf("%dx%d: %s at %d, %q under it at %d", sz[0], sz[1], c.head, h, c.value, v)
			}
		}
		for _, pair := range [][2]string{{"ANDROID", "VERSION"}, {"32-BIT APPS", "PACKED BY"}} {
			if a, v := col(head, pair[0]), col(app, pair[1]); a != v {
				t.Errorf("%dx%d: the tables' columns differ: %s at %d, %s at %d", sz[0], sz[1], pair[0], a, pair[1], v)
			}
		}
	}
}

// TestPackingBarsShareOneScale holds that the steps' bars start in one
// column and are one length, so their fill compares.
func TestPackingBarsShareOneScale(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {120, 40}} {
		frame := ansi.Strip(scene{keys: toPacked, setup: func(s *testService) { s.holdAfter = 25 }}.draw(sz[0], sz[1], true))
		start, length := -1, -1
		rows := 0
		for i, l := range strings.Split(frame, "\n") {
			// A step's bar is a run of eight blocks or more; the segment
			// bar under the header is not a step's.
			loc := barRun.FindStringIndex(l)
			if i < 2 || loc == nil {
				continue
			}
			rows++
			at := utf8.RuneCountInString(l[:loc[0]])
			n := utf8.RuneCountInString(l[loc[0]:loc[1]])
			if start < 0 {
				start, length = at, n
				continue
			}
			if at != start || n != length {
				t.Errorf("%dx%d: a bar at %d of %d cells, the first at %d of %d", sz[0], sz[1], at, n, start, length)
			}
		}
		if rows < 3 {
			t.Errorf("%dx%d: %d bars, want 3", sz[0], sz[1], rows)
		}
	}
}

// barRun is a bar's cells in a frame without its colours: lit blocks and,
// in the track's colour, more blocks.
var barRun = regexp.MustCompile(`▪{8,}`)

// TestHeaderSidesStayApart holds that a header's right side, when there is
// one, is at least headerGap cells from its left side and ends a cell
// short of the edge.
func TestHeaderSidesStayApart(t *testing.T) {
	eachFrame(t, func(t *testing.T, name string, w, h int, frame string) {
		head := []rune(strings.Split(ansi.Strip(frame), "\n")[0])
		text := strings.TrimRight(string(head), " ")
		if strings.TrimSpace(text) == "" {
			return
		}
		// The longest run of spaces is the gap between the sides.
		run, best := 0, 0
		for _, r := range []rune(text) {
			if r == ' ' {
				run++
				best = max(best, run)
			} else {
				run = 0
			}
		}
		if best > 5 && best < headerGap {
			t.Errorf("%s: the header's sides are %d cells apart: %q", name, best, text)
		}
		if best >= headerGap && utf8.RuneCountInString(text) != w-1 {
			t.Errorf("%s: the header's right side ends at %d, want %d", name, utf8.RuneCountInString(text), w-1)
		}
	})
}

// TestASCIIConsolesGetOnlyASCII holds that with MarksASCII every frame is
// ASCII but for the words in it, and still exactly the screen: the screen
// that asks for a larger window too.
func TestASCIIConsolesGetOnlyASCII(t *testing.T) {
	SetMarks(MarksASCII)
	defer SetMarks(MarksUnicode)
	for _, sc := range scenes {
		// 50x15 is below the least size: it draws the screen that says so.
		for _, sz := range [][2]int{{80, 24}, {120, 40}, {50, 15}} {
			frame := ansi.Strip(sc.draw(sz[0], sz[1], true))
			for i, l := range strings.Split(frame, "\n") {
				for _, r := range l {
					if r > 0x7e {
						t.Errorf("%s %dx%d: line %d has %q: %q", sc.name, sz[0], sz[1], i, r, l)
						break
					}
				}
				if len(l) != sz[0] {
					t.Errorf("%s %dx%d: line %d is %d cells", sc.name, sz[0], sz[1], i, len(l))
				}
			}
		}
	}
}

// TestNoColorStillShowsTheSelection holds that with NO_COLOR, which turns
// every colour off, the selected row is still told apart (in reverse video)
// and what a colour said is said by a mark.
func TestNoColorStillShowsTheSelection(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, sc := range []scene{{name: "home"}, {name: "home-apps", keys: "tab"}, {name: "wiz-file", keys: "p"}} {
		frame := sc.draw(80, 24, true)
		if !strings.Contains(frame, "\x1b[7m") {
			t.Errorf("%s: no row in reverse video", sc.name)
		}
	}
	// The wizard's bar: the steps to come are dots, the open one its own
	// mark.
	frame := ansi.Strip(scene{keys: toSettings}.draw(80, 24, true))
	bar := strings.Split(frame, "\n")[1]
	if !strings.Contains(bar, "▬") || !strings.Contains(bar, "·") {
		t.Errorf("no colour: the steps' bar does not tell the steps apart: %q", bar)
	}
}

// TestFewColoursGetThePlainLook holds what a terminal with fewer than 256
// colours is drawn: no colour at all, which it would turn into the nearest
// of its 16, the selected row in reverse video; and the colours come back
// where the terminal says it has more.
func TestFewColoursGetThePlainLook(t *testing.T) {
	colour := regexp.MustCompile(`\x1b\[[0-9;:]*(3[0-9]|4[0-9]|9[0-7]|10[0-7])[;:m]`)
	for _, p := range []colorprofile.Profile{colorprofile.NoTTY, colorprofile.ASCII, colorprofile.ANSI} {
		for _, sc := range scenes {
			next, _ := sc.model(80, 24, true).Update(tea.ColorProfileMsg{Profile: p})
			// What the terminal says of its background changes nothing.
			next, _ = next.Update(tea.BackgroundColorMsg{Color: color.White})
			if c := colour.FindString(next.(model).render()); c != "" {
				t.Errorf("%s with %s colours: %q in the frame", sc.name, p, c)
			}
		}
	}
	next, _ := scenes[1].model(80, 24, true).Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI})
	if !strings.Contains(next.(model).render(), "\x1b[7m") {
		t.Error("16 colours: the selected device is not in reverse video")
	}
	next, _ = next.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	if !colour.MatchString(next.(model).render()) {
		t.Error("a terminal that says it has every colour is still drawn without")
	}
}

// contrast is the WCAG contrast ratio of two colours given as #RRGGBB.
func contrast(a, b string) float64 {
	lum := func(hex string) float64 {
		v, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
		ch := func(c uint64) float64 {
			s := float64(c) / 255
			if s <= 0.03928 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*ch(v>>16&0xff) + 0.7152*ch(v>>8&0xff) + 0.0722*ch(v&0xff)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// hex is a colour as #RRGGBB.
func hex(c interface{ RGBA() (r, g, b, a uint32) }) string {
	r, g, b, _ := c.RGBA()
	return "#" + strings.ToUpper(strconv.FormatUint(uint64(r>>8)<<16|uint64(g>>8)<<8|uint64(b>>8), 16))
}

// TestColoursReadOnEverySurface holds the theme's contrast: every colour
// words are written in reads at 4.5:1 or more on the terminal's
// background, on the selected row and the panel, and on a tile; so does
// faint, which draws separators and hints, on the first two.
func TestColoursReadOnEverySurface(t *testing.T) {
	// The backgrounds the screenshots are taken on stand for the
	// terminal's own.
	backgrounds := map[bool]string{true: "#161719", false: "#FFFFFF"}
	for _, dark := range []bool{true, false} {
		th := newTheme(dark, false)
		surfaces := map[string]string{"background": backgrounds[dark], "selected": pad(hex(th.selected)), "tile": pad(hex(th.tile)), "sheet": pad(hex(th.sheet))}
		texts := map[string]string{"ink": pad(hex(th.ink)), "muted": pad(hex(th.muted)), "brand": pad(hex(th.brand))}
		for c, col := range th.cat {
			texts["category "+itoa(int(c))] = pad(hex(col))
		}
		for sn, s := range surfaces {
			for tn, tc := range texts {
				if r := contrast(s, tc); r < 4.5 {
					t.Errorf("dark=%v: %s on %s reads at %.2f:1, want 4.5", dark, tn, sn, r)
				}
			}
			if r := contrast(s, pad(hex(th.faint))); r < 4.5 && (sn == "background" || sn == "selected") {
				t.Errorf("dark=%v: faint on %s at %.2f:1, want 4.5", dark, sn, r)
			}
		}
		// A sheet's surface is its only edge: it must not be the
		// background's own colour.
		if strings.EqualFold(pad(hex(th.sheet)), backgrounds[dark]) {
			t.Errorf("dark=%v: a sheet is the background's colour and has no edge", dark)
		}
		// Keycaps and fields share a surface: the key or what is typed in
		// ink, and a field's hint as the field draws it.
		if r := contrast(pad(hex(th.key)), pad(hex(th.ink))); r < 4.5 {
			t.Errorf("dark=%v: a key on its cap reads at %.2f:1", dark, r)
		}
		line := field{hint: "hint"}.view(th, 20, true)[1]
		at := strings.Index(line, "hint")
		sgr := line[strings.LastIndex(line[:at], "\x1b["):at]
		var cr, cg, cb int
		if _, err := fmt.Sscanf(sgr, "\x1b[38;2;%d;%d;%dm", &cr, &cg, &cb); err != nil {
			t.Fatalf("the hint's colour: %q: %v", sgr, err)
		}
		if r := contrast(pad(hex(th.key)), fmt.Sprintf("#%02X%02X%02X", cr, cg, cb)); r < 4.5 {
			t.Errorf("dark=%v: a field's hint reads at %.2f:1, want 4.5", dark, r)
		}
	}
}

// pad writes #RGB-short hex as six digits.
func pad(h string) string {
	return "#" + strings.Repeat("0", 7-len(h)) + strings.TrimPrefix(h, "#")
}

// TestADevBuildsVersionFits holds the header with the version make stamps
// between releases, the longest it gets: shown whole, the frame still
// exactly the screen and the header's sides apart.
func TestADevBuildsVersionFits(t *testing.T) {
	Version = "0.1.0-dev+bbe500f.dirty"
	defer func() { Version = "0.1.0" }()
	for _, sc := range scenes {
		for _, sz := range sizes {
			frame := ansi.Strip(sc.draw(sz[0], sz[1], true))
			lines := strings.Split(frame, "\n")
			if !strings.Contains(lines[0], " "+Version+" ") {
				t.Errorf("%s %dx%d: the header does not show %s: %q", sc.name, sz[0], sz[1], Version, lines[0])
			}
			for i, l := range lines {
				if n := utf8.RuneCountInString(l); n != sz[0] {
					t.Errorf("%s %dx%d: line %d is %d cells", sc.name, sz[0], sz[1], i, n)
				}
			}
		}
	}
}

// TestWhatDoesNotFitIsScrolledTo holds the pages that say more than a short
// screen has rows: a sign says that there is more and, where the arrows do
// something else, which keys show it, and with them all of it is seen.
func TestWhatDoesNotFitIsScrolledTo(t *testing.T) {
	newKey := func(s *testService) { s.noKey = true }
	for _, c := range []struct {
		name, keys, scroll string
		setup              func(*testService)
		says               []string
	}{
		{"a device's details", "", "pgdown", nil, []string{"arm64-v8a", "SDK 37", "R5CX10ABCDE", "2 with settings changed"}},
		{"an app's details", "tab down down", "pgdown", nil,
			[]string{"60 fps", "Performance HUD", "Trace log", "net.example.pixelfarm", "Cocos2d-x"}},
		{"an app's page", "tab down down enter", "pgdown", nil,
			[]string{"Trace log", "How often the app may draw", "set on this phone", "R5CX10ABCDE", "None saved yet"}},
		{"the app to pack", "p enter", "down", nil,
			[]string{"armeabi-v7a", "marble-run.apk", "Adds the runtime", "Raises the minimum SDK", "Raises the target SDK", "Signs it with the key"}},
		{"the last page", "p down down down enter enter enter enter", "pgdown", newKey,
			[]string{"New signing key", "Updates of the apps it signs", "Added the runtime", "Signed with the key", "1 expansion file copied", "Pack another app"}},
		{"help", "?", "pgdown", nil, []string{"Pack an app", "Signing key", "Open the folder", "A page up or down"}},
	} {
		for _, sz := range measureSizes {
			s := newTestService()
			if c.setup != nil {
				c.setup(s)
			}
			m := press(start(s, sz[0], sz[1]), strings.Fields(c.keys)...)
			first := ansi.Strip(m.render())
			seen, at := first, m
			for range 30 {
				at = press(at, c.scroll)
				seen += "\n" + ansi.Strip(at.render())
			}
			for _, w := range c.says {
				if !strings.Contains(seen, w) {
					t.Errorf("%s at %dx%d never says %q:\n%s", c.name, sz[0], sz[1], w, first)
				}
			}
			if at.render() == m.render() {
				if strings.Contains(first, "more line") {
					t.Errorf("%s at %dx%d says there is more and does not scroll:\n%s", c.name, sz[0], sz[1], first)
				}
				continue
			}
			if !strings.Contains(first, "more line") || (c.scroll == "pgdown" && c.name != "help" && !strings.Contains(first, "pgdn")) {
				t.Errorf("%s at %dx%d does not say that it scrolls:\n%s", c.name, sz[0], sz[1], first)
			}
			// Its end is its end: one step back shows at once.
			if back := map[string]string{"pgdown": "pgup", "down": "up"}[c.scroll]; press(at, back).render() == at.render() {
				t.Errorf("%s at %dx%d scrolls past its end", c.name, sz[0], sz[1])
			}
		}
	}
}

// TestNoSentenceIsCutAtSixtyColumns holds the words that stand alone on the
// smallest screen: they go on in the next row, none ends in "…".
func TestNoSentenceIsCutAtSixtyColumns(t *testing.T) {
	for _, c := range []struct {
		name, keys string
		setup      func(*testService)
		says       string
	}{
		{"the key page without a key", "k", func(s *testService) { s.noKey = true }, "import one from another computer."},
		{"the longest step", "p down enter enter enter enter", func(s *testService) { s.holdAfter = 51 }, "Copying expansion files"},
	} {
		s := newTestService()
		c.setup(s)
		page := ansi.Strip(press(start(s, 60, 18), strings.Fields(c.keys)...).render())
		if words := strings.Join(strings.Fields(page), " "); !strings.Contains(words, c.says) || strings.Contains(page, "…") {
			t.Errorf("%s does not say %q in full:\n%s", c.name, c.says, page)
		}
	}
}
