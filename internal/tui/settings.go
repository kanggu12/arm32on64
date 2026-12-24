package tui

import (
	"image/color"
	"slices"
	"strconv"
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
	about   string   // what it does, in a line under the settings
	more    string   // what else its choices mean, in the sheet after that
	choices []choice // the values offered
	// same are values core takes that mean what an offered one does,
	// shown with its words: "off" is "0" for the frame rate.
	same map[string]string
	// unity is a setting only Unity games read: offered for those alone.
	unity bool
	// group names the settings that share a tile (tileGroups); "" for one with
	// a tile of its own.
	group string
	// parts are the settings behind a tile that stands for several: it has
	// no key of its own, and its sheet lists them.
	parts []setting
}

// The groups of settings that share a tile.
const (
	groupPacing  = "Frame pacing"
	groupPicture = "Picture"
	groupCPU     = "CPU accuracy"
)

// tileGroups are the tiles that stand for several settings, by name: what they
// do, and what one says with all of them at their defaults; "" for one that
// says its first setting's value always.
var tileGroups = map[string]struct{ about, plain string }{
	groupPacing:  {about: "Times each frame to the display, and to your touches."},
	groupPicture: {about: "Its size, sharpness, edges and colors.", plain: "As the app draws"},
	groupCPU:     {about: "Shortcuts, and translated code kept for the next start."},
}

// onOff is the two choices of a switch.
var onOff = []choice{{"on", "On"}, {"off", "Off"}}

// percents are the choices of a percentage.
func percents(values ...string) []choice {
	var out []choice
	for _, v := range values {
		out = append(out, choice{v, v + " %"})
	}
	return out
}

// catalogue is every setting, in the order the tiles show them: those that
// change how the app runs, then those that only record.
var catalogue = []setting{
	{key: core.KeyFrameRate, name: "Frame rate", about: "How often the app may draw a frame.",
		more:    "Automatic is 60 fps, or the display's own rate in a Unity game set to match it.",
		choices: []choice{{"auto", "Automatic"}, {"30", "30 fps"}, {"60", "60 fps"}, {"90", "90 fps"}, {"120", "120 fps"}, {"0", "As the app sets"}},
		same:    map[string]string{"off": "0"}},
	{key: core.KeyPacing, name: "Frame pacing", about: "Times each frame to the display, so motion stays even.", group: groupPacing, choices: onOff},
	{key: core.KeyLatency, name: "Latency", about: "How soon a touch shows on the screen.", more: "Low starts each frame as late as it can. It takes frame pacing.", group: groupPacing,
		choices: []choice{{"normal", "Normal"}, {"low", "Low"}}},
	{key: core.KeyUnityFPS, name: "Unity frame rate", about: "Raises the frame rate a Unity game caps itself at.", unity: true,
		choices: []choice{{"off", "As the game sets"}, {"auto", "Match the display"}, {"60", "60 fps"}, {"120", "120 fps"}}},
	{key: core.KeyScale, name: "Render scale", about: "How large the app draws, against the screen.", more: "Automatic lowers it where the GPU is late.", group: groupPicture,
		choices: append([]choice{{"auto", "Automatic"}}, percents("50", "67", "75", "85", "100", "150", "200")...)},
	{key: core.KeyUpscale, name: "Upscaling", about: "What enlarges a picture drawn under 100 %.", more: "FSR and NIS keep its edges sharp.", group: groupPicture,
		choices: []choice{{"fsr", "FSR"}, {"nis", "NIS"}, {"linear", "Linear"}}},
	{key: core.KeySharpness, name: "Sharpness", about: "How much FSR and NIS sharpen what they enlarge.", group: groupPicture, choices: percents("0", "25", "50", "75", "100")},
	{key: core.KeyAntialias, name: "Anti-aliasing", about: "Smooths the stairs on slanted edges.", more: "SMAA keeps text sharper and takes longer.", group: groupPicture,
		choices: []choice{{"off", "Off"}, {"fxaa", "FXAA"}, {"smaa", "SMAA"}}},
	{key: core.KeyBrightness, name: "Brightness", about: "Makes the picture brighter or darker.", group: groupPicture, choices: percents("50", "75", "90", "100", "110", "125", "150")},
	{key: core.KeyContrast, name: "Contrast", about: "Sets light and dark further apart, or closer.", group: groupPicture, choices: percents("50", "75", "90", "100", "110", "125", "150")},
	{key: core.KeySaturation, name: "Saturation", about: "Makes the colors stronger or paler.", more: "0 % is gray.", group: groupPicture,
		choices: percents("0", "50", "75", "100", "125", "150", "200")},
	{key: core.KeyAccuracy, name: "CPU accuracy", about: "Fast takes shortcuts almost every app is fine with.", more: "Exact takes none.", group: groupCPU,
		choices: []choice{{"fast", "Fast"}, {"exact", "Exact"}}},
	{key: core.KeyCodeCache, name: "Code cache", about: "Keeps the app's translated code for its next start.", more: "The next start is then sooner.", group: groupCPU,
		choices: onOff},
	{key: core.KeyHUD, name: "Performance HUD", about: "Frame rate and frame times drawn over the app.", choices: onOff},
	{key: core.KeyStats, name: "Statistics", about: "Logs performance every five seconds, kept for a report.", choices: onOff},
	{key: core.KeyTrace, name: "Trace log", about: "Logs signals, loads and calls, kept for a report.", choices: onOff},
	{key: core.KeyVulkan, name: "Vulkan", about: "Gives the app's 32-bit code the phone's Vulkan.",
		more:    "Automatic gives it to an app that cannot start without it. Frame pacing, the picture and the HUD work on OpenGL ES alone.",
		choices: []choice{{"auto", "Automatic"}, {"on", "On"}, {"off", "Off"}}},
	{key: core.KeyRaiseTarget, name: "Target SDK", about: "Raises a target below 24, which newer Android refuses.",
		choices: []choice{{"on", "At least 24"}, {"off", "Keep as it is"}}},
}

// openGLOnly are the settings that work while the app draws with OpenGL ES
// alone: the runtime does them at its frames there, and not with Vulkan.
var openGLOnly = []string{core.KeyFrameRate, core.KeyPacing, core.KeyLatency, core.KeyScale, core.KeyUpscale, core.KeySharpness,
	core.KeyAntialias, core.KeyBrightness, core.KeyContrast, core.KeySaturation, core.KeyHUD}

// openGLWords say so under such a setting, where the app is given Vulkan.
const openGLWords = "It works on OpenGL ES alone, not while the app draws with Vulkan."

// onlyOpenGL reports whether a tile's settings all work on OpenGL ES alone.
func (c setting) onlyOpenGL() bool {
	return !slices.ContainsFunc(c.each(), func(p setting) bool { return !slices.Contains(openGLOnly, p.key) })
}

// vulkanGiven reports whether the runtime gives an app with these settings
// Vulkan: with vulkan on, or at auto where packing found that the app needs
// it (core.InstalledApp.Vulkan).
func vulkanGiven(s core.Settings, needs string) bool {
	v := valueOf(s, setting{key: core.KeyVulkan})
	return v == "on" || v != "off" && needs != ""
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

// tilesFor are the settings as the tiles show them: those of a group
// behind one, at the place of the first of them.
func tilesFor(list []setting) []setting {
	var out []setting
	for _, c := range list {
		at := slices.IndexFunc(out, func(o setting) bool { return o.parts != nil && o.name == c.group })
		switch {
		case c.group == "":
			out = append(out, c)
		case at < 0:
			out = append(out, setting{name: c.group, about: tileGroups[c.group].about, parts: []setting{c}})
		default:
			out[at].parts = append(out[at].parts, c)
		}
	}
	return out
}

// each are the settings a tile stands for: its parts, or itself.
func (c setting) each() []setting {
	if c.parts != nil {
		return c.parts
	}
	return []setting{c}
}

// custom reports whether a tile has a value in s that is not the default.
func (c setting) custom(s core.Settings) bool {
	return slices.ContainsFunc(c.each(), func(p setting) bool { return valueOf(s, p) != p.def() })
}

// differs reports whether a tile has a value in s that it has not in other.
func (c setting) differs(s, other core.Settings) bool {
	return slices.ContainsFunc(c.each(), func(p setting) bool { return valueOf(s, p) != valueOf(other, p) })
}

// words is what a tile says of its settings in s: the value, or of several
// those that are not the default, after the first where the group always says
// that.
func (c setting) words(s core.Settings) string {
	if c.parts == nil {
		return c.valueWords(valueOf(s, c))
	}
	var out []string
	parts, plain := c.parts, tileGroups[c.name].plain
	if plain == "" {
		out, parts = append(out, parts[0].words(s)), parts[1:]
	}
	for _, p := range parts {
		if p.key == core.KeyLatency && s[core.KeyPacing] == "off" {
			// It is a part of the pacing, and does nothing without it.
			continue
		}
		if b := brief(p, valueOf(s, p)); b != "" {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return plain
	}
	return strings.Join(out, ", ")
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
	// A rate is a number of frames a second, any other number a percentage.
	if info, _ := core.Setting(c.key); strings.Trim(v, "0123456789") == "" {
		if info.Rate {
			return v + " fps"
		}
		if info.Max > 0 {
			return v + " %"
		}
	}
	// One set from outside may hold anything.
	return clean(v)
}

// having is the setting with a value among its choices that the screen does
// not offer, such as a rate the command line set, so that the sheet shows it
// and opens on it: a number between the ones beside it, anything else last.
func (c setting) having(v string) setting {
	if slices.ContainsFunc(c.choices, func(ch choice) bool { return ch.value == v }) {
		return c
	}
	at := len(c.choices)
	if n, err := strconv.Atoi(v); err == nil {
		// After the last smaller one. The rate's 0 is a word, not a number.
		at = 0
		for i, ch := range c.choices {
			if k, err := strconv.Atoi(ch.value); err != nil && i == at || err == nil && k < n && ch.words != c.valueWords("0") {
				at = i + 1
			}
		}
	}
	c.choices = slices.Insert(slices.Clone(c.choices), at, choice{v, c.valueWords(v)})
	return c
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

// tileGrid lays settings out in w cells: as tiles, as many columns as fit
// tiles of 22 cells or more, three at most, two cells between them; or,
// where the screen is too short for those, as a list, a row a setting.
type tileGrid struct {
	cols, w int // columns, and the narrowest tile's width
	gap     int // cells between two tiles
	extra   int // the first extra columns are a cell wider, to fill w
	list    bool
}

// gridFor is the grid for n settings in w cells.
func gridFor(n, w int, list bool) tileGrid {
	if list {
		return tileGrid{cols: 1, w: w, list: true}
	}
	const least, gap = 22, 2
	cols := max(1, min(3, (w+gap)/(least+gap)))
	cols = min(cols, max(1, n))
	tw := (w - gap*(cols-1)) / cols
	return tileGrid{cols: cols, w: tw, gap: gap, extra: w - gap*(cols-1) - tw*cols}
}

// tileRows are a setting's rows: its name and its value on one, or each on
// its own.
func (g tileGrid) tileRows() int {
	if g.list {
		return 1
	}
	return 2
}

// top is the row setting i starts at: tiles have a blank row between them.
func (g tileGrid) top(i int) int {
	if g.list {
		return i
	}
	return i / g.cols * 3
}

// height is how many rows n settings take.
func (g tileGrid) height(n int) int {
	if n == 0 {
		return 0
	}
	return g.top(n-1) + g.tileRows()
}

// hits are the cells a click selects the settings by, counted from the
// grid's first.
func (g tileGrid) hits(n int) []hit {
	var out []hit
	for i := range n {
		x, w := g.col(i % g.cols)
		for k := range g.tileRows() {
			out = append(out, hit{y: g.top(i) + k, x0: x, x1: x + w, kind: "tile", i: i})
		}
	}
	return out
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

// propertyWords say how long a property goes over what the app has itself.
const propertyWords = ", until the device restarts or it is changed here"

// source is where a tile's value comes from in an app: of a tile of several,
// where those that are not the default come from, and none when they come
// from different places.
func (c setting) source(a core.InstalledApp) string {
	from, seen := "", false
	for _, p := range c.each() {
		if valueOf(a.Settings, p) == p.def() {
			continue
		}
		// Two places are no one place to name.
		src := a.Sources[p.key]
		if seen && src != from {
			return ""
		}
		from, seen = src, true
	}
	return from
}

// sourceLines say, under the settings, where the chosen one's value comes
// from; none for the default, which comes from nowhere, and for one changed
// here and not applied yet.
func (t theme) sourceLines(c setting, a core.InstalledApp, shown string, w int) []string {
	v, from := valueOf(a.Settings, c), a.Sources[c.key]
	// A property holds the default too: it keeps what is set here out.
	if v != shown || sourceWords[from] == "" || (v == c.def() && from != core.SourceProperty) {
		return nil
	}
	value, say := c.valueWords(v), ", "+sourceWords[from]
	if from == core.SourceProperty {
		say += propertyWords
	}
	out := wrap(value+say, w)
	for i, l := range out {
		// The value in ink, the rest quieter.
		if rest, ok := strings.CutPrefix(l, value); i == 0 && ok {
			out[i] = fg(t.ink).Render(value) + fg(t.muted).Render(rest)
		} else {
			out[i] = fg(t.muted).Render(l)
		}
	}
	return out
}

// value is what a tile says of its settings (words), in at most w cells: one waiting to be applied
// in the brand's colour, with a dot; one that is not the default with a
// quiet dot, so changed settings stand out from a distance.
func (t theme) value(words string, w int, st tileState) string {
	ink, tail := t.ink, ""
	switch {
	case st.changed && t.plain:
		// No colour to tell a waiting value by: a star does.
		tail = "*"
	case st.changed:
		ink, tail = t.brand, fg(t.brand).Render("•")
	case st.custom:
		tail = fg(t.muted).Render("•")
	}
	val := bold(ink).Render(words)
	if tail == "" {
		return trunc(val, w)
	}
	// The dot one space after the value, in every one alike.
	return trunc(val, w-2) + " " + tail
}

// tileView draws one setting in w cells on the raised surface: its name,
// then its value under it. The one under the cursor has the brand's bar on
// its left.
func (t theme) tileView(name, words string, w int, st tileState, bg color.Color) []string {
	bar := " "
	if st.cursor {
		bar = fg(t.brand).Render("▌")
	}
	// One cell of padding after the bar and before the tile's right edge.
	inner := w - 3
	return []string{highlight(bar+" "+fit(fg(t.muted).Render(name), inner)+" ", bg, w),
		highlight(bar+" "+fit(t.value(words, inner, st), inner)+" ", bg, w)}
}

// rowView draws one setting as a list's row in w cells: its name in nameW, its
// value beside it in a column of their own; the one under the cursor raised.
func (t theme) rowView(name, words string, nameW, w int, st tileState, bg color.Color) string {
	row := fg(t.muted).Render(padCells(name, nameW)) + "  " + t.value(words, w-2-nameW-2-1, st)
	if !st.cursor {
		return fit("  "+row, w)
	}
	return highlight(fg(t.brand).Render("▌")+" "+row, bg, w)
}

// tiles draws the settings in their grid, cur the one under the cursor (-1
// for none). applied is what the app has now, s what is shown.
func (t theme) tiles(g tileGrid, list []setting, s, applied core.Settings, cur int, bg surface) []string {
	state := func(i int) tileState {
		return tileState{cursor: i == cur, custom: list[i].custom(s), changed: applied != nil && list[i].differs(s, applied)}
	}
	var out []string
	if g.list {
		for i, c := range list {
			out = append(out, t.rowView(c.name, c.words(s), nameWidth(catalogue), g.w, state(i), bg.raised()))
		}
		return out
	}
	for r := 0; r*g.cols < len(list); r++ {
		if r > 0 {
			out = append(out, "")
		}
		rows := []string{"", ""}
		for i := r * g.cols; i < min(len(list), (r+1)*g.cols); i++ {
			_, cw := g.col(i % g.cols)
			for k, l := range t.tileView(list[i].name, list[i].words(s), cw, state(i), bg.raised()) {
				if i > r*g.cols {
					rows[k] += strings.Repeat(" ", g.gap)
				}
				rows[k] += l
			}
		}
		out = append(out, rows...)
	}
	return out
}

// nameWidth is the cells the longest name of these settings takes.
func nameWidth(list []setting) int {
	n := 0
	for _, c := range list {
		n = max(n, lipgloss.Width(c.name))
	}
	return n
}

// move is which of n settings the arrows land on from cur: dx, dy are -1,
// 0 or 1.
func (g tileGrid) move(cur, n, dx, dy int) int {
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
		// A row below that is short: its last one.
		if dy > 0 && (r+1)*g.cols < n {
			return n - 1
		}
	}
	return cur
}

// aboutRows are the most rows any setting's words take in w cells, so that
// what stands under them stays in place as the cursor moves.
func aboutRows(list []setting, w int) int {
	n := 0
	for _, c := range list {
		n = max(n, len(wrap(c.about, w)))
	}
	return n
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

// sheet is a setting being changed, in the sheet docked to the right edge:
// which setting and which of its choices the arrows are on. For a tile that
// stands for several, the sheet lists those, and the one chosen there has its
// choices in a sheet over it.
type sheet struct {
	set  setting
	cur  int
	over *sheet // the list this setting was chosen in, where closing leads
}

// sheetFor opens a tile's sheet, on the value it has in s.
func sheetFor(c setting, s core.Settings) *sheet {
	if c.parts != nil {
		return &sheet{set: c}
	}
	c = c.having(valueOf(s, c))
	return &sheet{set: c, cur: c.index(valueOf(s, c))}
}

// rows is how many rows the arrows have to move along.
func (sh sheet) rows() int {
	if sh.set.parts != nil {
		return len(sh.set.parts)
	}
	return len(sh.set.choices)
}

// keys are the sheet's keys, for the bar.
func (sh sheet) keys() [][2]string {
	do, out := "Set", "Close"
	if sh.set.parts != nil {
		do = "Change"
	}
	if sh.over != nil {
		out = "Back"
	}
	return [][2]string{{"↑↓", "Choose"}, {"⏎", do}, {"esc", out}}
}

// sheetWidth is the sheet's width on a screen w cells wide.
func sheetWidth(w int) int { return min(42, max(33, w*2/5)) }

// view draws the sheet h rows high, all of it on the raised surface, whose
// edge is the sheet's only edge: the setting's name and key, what it does,
// and its choices, the one it has in s with the brand's bar, or the settings it
// lists with their values there, those that the app has otherwise marked; app
// is nil where the app is yet to be packed.
// Without colour there is no surface, and a rule down its left side is that edge
// instead.
func (sh sheet) view(t theme, w, h int, s core.Settings, app *core.InstalledApp) []string {
	inner, edge := w, ""
	if t.plain {
		inner, edge = w-1, "│"
	}
	row := func(s string) string { return edge + highlight("  "+s, t.sheet, inner) }
	// The key is what `arm32on64 set` takes, quiet for whoever came to change
	// the setting here.
	lines := []string{row(""), row(bold(t.ink).Render(sh.set.name) + "  " + fg(t.muted).Render(sh.set.key))}
	for _, l := range wrap(strings.TrimSpace(sh.set.about+" "+sh.set.more), inner-4) {
		lines = append(lines, row(fg(t.muted).Render(l)))
	}
	lines = append(lines, row(""))
	for i, p := range sh.set.parts {
		st := tileState{cursor: i == sh.cur, custom: p.custom(s), changed: app != nil && p.differs(s, app.Settings)}
		bar, name := "  ", fg(t.muted)
		if st.cursor {
			bar, name = fg(t.brand).Render("▌ "), bold(t.brand)
		}
		nameW := nameWidth(sh.set.parts)
		lines = append(lines, row(bar+name.Render(padCells(p.name, nameW))+"  "+t.value(p.words(s), inner-4-2-nameW-2, st)))
	}
	chosen := valueOf(s, sh.set)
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
	// Where the value comes from, which the page says only of a setting with a
	// tile of its own; where there is room.
	if app != nil && sh.over != nil {
		if from := t.sourceLines(sh.set, *app, chosen, inner-4); len(from) > 0 && len(lines)+1+len(from) <= h {
			lines = append(lines, row(""))
			for _, l := range from {
				lines = append(lines, row(l))
			}
		}
	}
	for len(lines) < h {
		lines = append(lines, row(""))
	}
	return lines[:h]
}
