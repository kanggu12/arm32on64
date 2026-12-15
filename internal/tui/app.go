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

// packedWith says what packed an app: without a version where the app did
// not get to say it.
func packedWith(a core.InstalledApp) string {
	return strings.TrimSpace("Packed with arm32on64 " + a.RuntimeVersion)
}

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
			// The default is set as no value, so the app follows the
			// runtime's default from then on.
			if v == c.def() {
				v = ""
			}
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
			m.ap.sheet = nil
		}, func(m *model) { m.ap.sheet = nil })
	}
	list := appSettings(p.app)
	g := m.appGrid()
	// Without settings to change, only the keys that are not about them.
	if why, _ := m.noSettings(p.app); why != "" && !slices.Contains([]string{"q", "?", "esc", "backspace", "r", "s"}, keyName(k)) {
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
		c := list[min(p.tile, len(list)-1)]
		p.sheet = &sheet{set: c, cur: c.index(valueOf(p.settings, c))}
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
		_, err := svc.Set(ctx, from.serial, from.app.Package, s)
		return setMsg{from: from, s: s, err: err}
	}
}

// gotSet says whether the settings were applied; the page then shows them
// as the app's own.
func (m model) gotSet(msg setMsg) (tea.Model, tea.Cmd) {
	p := &m.ap
	if p.opened == msg.from.opened {
		p.working, p.applying = false, nil
	}
	if msg.err != nil {
		return m.tell(errorBox("Could not apply the settings to "+msg.from.app.Label, msg.err)), nil
	}
	if p.same(msg.from) {
		applied, shown := maps.Clone(p.app.Settings), maps.Clone(p.settings)
		if applied == nil {
			applied = core.Settings{}
		}
		for k, v := range msg.s {
			// A page opened again in the meantime shows the value from
			// before: the new one, where it was not changed since.
			if shown[k] == p.app.Settings[k] {
				shown[k] = v
			}
			if v == "" {
				delete(applied, k)
			} else {
				applied[k] = v
			}
		}
		p.app.Settings, p.settings = applied, shown
	}
	m.toast = &toast{cat: catNative, text: fmt.Sprintf("Applied %s, from the next start of %s", plural(len(msg.s), "setting", "settings"), msg.from.app.Label)}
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
	list, w := appSettings(m.ap.app), m.appTilesWidth()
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
		return [][2]string{{"↑↓", "Choose"}, {"⏎", "Set"}, {"esc", "Close"}}
	}
	keys := [][2]string{{"⏎", "Change"}}
	why, _ := m.noSettings(p.app)
	if why != "" {
		keys = nil
	}
	if len(p.pending()) > 0 {
		keys = append(keys, [2]string{"a", "Apply"}, [2]string{"u", "Undo changes"})
	}
	keys = append(keys, [2]string{"r", "Report"}, [2]string{"s", "Start"})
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
		screen = m.docked(screen, 2, sh.view(t, sheetWidth(m.width), m.height-4, valueOf(p.settings, sh.set)))
	}
	return screen
}

// appBody is the page's body, and where its tiles are.
func (m model) appBody() ([]string, []hit) {
	t := m.th
	p := m.ap
	h := m.bodyHeight()
	g := m.appGrid()
	tw := m.appTilesWidth()
	list := appSettings(p.app)
	n := len(p.pending())
	title := bold(t.ink).Render("Settings")
	if n > 0 {
		title += "  " + fg(t.brand).Render(plural(n, "change", "changes")+" to apply")
	}
	left := []string{title}
	if !g.list {
		left = append(left, "")
	}
	// What the chosen setting does, under the tiles.
	var words []string
	top := len(left)
	if why, ink := m.noSettings(p.app); why != "" {
		list = nil
		for _, l := range wrap(why, tw) {
			left = append(left, fg(ink).Render(l))
		}
	} else {
		left = append(left, t.tiles(g, list, p.settings, p.app.Settings, p.tile, surface{t: t})...)
		c := list[min(p.tile, len(list)-1)]
		words = append(words, "")
		for _, l := range wrap(c.about, tw) {
			words = append(words, fg(t.muted).Render(l))
		}
		if from := t.sourceLines(c, p.app, valueOf(p.settings, c), tw); len(from) > 0 {
			words = append(append(words, ""), from...)
		}
		left = append(left, words...)
	}
	hits := g.hits(len(list))
	for i := range hits {
		hits[i].y += 2 + top
		hits[i].x0 += 2
		hits[i].x1 += 2
	}
	d := p.dev
	about := "Android " + clean(d.Android)
	if !m.appReady() {
		about = "Not connected"
		if _, there := m.deviceBySerial(p.serial); there {
			about = "Not ready"
		}
	}
	if m.width < wide {
		// Narrow: what the app is, in a line over the tiles.
		parts := []string{p.app.Package, p.app.VersionName}
		if e := engineWords(p.app.Engine); e != "" {
			parts = append(parts, e)
		}
		parts = append(parts, "p"+packedWith(p.app)[1:])
		what := fg(t.muted).Render(fitPieces(strings.Join(parts, " "+sep()+" "), m.width-4))
		out := []string{"  " + what, ""}
		// On a short screen that line gives way to the last row of tiles.
		if tiles := len(left) - len(words); len(out)+tiles > h {
			out = nil
		}
		for i := range hits {
			hits[i].y += len(out)
		}
		for _, l := range left {
			out = append(out, "  "+l)
		}
		out = cutLines(out, h, m.width-2)
		// Where it is and its report, where there is room under the tiles.
		facts := m.facts(m.width-4, [2]string{"Device", strings.Join([]string{deviceName(d), about, d.Serial}, " "+sep()+" ")},
			[2]string{"Report", m.reportWords()})
		if len(out)+1+len(facts) <= h {
			out = append(out, "")
			for _, l := range facts {
				out = append(out, "  "+l)
			}
		}
		return out, hits
	}
	lw := m.listWidth()
	rw := m.width - lw - 1
	state := [2]string{"Android", fmt.Sprintf("%s %s SDK %d", d.Android, sep(), d.SDK)}
	if !m.appReady() {
		state = [2]string{"State", about}
	}
	right := [][]string{
		{bold(t.ink).Render(trunc(p.app.Label, rw-4)), bold(t.brand).Render(trunc(packedWith(p.app), rw-4))},
		append([]string{bold(t.ink).Render("App")}, m.facts(rw-4, appFacts(p.app)...)...),
		append([]string{bold(t.ink).Render("Device")}, m.facts(rw-4, [2]string{"Model", deviceName(d)}, state, [2]string{"Serial", d.Serial})...),
	}
	rep := []string{bold(t.ink).Render("Report"), fg(t.ink).Render(middle(m.reportWords(), rw-4))}
	if p.report == "" {
		rep[1] = fg(t.faint).Render(m.reportWords())
	}
	right = append(right, rep)
	var rl []string
	for i, s := range right {
		if i > 0 {
			rl = append(rl, "")
		}
		rl = append(rl, s...)
	}
	out := make([]string, h)
	for i := range out {
		l, r := "", ""
		if i < len(left) {
			l = "  " + left[i]
		}
		if i < len(rl) {
			r = "  " + rl[i]
		}
		out[i] = fit(l, lw) + m.paneRule() + fit(r, rw)
	}
	return out, hits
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
