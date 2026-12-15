package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// choice is one value a setting can take, and how the screen says it.
type choice struct {
	value string // as core.Settings holds it
	words string // as the screen shows it
}

// setting is one of the runtime's settings as the screen offers it: a tile
// on the wizard's Settings page and on an app's page, changed in a sheet.
// What the setting takes, its default and whether only packing reads it
// are core's (core.Setting); the words are the screen's.
type setting struct {
	key     string   // core's key
	name    string   // the tile's label
	about   string   // one line in the sheet: what it does
	choices []choice // the values offered
	// same are values core takes that mean what an offered one does,
	// shown with its words: "off" is "0" for the frame rate.
	same map[string]string
	// unity is a setting only Unity games read: offered for those alone.
	unity bool
}

// onOff is the two choices of a switch.
var onOff = []choice{{"on", "On"}, {"off", "Off"}}

// catalogue is every setting, in the order the tiles show them: those that
// change how the app runs, then those that only record.
var catalogue = []setting{
	{key: core.KeyFrameRate, name: "Frame rate", about: "How often the app may draw a frame. Automatic is 60 fps, or the display's own rate in a Unity game set to match it.",
		choices: []choice{{"auto", "Automatic"}, {"30", "30 fps"}, {"60", "60 fps"}, {"90", "90 fps"}, {"120", "120 fps"}, {"0", "As the app sets"}},
		same:    map[string]string{"off": "0"}},
	{key: core.KeyPacing, name: "Frame pacing", about: "Holds each frame to whole display refreshes, so motion stays even.", choices: onOff},
	{key: core.KeyUnityFPS, name: "Unity frame rate", about: "Raises the frame rate a Unity game caps itself at.", unity: true,
		choices: []choice{{"off", "As the game sets"}, {"auto", "Match the display"}, {"60", "60 fps"}, {"120", "120 fps"}}},
	{key: core.KeyAccuracy, name: "CPU accuracy", about: "Fast takes shortcuts almost every app is fine with; exact takes none.",
		choices: []choice{{"fast", "Fast"}, {"exact", "Exact"}}},
	{key: core.KeyHUD, name: "Performance HUD", about: "Frame rate and frame times drawn over the app.", choices: onOff},
	{key: core.KeyStats, name: "Statistics", about: "Logs performance every five seconds, kept for a report.", choices: onOff},
	{key: core.KeyTrace, name: "Trace log", about: "Logs signals and hang dumps, kept for a report.", choices: onOff},
	{key: core.KeyRaiseTarget, name: "Target SDK", about: "Raises a target below 24, which newer Android refuses.",
		choices: []choice{{"on", "At least 24"}, {"off", "Keep as it is"}}},
}

// defaults are the settings an app is packed with when none is changed,
// as core has them.
func defaults() core.Settings { return core.Defaults() }

// packOnly reports whether only packing reads the setting, so that an
// installed app's page leaves it out.
func (c setting) packOnly() bool {
	info, _ := core.Setting(c.key)
	return info.Packing
}

// def is the setting's default value, as core has it.
func (c setting) def() string { return core.Defaults()[c.key] }

// shownSettings are the settings offered for an app: those packing reads
// only when packing, the Unity one only for a Unity game.
func shownSettings(packing bool, engine string) []setting {
	var out []setting
	for _, c := range catalogue {
		if c.packOnly() && !packing {
			continue
		}
		if c.unity && !strings.HasPrefix(engine, "unity") {
			continue
		}
		out = append(out, c)
	}
	return out
}

// valueWords is how the screen says a setting's value: the choice's words,
// or the value itself for one the screen does not offer (a rate the
// command line set, such as 75).
func (c setting) valueWords(v string) string {
	if v == "" {
		v = c.def()
	}
	if s, ok := c.same[v]; ok {
		v = s
	}
	for _, ch := range c.choices {
		if ch.value == v {
			return ch.words
		}
	}
	// A rate is a number of frames a second.
	if info, _ := core.Setting(c.key); info.Rate && strings.Trim(v, "0123456789") == "" {
		return v + " fps"
	}
	// One set from outside may hold anything.
	return clean(v)
}

// index is the place of a value among the choices, or the default's for
// one not offered.
func (c setting) index(v string) int {
	if s, ok := c.same[v]; ok {
		v = s
	}
	for i, ch := range c.choices {
		if ch.value == v {
			return i
		}
	}
	for i, ch := range c.choices {
		if ch.value == c.def() {
			return i
		}
	}
	return 0
}

// valueOf is a setting's value in s, or its default where s has none; a
// value that means what an offered one does is that one.
func valueOf(s core.Settings, c setting) string {
	v := strings.ToLower(s[c.key])
	if v == "" {
		return c.def()
	}
	if same, ok := c.same[v]; ok {
		return same
	}
	return v
}

// tileGrid lays settings tiles out in w cells: as many columns as fit
// tiles of 22 cells or more, three at most, two cells between them.
type tileGrid struct {
	cols, w int // columns, and the narrowest tile's width
	gap     int // cells between two tiles
	extra   int // the first extra columns are a cell wider, to fill w
}

// gridFor is the grid for n tiles in w cells.
func gridFor(n, w int) tileGrid {
	const least, gap = 22, 2
	cols := max(1, min(3, (w+gap)/(least+gap)))
	cols = min(cols, max(1, n))
	tw := (w - gap*(cols-1)) / cols
	return tileGrid{cols: cols, w: tw, gap: gap, extra: w - gap*(cols-1) - tw*cols}
}

// col is where column c starts and how wide its tiles are.
func (g tileGrid) col(c int) (x, w int) {
	x = c*(g.w+g.gap) + min(c, g.extra)
	w = g.w
	if c < g.extra {
		w++
	}
	return x, w
}

// tileState is how one tile stands.
type tileState struct {
	cursor  bool // the one the arrows are on
	changed bool // differs from what is applied: waits for Apply
	custom  bool // differs from the default
}

// sourceWords say where a value that is not the default comes from: the
// app was packed with it, it was set on the device since, or a system
// property goes over both.
var sourceWords = map[string]string{core.SourcePacked: "from packing", core.SourceDevice: "set on this phone",
	core.SourceProperty: "from a system property"}

// propertyWords say what a property means for what the page sets.
const propertyWords = ": it goes over what is applied here, until the device restarts"

// sourceLine says, under the tiles, where the chosen setting's value comes
// from; "" for the default, which comes from nowhere, and for one changed
// here and not applied yet.
func (t theme) sourceLine(c setting, a core.InstalledApp, shown string) string {
	v, from := valueOf(a.Settings, c), a.Sources[c.key]
	// A property holds the default too: it keeps what is set here out.
	if v != shown || sourceWords[from] == "" || (v == c.def() && from != core.SourceProperty) {
		return ""
	}
	say := ", " + sourceWords[from]
	if from == core.SourceProperty {
		say += propertyWords
	}
	return fg(t.ink).Render(c.valueWords(v)) + fg(t.muted).Render(say)
}

// tile draws one setting's tile in w cells, two rows on the raised
// surface: its name, then its value. The tile under the cursor has the
// brand's bar on its left; a value waiting to be applied is in the brand's
// colour, with a dot; one that is not the default has a quiet dot.
func (t theme) tileView(c setting, value string, w int, st tileState, bg color.Color) []string {
	bar := " "
	if st.cursor {
		bar = fg(t.brand).Render("▌")
	}
	name := fg(t.muted).Render(c.name)
	val := bold(t.ink).Render(c.valueWords(value))
	tail := ""
	switch {
	case st.changed:
		// Waits to be applied: the brand's colour and a dot at its end.
		val = bold(t.brand).Render(c.valueWords(value))
		tail = fg(t.brand).Render("•")
	case st.custom:
		// Not the default: a quiet dot, so changed settings stand out
		// from a distance.
		tail = fg(t.muted).Render("•")
	}
	if t.plain && st.changed {
		// No colour to tell a waiting value by: a word does.
		tail = "*"
	}
	// One cell of padding after the bar and before the tile's right edge;
	// the dot one space after the value, in every tile alike.
	inner := w - 3
	if tail != "" {
		val = trunc(val, inner-2) + " " + tail
	}
	row1 := bar + " " + fit(name, inner) + " "
	row2 := bar + " " + fit(val, inner) + " "
	return []string{highlight(row1, bg, w), highlight(row2, bg, w)}
}

// tiles draws the settings as a grid in w cells, cur the tile under the
// cursor (-1 for none), with a blank row between two rows of tiles; each
// line is exactly w cells. applied is what the app has now, s what is
// shown.
func (t theme) tiles(list []setting, s, applied core.Settings, cur, w int, bg surface) []string {
	g := gridFor(len(list), w)
	var out []string
	for r := 0; r*g.cols < len(list); r++ {
		if r > 0 {
			out = append(out, bg.fill(w))
		}
		rows := []string{"", ""}
		for c := 0; c < g.cols; c++ {
			i := r*g.cols + c
			if c > 0 {
				for k := range rows {
					rows[k] += bg.fill(g.gap)
				}
			}
			_, cw := g.col(c)
			if i >= len(list) {
				// An empty place keeps the grid's columns.
				for k := range rows {
					rows[k] += bg.fill(cw)
				}
				continue
			}
			v := valueOf(s, list[i])
			st := tileState{cursor: i == cur, custom: v != list[i].def()}
			if applied != nil {
				st.changed = v != valueOf(applied, list[i])
			}
			tl := t.tileView(list[i], v, cw, st, bg.raised())
			for k := range rows {
				rows[k] += tl[k]
			}
		}
		for k := range rows {
			// What the columns leave over, at the right.
			rows[k] += bg.fill(w - lipgloss.Width(rows[k]))
		}
		out = append(out, rows...)
	}
	return out
}

// tileAt is which tile a move from cur lands on in a grid of n tiles in w
// cells: dx, dy are -1, 0 or 1.
func tileAt(cur, n, w, dx, dy int) int {
	g := gridFor(n, w)
	r, c := cur/g.cols, cur%g.cols
	switch {
	case dx != 0:
		c += dx
		// Off a row's end onto the next row's start, as reading goes.
		next := r*g.cols + c
		if next >= 0 && next < n {
			return next
		}
		return cur
	case dy != 0:
		next := (r+dy)*g.cols + c
		if next >= 0 && next < n {
			return next
		}
		// A row below that is short: its last tile.
		if dy > 0 && (r+1)*g.cols < n {
			return n - 1
		}
	}
	return cur
}

// surface is what a page stands on: the wizard's raised panel, or the
// terminal's own background where there is no room for the panel.
type surface struct {
	t  theme
	on bool // the panel's colour; false for the terminal's own
}

// raised is the colour of what stands on the surface, one level above it:
// tiles and the selected row.
func (b surface) raised() color.Color {
	if b.on {
		return b.t.tile
	}
	return b.t.selected
}

// fill is n cells of the surface.
func (b surface) fill(n int) string {
	if n <= 0 {
		return ""
	}
	if !b.on {
		return strings.Repeat(" ", n)
	}
	return highlight("", b.t.selected, n)
}

// sheet is a setting being changed, in the sheet docked to the right edge:
// which setting and which of its choices the arrows are on.
type sheet struct {
	set setting
	cur int
}

// sheetWidth is the sheet's width on a screen w cells wide.
func sheetWidth(w int) int { return min(42, max(33, w*2/5)) }

// view draws the sheet h rows high, all of it on the raised surface, whose
// edge is the sheet's only edge: the setting's name, what it does, and its
// choices, the one chosen with the brand's bar. Without colour there is no
// surface, and a rule down its left side is that edge instead.
func (sh sheet) view(t theme, w, h int, chosen string) []string {
	inner, edge := w, ""
	if t.plain {
		inner, edge = w-1, "│"
	}
	row := func(s string) string { return edge + highlight("  "+s, t.sheet, inner) }
	lines := []string{row(""), row(bold(t.ink).Render(sh.set.name))}
	for _, l := range wrap(sh.set.about, inner-4) {
		lines = append(lines, row(fg(t.muted).Render(l)))
	}
	lines = append(lines, row(""))
	for i, ch := range sh.set.choices {
		mark := "○ "
		words := fg(t.ink).Render(ch.words)
		if ch.value == chosen {
			// The value set now, filled.
			mark = "● "
		}
		switch {
		case i == sh.cur:
			lines = append(lines, row(fg(t.brand).Render("▌ "+mark)+bold(t.brand).Render(ch.words)))
		default:
			lines = append(lines, row("  "+fg(t.faint).Render(mark)+words))
		}
	}
	for len(lines) < h {
		lines = append(lines, row(""))
	}
	return lines[:h]
}
