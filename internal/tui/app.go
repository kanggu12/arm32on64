package tui

import (
	"errors"
	"fmt"
	"image/color"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// appPage is one packed app's page: its settings as tiles, changed in a
// sheet and applied together, and its report.
type appPage struct {
	opened int // which opening of a page this is, counted from 1
	serial string
	// dev is the device as last read: it is named also once it is gone.
	dev core.Device
	app core.InstalledApp
	// settings are what the tiles show: the app's, with the changes not
	// applied yet.
	settings core.Settings
	tile     int
	sheet    *sheet
	working  bool // Set or Report under way
	// applying are the settings on their way to the device.
	applying core.Settings
	report   string // the last report saved, this run
	at       int    // how far what is longer than the screen is scrolled
}

// appSettings are the settings an app's page offers: the Unity one for a
// Unity app, or, for one packed before its engine was kept, where it is
// set.
func appSettings(a core.InstalledApp) []setting {
	engine := a.Engine
	if v := a.Settings[core.KeyUnityFPS]; engine == "" && v != "" && v != "off" {
		engine = "unity"
	}
	return shownSettings(false, engine)
}

// same reports whether two pages are of the same app on the same device.
func (p appPage) same(q appPage) bool {
	return p.serial == q.serial && p.app.Package == q.app.Package
}

// nativeWords say why an app has no settings to change where the device runs
// its 32-bit code itself.
const nativeWords = "This device runs the app's 32-bit code itself, without the runtime, so there is nothing to set here."

// noSettings says why an app's settings are not there to see or change, and
// in what colour; "" for one that has them.
func (m model) noSettings(a core.InstalledApp) (string, color.Color) {
	switch {
	case a.Problem != "":
		return sentence(errors.New(a.Problem)) + " Its settings could not be read; a report collects what its log says.", m.th.cat[catFail]
	case a.Native:
		return nativeWords, m.th.muted
	}
	return "", nil
}

// packedBy says what packed an app: without a version where the app did
// not get to say it.
func packedBy(a core.InstalledApp) string {
	return strings.TrimSpace("Packed by arm32on64 " + a.RuntimeVersion)
}

// olderWords say that an app's runtime is an older version's, and what to do.
const olderWords = "An older runtime: f refreshes it"

// unreadWords say under a setting that the app's runtime does not read, such as vulkan before 0.7.0, what gives it one
// that does.
const unreadWords = "Its runtime does not read this yet: f refreshes it."

// openApp opens the selected app's page.
func (m model) openApp() (tea.Model, tea.Cmd) {
	d, _ := m.device()
	a := m.appsOn()[m.app]
	m.ap = appPage{opened: m.ap.opened + 1, serial: d.Serial, dev: d, app: a, settings: maps.Clone(a.Settings)}
	if m.ap.settings == nil {
		m.ap.settings = core.Settings{}
	}
	m.screen = scrApp
	return m, nil
}

// pending are the settings changed on the page and not applied yet.
func (p appPage) pending() core.Settings {
	out := core.Settings{}
	for _, c := range appSettings(p.app) {
		if v := valueOf(p.settings, c); v != valueOf(p.app.Settings, c) {
			// The default too is set as a value: no value would bring
			// back the one the app was packed with.
			out[c.key] = v
		}
	}
	return out
}

// unsent is how many changes nobody has asked to apply yet: pending without
// those on their way.
func (p appPage) unsent() int {
	n := 0
	for k, v := range p.pending() {
		if to, ok := p.applying[k]; !ok || to != v {
			n++
		}
	}
	return n
}

// appKey takes a key on an app's page.
func (m model) appKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := &m.ap
	if p.sheet != nil {
		return m.sheetKey(k, p.settings, func(m *model) *sheet { return m.ap.sheet }, func(m *model, v string) {
			m.ap.settings[m.ap.sheet.set.key] = v
			m.ap.sheet = m.ap.sheet.over
		}, func(m *model, sh *sheet) { m.ap.sheet = sh })
	}
	list := tilesFor(appSettings(p.app))
	g := m.appGrid()
	switch key := keyName(k); key {
	case "pgup", "pgdown":
		p.at = scrolled(key, p.at, len(m.appText()), m.bodyHeight())
		return m, nil
	case "up", "down", "left", "right":
		// The setting moved to is in sight from the top.
		p.at = 0
	}
	// Without settings to change, only the keys that are not about them.
	if why, _ := m.noSettings(p.app); why != "" && !slices.Contains([]string{"q", "?", "esc", "backspace", "r", "s", "f"}, keyName(k)) {
		return m, nil
	}
	switch keyName(k) {
	case "q":
		return m.quit()
	case "?":
		return m.help()
	case "esc", "backspace":
		if n := p.unsent(); n > 0 {
			m.dlg = &dialog{cat: catWarn, mark: "?", title: "Leave without applying?",
				text: []string{notApplied(n)},
				yes:  "Leave",
				ok:   func(m model) (model, tea.Cmd) { m.dlg, m.screen = nil, scrHome; return m, nil }}
			return m, nil
		}
		m.screen = scrHome
	case "up":
		p.tile = g.move(p.tile, len(list), 0, -1)
	case "down":
		p.tile = g.move(p.tile, len(list), 0, 1)
	case "left":
		p.tile = g.move(p.tile, len(list), -1, 0)
	case "right":
		p.tile = g.move(p.tile, len(list), 1, 0)
	case "enter", "space":
		p.sheet = sheetFor(list[min(p.tile, len(list)-1)], p.settings)
	case "u":
		p.settings = maps.Clone(p.app.Settings)
		if p.settings == nil {
			p.settings = core.Settings{}
		}
	case "a":
		if len(p.pending()) > 0 && !p.working {
			return m.apply()
		}
	case "r":
		if !p.working {
			return m.report()
		}
	case "s":
		return m.startApp(p.serial, p.app)
	case "c":
		if !p.working {
			return m.readControls()
		}
	case "f":
		if p.working {
			return m, nil
		}
		return m.askRefresh(p.dev, p.app, "", p.pending())
	}
	return m, nil
}

// notApplied says that n changes are lost unless they are applied.
func notApplied(n int) string {
	return plural(n, "setting is", "settings are") + " changed here and not on the device."
}

// apply sets the changed settings on the device.
func (m model) apply() (tea.Model, tea.Cmd) {
	p := &m.ap
	p.working = true
	ctx, svc := m.ctx, m.svc
	from, s := *p, p.pending()
	p.applying = s
	return m, func() tea.Msg {
		res, err := svc.Set(ctx, from.serial, from.app.Package, s)
		return setMsg{from: from, s: s, res: res, err: err}
	}
}

// gotSet says whether the settings were applied; the page then shows them
// as the app's own.
func (m model) gotSet(msg setMsg) (tea.Model, tea.Cmd) {
	p := &m.ap
	if p.opened == msg.from.opened {
		p.working, p.applying = false, nil
	}
	// The runtime in the app is from before one of them: with a new one, all of them go in.
	if old := (*core.RefreshError)(nil); errors.As(msg.err, &old) && m.screen == scrApp && p.opened == msg.from.opened && m.dlg == nil {
		return m.askRefresh(msg.from.dev, msg.from.app, sentence(errors.New(old.Why)), p.pending())
	}
	if msg.err != nil {
		return m.tell(errorBox("Could not apply the settings to "+msg.from.app.Label, msg.err)), nil
	}
	if p.same(msg.from) {
		applied, sources, shown := maps.Clone(p.app.Settings), maps.Clone(p.app.Sources), maps.Clone(p.settings)
		if applied == nil {
			applied = core.Settings{}
		}
		if sources == nil {
			sources = map[string]string{}
		}
		for k, v := range msg.s {
			// A page opened again in the meantime shows the value from
			// before: the new one, where it was not changed since.
			if shown[k] == p.app.Settings[k] {
				shown[k] = v
			}
			// Set on the device from now on, whatever it came from before.
			applied[k], sources[k] = v, core.SourceDevice
		}
		p.app.Settings, p.app.Sources, p.settings = applied, sources, shown
	}
	applied := "Applied " + plural(len(msg.s), "setting", "settings")
	if notes := msg.res.Notes(); len(notes) == 0 {
		m.toast = &toast{cat: catNative, text: applied + ", from the next start of " + msg.from.app.Label}
	} else {
		// What else that did, which other apps may notice too, has no room
		// on the status line.
		d := &dialog{cat: catNative, mark: "✓", title: applied + " to " + msg.from.app.Label, text: []string{"From the app's next start."}}
		for _, n := range notes {
			d.text = append(d.text, sentence(errors.New(n)))
		}
		m = m.tell(d)
	}
	m, cmd := m.reload()
	return m, cmd
}

// report saves the app's report in the folder the command ran in.
func (m model) report() (tea.Model, tea.Cmd) {
	p := &m.ap
	p.working = true
	ctx, svc := m.ctx, m.svc
	from, dir := *p, m.fs.start()
	return m, func() tea.Msg {
		path, err := svc.Report(ctx, from.serial, from.app.Package, dir)
		return reportMsg{from: from, path: path, err: err}
	}
}

// gotReport shows where the report was saved, in a box.
func (m model) gotReport(msg reportMsg) model {
	if m.ap.opened == msg.from.opened {
		m.ap.working = false
	}
	if msg.err != nil {
		return m.tell(errorBox("Could not save the report of "+msg.from.app.Label, msg.err))
	}
	if m.ap.same(msg.from) {
		m.ap.report = msg.path
	}
	d := &dialog{cat: catNative, mark: "✓", title: "Saved the report of " + msg.from.app.Label, path: m.tilde(msg.path)}
	if m.open != nil {
		open, dir := m.open, m.fs.paths().dir
		d.more = []dialogKey{{key: "o", words: "Open the folder", do: func(m model) (model, tea.Cmd) {
			m.dlg = nil
			return m, func() tea.Msg { return openedMsg{path: msg.path, err: open(dir(msg.path))} }
		}}}
	}
	return m.tell(d)
}

// appReady reports whether the open app's device can be reached now.
func (m model) appReady() bool {
	d, ok := m.deviceBySerial(m.ap.serial)
	return ok && ready(d)
}

// appTilesWidth is the width the page's tiles are laid out in.
func (m model) appTilesWidth() int {
	if m.width >= wide {
		return m.listWidth() - 4
	}
	return m.width - 4
}

// appGrid is how the page lays its settings out: as tiles where those leave
// room for what the chosen one does and for what the app is, and a status
// line, which may come any time; else as a list.
func (m model) appGrid() tileGrid {
	list, w := tilesFor(appSettings(m.ap.app)), m.appTilesWidth()
	g := gridFor(len(list), w, false)
	// The title and the words under the settings, blank rows between.
	need := 2 + g.height(len(list)) + 1 + aboutRows(list, w) + 2
	if m.width < wide {
		need += 2
	}
	return gridFor(len(list), w, need > m.height-6)
}

// appKeys are an app's page's keys, for the bar: the sheet's own while one
// is open.
func (m model) appKeys() [][2]string {
	p := m.ap
	if p.sheet != nil {
		return p.sheet.keys()
	}
	keys := [][2]string{{"⏎", "Change"}}
	why, _ := m.noSettings(p.app)
	if why != "" {
		keys = nil
	}
	if len(p.pending()) > 0 {
		keys = append(keys, [2]string{"a", "Apply"}, [2]string{"u", "Undo changes"})
	}
	if p.app.Refreshable() {
		keys = append(keys, [2]string{"f", "Refresh"})
	}
	keys = append(keys, [2]string{"r", "Report"}, [2]string{"s", "Start"})
	if why == "" {
		keys = append(keys, [2]string{"c", "Controller"})
	}
	if why == "" {
		keys = append(keys, [2]string{"←→↑↓", "Choose"})
	}
	return append(keys, [2]string{"esc", "Back"}, [2]string{"?", "Help"})
}

// appView is an app's page: its settings as tiles on the left, what it is
// on the right; on a narrow screen, what it is in two lines over the tiles.
func (m model) appView() string {
	t := m.th
	p := m.ap
	d, dot := p.dev, t.dot(catNeeds)
	if !m.appReady() {
		dot = t.dot(catOff)
	}
	head := m.header(p.app.Label, dot+" "+fg(t.muted).Render(m.nameOf(d)))
	body, _ := m.appBody()
	keys := m.appKeys()
	screen := m.page(head, body, m.keyBar(keys))
	if sh := p.sheet; sh != nil {
		// From under the header's rule, the status line under it too: the
		// sheet is what the keys work on. The blank row over them stays.
		screen = m.docked(screen, 2, sh.view(t, sheetWidth(m.width), m.height-4, p.settings, &p.app))
	}
	return screen
}

// appSettingsPart is the page's own part: the settings, what the chosen one
// does under them, and where a click selects each, counted from its first
// line and cell.
func (m model) appSettingsPart() ([]string, []hit) {
	t, p := m.th, m.ap
	w, list := m.appTilesWidth(), tilesFor(appSettings(p.app))
	title := bold(t.ink).Render("Settings")
	if n := len(p.pending()); n > 0 {
		title += "  " + fg(t.brand).Render(plural(n, "change", "changes")+" to apply")
	}
	if why, ink := m.noSettings(p.app); why != "" {
		lines := []string{title, ""}
		for _, l := range wrap(why, w) {
			lines = append(lines, fg(ink).Render(l))
		}
		return lines, nil
	}
	g := m.appGrid()
	lines := []string{title}
	if !g.list {
		lines = append(lines, "")
	}
	hits := g.hits(len(list))
	for i := range hits {
		hits[i].y += len(lines)
	}
	lines = append(append(lines, t.tiles(g, list, p.settings, p.app.Settings, p.tile, surface{t: t})...), "")
	c := list[min(p.tile, len(list)-1)]
	about := c.about
	// Where the app is given Vulkan, what works on OpenGL ES alone says so.
	if vulkanGiven(p.settings, p.app.Vulkan) && c.onlyOpenGL() {
		about += " " + openGLWords
	}
	// A setting its runtime does not read asks for a refresh, which gives it one that does.
	if slices.ContainsFunc(c.each(), func(s setting) bool { return slices.Contains(p.app.Unread, s.key) }) {
		about += " " + unreadWords
	}
	for _, l := range wrap(about, w) {
		lines = append(lines, fg(t.muted).Render(l))
	}
	// Of a tile that stands for several, its list says which of them are not
	// the default; one line here is for one value.
	if c.parts == nil {
		if from := t.sourceLines(c, p.app, valueOf(p.settings, c), w); len(from) > 0 {
			lines = append(append(lines, ""), from...)
		}
	}
	return lines, hits
}

// appAbout is what the page says beside the settings: what the app is,
// where, and its last report, in w cells. On a narrow screen that is a line
// over the settings and two under them.
func (m model) appAbout(w int) (over, under []string) {
	t, p := m.th, m.ap
	d := p.dev
	state := [2]string{"Android", fmt.Sprintf("%s %s SDK %d", clean(d.Android), sep(), d.SDK)}
	if !m.appReady() {
		state = [2]string{"State", "Not connected"}
		if _, there := m.deviceBySerial(p.serial); there {
			state[1] = "Not ready"
		}
	}
	if m.width < wide {
		parts := []string{p.app.Package, p.app.VersionName}
		if e := engineWords(p.app.Engine); e != "" {
			parts = append(parts, e)
		}
		parts = append(parts, "p"+packedBy(p.app)[1:])
		about := "Android " + clean(d.Android)
		if state[0] == "State" {
			about = state[1]
		}
		joint := " " + sep() + " "
		over = []string{fg(t.muted).Render(fitPieces(strings.Join(parts, joint), w))}
		if p.app.Outdated {
			over = append(over, fg(t.cat[catWarn]).Render(trunc(olderWords, w)))
		}
		return append(over, ""),
			append([]string{""}, m.facts(w, append([][2]string{{"Device", strings.Join([]string{deviceName(d), about, d.Serial}, joint)}},
				m.controllerFact()...)...)...)
	}
	report := fg(t.ink).Render(middle(m.reportWords(), w))
	if p.report == "" {
		report = fg(t.faint).Render(m.reportWords())
	}
	over = []string{bold(t.ink).Render(trunc(p.app.Label, w)), bold(t.brand).Render(trunc(packedBy(p.app), w))}
	if p.app.Outdated {
		over = append(over, fg(t.cat[catWarn]).Render(trunc(olderWords, w)))
	}
	sections := [][]string{
		append([]string{bold(t.ink).Render("App")}, m.facts(w, appFacts(p.app)...)...),
		append([]string{bold(t.ink).Render("Device")}, m.facts(w, [2]string{"Model", deviceName(d)}, state, [2]string{"Serial", d.Serial})...),
	}
	// Where the runtime reads it: the places of the controller's mapping, which c shows.
	if why, _ := m.noSettings(p.app); why == "" {
		ink := t.ink
		if p.app.Controls == 0 {
			ink = t.faint
		}
		sections = append(sections, []string{bold(t.ink).Render("Controller"), fg(ink).Render(trunc(controlsWords(p.app), w))})
	}
	for _, s := range append(sections, []string{bold(t.ink).Render("Report"), report}) {
		over = append(append(over, ""), s...)
	}
	return over, nil
}

// appText is the part of the page that scrolls where it is longer than the
// screen: the whole of it on a narrow one, what is beside the settings on a
// wide one.
func (m model) appText() []string {
	if m.width >= wide {
		out, _ := m.appAbout(m.width - m.listWidth() - 1 - 4)
		return out
	}
	over, under := m.appAbout(m.width - 4)
	set, _ := m.appSettingsPart()
	return append(append(over, set...), under...)
}

// appBody is the page's body, and where its tiles are on the screen.
func (m model) appBody() ([]string, []hit) {
	h := m.bodyHeight()
	set, hits := m.appSettingsPart()
	text := m.th.part(m.appText(), m.ap.at, h, true)
	// Under the header and its rule, in the page's margin.
	top := 2
	if m.width < wide {
		over, _ := m.appAbout(m.width - 4)
		top += len(over) - min(m.ap.at, farthest(len(m.appText()), h))
	}
	var seen []hit
	for _, at := range hits {
		at.y, at.x0, at.x1 = at.y+top, at.x0+2, at.x1+2
		if at.y >= 2 && at.y < 2+h {
			seen = append(seen, at)
		}
	}
	out := make([]string, h)
	if m.width < wide {
		for i := range min(h, len(text)) {
			out[i] = "  " + text[i]
		}
		return out, seen
	}
	lw := m.listWidth()
	for i := range out {
		l, r := "", ""
		if i < len(set) {
			l = "  " + set[i]
		}
		if i < len(text) {
			r = "  " + text[i]
		}
		out[i] = fit(l, lw) + m.paneRule() + fit(r, m.width-lw-1)
	}
	return out, seen
}

// controllerFact is the line of a narrow page on the controller's mapping, then the report's, where the runtime runs the
// app; the report's alone where it does not.
func (m model) controllerFact() [][2]string {
	report := [2]string{"Report", m.reportWords()}
	if why, _ := m.noSettings(m.ap.app); why != "" {
		return [][2]string{report}
	}
	return [][2]string{{"Controller", controlsWords(m.ap.app)}, report}
}

// reportWords is the last report saved this run, or that there is none.
func (m model) reportWords() string {
	if m.ap.report == "" {
		return "None saved yet"
	}
	return m.tilde(m.ap.report)
}

// appHits are the tiles a click selects.
func (m model) appHits() []hit {
	if m.ap.sheet != nil {
		return nil
	}
	_, hits := m.appBody()
	return hits
}

// appFacts are what an installed app is: its package, its version and,
// where it was kept when it was packed, its engine.
func appFacts(a core.InstalledApp) [][2]string {
	facts := [][2]string{{"Package", a.Package}, {"Version", a.VersionName}}
	if e := engineWords(a.Engine); e != "" {
		facts = append(facts, [2]string{"Engine", e})
	}
	return facts
}
