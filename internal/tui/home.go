package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// hit is a row a click selects: where it is on the screen, and what it is.
type hit struct {
	y      int    // the screen row
	x0, x1 int    // the cells it spans, x1 not in it
	kind   string // "device", "app", "file", "from", "phoneapp", "pick", "tile", "action"
	i      int    // which one
}

// waitsForYou says that nothing goes on until the person answers what the
// device asks on its own screen, which they may not be looking at.
const waitsForYou = "Waiting for you on the phone"

// readingWord stands in a device's row while what it says is on its way.
const readingWord = "reading"

// deviceVerdict is what a device means for 32-bit apps: its category, the
// word in the table, and the sentence in its details.
func deviceVerdict(d core.Device) (category, string, string) {
	switch d.State {
	case "device":
		if d.Supports32 {
			return catNative, "runs natively", "Runs 32-bit apps natively"
		}
		return catNeeds, "needs arm32on64", "Needs arm32on64 for 32-bit apps"
	case "unauthorized":
		return catWarn, "allow debugging", waitsForYou
	case core.Asking:
		return catOff, readingWord, "Reading the device"
	}
	return catOff, clean(d.State), "Not ready yet"
}

// testBuild reports whether install packs a test build for the device, as
// the service says: one for an emulator's x86_64, not a phone's arm64-v8a.
func testBuild(d core.Device) bool { return d.PackABI != "" && d.PackABI != "arm64-v8a" }

// abiBits is how wide an ABI's code is.
func abiBits(abi string) string {
	if abi == "arm64-v8a" || abi == "x86_64" {
		return "64-bit"
	}
	return "32-bit"
}

// ready reports whether adb can talk to a device.
func ready(d core.Device) bool { return d.State == "device" }

// waitingFor is what makes a device that is not ready so, in the words the
// command line has for it.
func waitingFor(d core.Device) string {
	return sentence(errors.New(core.NotReady(d))) + " Then press r."
}

// brief is a setting's value in the fewest words, for a table's cell; ""
// for a value that is the default.
func brief(c setting, v string) string {
	if v == c.def() {
		return ""
	}
	switch c.key {
	case core.KeyFrameRate:
		return c.valueWords(v)
	case core.KeyPacing:
		return "no pacing"
	case core.KeyLatency:
		return clean(v) + " latency"
	case core.KeyUnityFPS:
		return "Unity " + strings.TrimSuffix(c.valueWords(v), " fps")
	case core.KeyScale, core.KeyUpscale, core.KeyAntialias:
		return c.valueWords(v)
	case core.KeyAccuracy:
		return clean(v) + " CPU"
	case core.KeyCodeCache:
		return "no cache"
	case core.KeyHUD:
		return "HUD"
	case core.KeyStats:
		return "stats"
	case core.KeyTrace:
		return "trace"
	}
	return c.name + " " + c.valueWords(v)
}

// settingsBrief says an app's settings that are not the default, in few
// words, or "defaults".
func settingsBrief(s core.Settings) string {
	var out []string
	for _, c := range catalogue {
		if c.packOnly() {
			continue
		}
		if b := brief(c, valueOf(s, c)); b != "" {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, " "+sep()+" ")
}

// changedCount is how many of an app's settings are not the default.
func changedCount(s core.Settings) int {
	n := 0
	for _, c := range catalogue {
		if !c.packOnly() && valueOf(s, c) != c.def() {
			n++
		}
	}
	return n
}

// homeView is the home screen: the devices and, under them, the apps
// packed on the selected one; on a wide screen the details of the row
// selected beside them.
func (m model) homeView() string {
	t := m.th
	var right []string
	if m.newest.Newer {
		right = append(right, t.dot(catNeeds)+" "+fg(t.ink).Render(m.newest.Version+" is out"))
	}
	// The state on the right: how many devices are ready and how many apps
	// are packed on them; none when there is no device, which the screen
	// says itself.
	if m.loaded && m.err == nil && len(m.devices) > 0 {
		n := 0
		for _, d := range m.devices {
			if ready(d) {
				n++
			}
		}
		cat, word := catNative, plural(n, "device ready", "devices ready")
		if n == 0 {
			cat, word = catWarn, "no device ready"
		}
		// None yet is nothing to say.
		if n > 0 || !m.asking {
			right = append(right, t.dot(cat)+" "+fg(t.ink).Render(word))
		}
		total := 0
		for _, a := range m.apps {
			total += len(a)
		}
		if total > 0 {
			right = append(right, fg(t.muted).Render(plural(total, "packed app", "packed apps")))
		}
	}
	body, _ := m.homeBody()
	return m.page(m.header("", right...), body, m.keyBar(m.homeKeys()))
}

// homeBody is the home screen's body and the rows a click selects.
func (m model) homeBody() ([]string, []hit) {
	t := m.th
	h := m.bodyHeight()
	switch {
	case !m.loaded:
		return m.centered(h, append(t.logoBlock(), "", m.spinner()+" "+fg(t.muted).Render("Reading devices"))...), nil
	case m.err != nil:
		lines := append(t.logoBlock(), "")
		for i, l := range wrap(sentence(m.err), min(60, m.width-8)) {
			lead := fg(t.cat[catFail]).Render("✗ ")
			if i > 0 {
				lead = "  "
			}
			lines = append(lines, lead+fg(t.cat[catFail]).Render(l))
		}
		lines = append(lines, "", fg(t.muted).Render("r reads the devices again"))
		return m.centered(h, lines...), nil
	case len(m.devices) == 0:
		lines := append(t.logoBlock(), "", bold(t.ink).Render("No device is connected"))
		for _, l := range wrap(connectWords, min(60, m.width-8)) {
			lines = append(lines, fg(t.muted).Render(l))
		}
		return m.centered(h, append(lines, "", fg(t.muted).Render("p packs an app file without a device"))...), nil
	case m.width >= wide:
		return m.homeWide(h)
	}
	return m.homeNarrow(h)
}

// The home tables' columns: the width of what packed an app, the settings' least and
// most, and the cells around the columns: the row's lead, the square and
// the gaps between, and a cell before the pane's edge.
const (
	rtW, minSetW, maxSetW = len("PACKED BY"), 14, 32
	tableFixed            = 2 + 2 + 2 + 2 + 2 + 1
)

// The left pane's least width on a wide screen, the right pane's, and the
// most of the screen the left one takes, in tenths.
const (
	minListW, minDetailsW, maxListTenths = 58, 41, 6
)

// tableColumns are the widths the home tables' columns want: the names as
// wide as the longest name and a little room, both tables' in one column so
// their columns line up; the versions as the longest version or Android
// version, up to a cap; the settings as the longest of them, up to a cap.
type tableColumns struct{ name, ver, set int }

// tableColumns measures the home tables' columns from their rows.
func (m model) tableColumns() tableColumns {
	longest, ver, set := 12, minVersionW, minSetW
	for _, d := range m.devices {
		longest = max(longest, lipgloss.Width(m.nameOf(d)))
		ver = max(ver, lipgloss.Width(d.Android))
	}
	for _, a := range m.appsOn() {
		longest = max(longest, lipgloss.Width(a.Label))
		ver = max(ver, lipgloss.Width(clean(a.VersionName)))
		set = max(set, lipgloss.Width(settingsBrief(a.Settings)))
	}
	return tableColumns{name: longest + 4, ver: min(ver, maxVersionW), set: min(set, maxSetW)}
}

// listWidth is the left pane's width on a wide screen: what the tables'
// columns want, and their titles with which rows are in sight, from the
// least width up to six tenths of the screen, the right pane keeping its
// own least width.
func (m model) listWidth() int {
	c := m.tableColumns()
	need := tableFixed + c.name + c.ver + rtW + c.set
	// A title row's words, then two cells and which rows are in sight.
	devRoom, appRoom := m.tableRooms(m.bodyHeight())
	pos := func(n int) int { return 2 + lipgloss.Width(fmt.Sprintf("%d–%d of %d", n, n, n)) + 1 }
	if n := len(m.devices); n > devRoom {
		need = max(need, 2+c.name+2+2+c.ver+2+lipgloss.Width("32-BIT APPS")+pos(n))
	}
	if n := len(m.appsOn()); n > appRoom {
		need = max(need, 2+c.name+2+2+c.ver+2+rtW+2+lipgloss.Width("SETTINGS")+pos(n))
	}
	most := min(m.width*maxListTenths/10, m.width-1-minDetailsW)
	return max(minListW, min(need, most))
}

// homeWide is the two panes: the tables on the left, the selected row's
// details on the right, a rule between.
func (m model) homeWide(h int) ([]string, []hit) {
	lw := m.listWidth()
	rw := m.width - lw - 1
	left, hits := m.homeTables(lw, h)
	// Two cells in from the rule, and a cell short of the screen's edge.
	right := m.th.part(m.details(rw-3, h), m.detailAt, h, true)
	out := make([]string, h)
	for i := range out {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = "  " + right[i]
		}
		out[i] = fit(l, lw) + m.paneRule() + fit(r, rw)
	}
	return out, hits
}

// homeNarrow is one column: the tables, then the selected row's details, as
// much of them as there are rows left for.
func (m model) homeNarrow(h int) ([]string, []hit) {
	lines, hits := m.homeTables(m.width, h)
	// A device that is still asked what it is has no more to show than its row.
	d, _ := m.device()
	if room := h - len(lines) - 1; room >= leastDetails && d.State != core.Asking {
		lines = append(lines, "")
		for _, l := range m.th.part(m.details(m.width-4, room), m.detailAt, room, true) {
			lines = append(lines, "  "+l)
		}
	}
	return lines, hits
}

// leastDetails are the fewest rows under the tables that details are worth.
const leastDetails = 3

// detailRoom is the place the details have: cells, and rows.
func (m model) detailRoom() (w, h int) {
	h = m.bodyHeight()
	if m.width >= wide {
		return m.width - m.listWidth() - 1 - 3, h
	}
	tables, _ := m.homeTables(m.width, h)
	return m.width - 4, h - len(tables) - 1
}

// homeTables are the devices table and, under it, the packed apps table,
// in w cells, the rows a click selects with them.
func (m model) homeTables(w, h int) ([]string, []hit) {
	t := m.th
	var lines []string
	var hits []hit
	// The devices: name, Android version, what it means for 32-bit apps.
	// The apps: name, version, what packed it, its settings. The second
	// columns are one width, so that the third ones start together too.
	cols := m.tableColumns()
	// The names come first: they take what the other columns leave of w at
	// their least, as much as they want at most. The versions then grow
	// into what the names leave, and the settings into the rest.
	nameW := min(cols.name, w-tableFixed-minVersionW-rtW-minSetW)
	verW := max(minVersionW, min(cols.ver, w-tableFixed-nameW-rtW-minSetW))
	setW := max(minSetW, min(cols.set, w-tableFixed-verW-rtW-nameW))
	androidW := verW
	head := func(cols ...string) string { return "  " + fg(t.muted).Render(strings.Join(cols, "")) }
	// The rows the two tables share, the selected rows in sight: what the
	// titles and the blank row between leave, and in one column what the
	// details under the tables keep.
	devRoom, appRoom := m.tableRooms(h)
	first := window(len(m.devices), m.dev, devRoom)
	lines = append(lines, m.titleRow(head(fit("  DEVICES", nameW+2)+"  ", fit("ANDROID", androidW)+"  ", "32-BIT APPS"),
		first, devRoom, len(m.devices), w))
	for i := first; i < len(m.devices) && i < first+devRoom; i++ {
		d := m.devices[i]
		cat, word, _ := deviceVerdict(d)
		name := fg(t.ink).Render(padCells(m.nameIn(d, nameW), nameW))
		android := d.Android
		if android == "" {
			android = "—"
		}
		if !ready(d) {
			name = fg(t.muted).Render(padCells(m.nameIn(d, nameW), nameW))
		}
		mark := t.dot(cat)
		if d.State == core.Asking {
			mark = m.spinner()
		}
		row := mark + " " + name + "  " + fg(t.muted).Render(fit(android, androidW)) + "  " + fg(t.cat[cat]).Render(word)
		hits = append(hits, hit{y: len(lines), x0: 1, x1: w - 1, kind: "device", i: i})
		lines = append(lines, m.row(row, i == m.dev, m.focus == 0, w))
	}
	lines = append(lines, "")
	// The apps packed on the selected device.
	d, _ := m.device()
	apps := m.appsOn()
	appW := nameW
	// As many apps as there is room for, the selected one in sight.
	room := appRoom
	from := window(len(apps), m.app, room)
	lines = append(lines, m.titleRow(head(fit("  PACKED APPS", appW+2)+"  ", fit("VERSION", verW)+"  ", fit("PACKED BY", rtW)+"  ", "SETTINGS"),
		from, room, len(apps), w))
	switch {
	case d.State == core.Asking, ready(d) && !m.appsKnown(d.Serial):
		lines = append(lines, "  "+m.spinner()+" "+fg(t.muted).Render("Reading packed apps"))
	case !ready(d):
		lines = append(lines, "    "+fg(t.faint).Render("None to read until the device is ready"))
	case m.appsErr[d.Serial] != nil:
		lines = append(lines, "    "+fg(t.cat[catFail]).Render(fit("✗ "+clean(sentence(m.appsErr[d.Serial])), w-6)))
	case len(apps) == 0:
		lines = append(lines, "    "+fg(t.faint).Render("Nothing packed on this device yet"))
	}
	for i := from; i < len(apps) && i < from+room; i++ {
		a := apps[i]
		set := settingsBrief(a.Settings)
		setStyle := fg(t.ink)
		if set == "" {
			set, setStyle = "defaults", fg(t.faint)
		}
		if a.Native {
			set = "runs natively"
		}
		// Nothing is known of them: "defaults" would be a guess.
		if a.Problem != "" {
			set, setStyle = "not read", fg(t.cat[catFail])
		}
		by := t.muted
		if a.Outdated {
			// An older runtime than this version's, which f replaces.
			by = t.cat[catWarn]
		}
		row := t.dot(catNeeds) + " " + fg(t.ink).Render(fit(a.Label, appW)) + "  " + fg(t.muted).Render(fit(a.VersionName, verW)) +
			"  " + fg(by).Render(fit(a.RuntimeVersion, rtW)) + "  " + setStyle.Render(fitPieces(set, setW))
		hits = append(hits, hit{y: len(lines), x0: 1, x1: w - 1, kind: "app", i: i})
		lines = append(lines, m.row(row, i == m.app && m.focus == 1, true, w))
	}
	return lines, hits
}

// titleRow is a table's title row in w cells and, on its right, faint,
// which of its n rows are in sight when not all are: from the first, room
// of them. It goes when the title leaves it no room.
func (m model) titleRow(title string, first, room, n, w int) string {
	if n <= room {
		return title
	}
	pos := fmt.Sprintf("%d–%d of %d", first+1, min(n, first+room), n)
	// A cell short of the pane's edge, two at least after the last title.
	gap := w - 1 - lipgloss.Width(title) - lipgloss.Width(pos)
	if gap < 2 {
		return title
	}
	return title + strings.Repeat(" ", gap) + fg(m.th.faint).Render(pos)
}

// minVersionW and maxVersionW are the versions' column's least width and
// the widest it grows: "2.14.0-beta.3" fits, a build's whole name may not.
const minVersionW, maxVersionW = 7, 16

// detailRows are the rows the one-column home screen keeps under its
// tables for the details of the selected row.
const detailRows = 4

// tableRooms are the rows of the devices and the apps tables in h rows. Each gets what it needs; when both need more than there is, they
// get half each, the odd row to the table with the keys.
func (m model) tableRooms(h int) (int, int) {
	// The two titles and the blank row between the tables.
	avail := h - 3
	// Only one column has the details under the tables.
	if m.width < wide {
		avail -= detailRows
	}
	// The apps table has a row even with no app: it says why there is none.
	needDev, needApps := len(m.devices), max(1, len(m.appsOn()))
	half := avail / 2
	switch {
	case needDev+needApps <= avail:
		return needDev, needApps
	case needDev <= half:
		return needDev, avail - needDev
	case needApps <= half:
		return avail - needApps, needApps
	case m.focus == 1:
		return half, avail - half
	}
	return avail - half, half
}

// window is the first of n rows to show in room rows so that sel is in
// sight.
func window(n, sel, room int) int {
	if n <= room {
		return 0
	}
	return max(0, min(sel-room/2, n-room))
}

// row lays out a table row in w cells: on the selected background when it
// is the selected row of the table that has the keys, its name bold when
// it is the selected row of the other table.
func (m model) row(content string, selected, focused bool, w int) string {
	if selected && focused {
		return " " + m.th.selectRow(" "+content, m.th.selected, w-2)
	}
	if selected {
		// Where the keys are not, a quiet bar marks the row the other table
		// follows.
		return " " + fg(m.th.faint).Render("▏") + content
	}
	return "  " + content
}

// details are the selected row's details in w cells: the device's or, when
// the apps table has the keys, the app's. In sections where all of them fit
// in h rows; else close together, what matters most first.
func (m model) details(w, h int) []string {
	title, sections, tight := m.deviceDetails(w)
	if m.focus == 1 && len(m.appsOn()) > 0 {
		title, sections, tight = m.appDetails(w)
	}
	out := slices.Clone(title)
	for _, s := range sections {
		out = append(append(out, ""), s...)
	}
	if len(out) <= h {
		return out
	}
	// The name and what it means for 32-bit apps on one row, where they fit.
	if len(title) > 1 && lipgloss.Width(title[0])+2+lipgloss.Width(title[1]) <= w {
		title = append([]string{title[0] + "  " + title[1]}, title[2:]...)
	}
	return append(slices.Clone(title), tight...)
}

// facts lays out label and value pairs, the labels in a column.
func (m model) facts(w int, pairs ...[2]string) []string {
	lw := 0
	for _, p := range pairs {
		lw = max(lw, lipgloss.Width(p[0]))
	}
	var out []string
	for _, p := range pairs {
		// A value of pieces between dots loses whole pieces where it is long.
		out = append(out, fg(m.th.muted).Render(padCells(p[0], lw+2))+fg(m.th.ink).Render(fitPieces(clean(p[1]), w-lw-2)))
	}
	return out
}

// deviceDetails are the selected device's details: its name and verdict,
// then the CPU code it runs, what it is and what is packed on it, as
// sections, and the same close together.
func (m model) deviceDetails(w int) (title []string, sections [][]string, tight []string) {
	t := m.th
	d, _ := m.device()
	cat, _, verdict := deviceVerdict(d)
	title = []string{bold(t.ink).Render(m.nameIn(d, w)), bold(t.cat[cat]).Render(trunc(verdict, w))}
	if d.State == core.Asking {
		return title, nil, nil
	}
	if !ready(d) {
		for _, l := range wrap(waitingFor(d), w) {
			title = append(title, fg(t.muted).Render(l))
		}
		// Its serial is the title: adb knows nothing more of it yet.
		return title, nil, nil
	}
	if testBuild(d) {
		for _, l := range wrap("An "+d.PackABI+" emulator: packing makes a test build for it", w) {
			title = append(title, fg(t.muted).Render(l))
		}
	}
	// The code the device runs, in its order, then the ARM code it does
	// not: what a 64-bit-only phone lacks is what arm32on64 is for.
	code := []string{bold(t.ink).Render("CPU code")}
	has := map[string]bool{}
	for _, a := range d.ABIs {
		has[a] = true
		code = append(code, fg(t.cat[catNative]).Render("✓")+" "+fg(t.ink).Render(padCells(clean(a), 14))+fg(t.muted).Render(abiBits(a)))
	}
	for _, a := range []string{"arm64-v8a", "armeabi-v7a", "armeabi"} {
		if !has[a] {
			code = append(code, fg(t.faint).Render("✗")+" "+fg(t.ink).Render(padCells(a, 14))+fg(t.muted).Render(abiBits(a)))
		}
	}
	about := [][2]string{{"Android", fmt.Sprintf("%s %s SDK %d", d.Android, sep(), d.SDK)}, {"Serial", d.Serial}}
	dev := append([]string{bold(t.ink).Render("Device")}, m.facts(w, about...)...)
	apps := m.appsOn()
	count, ink := "None", t.muted
	switch {
	case !m.appsKnown(d.Serial):
		count = "Reading"
	case m.appsErr[d.Serial] != nil:
		// Their table says why.
		count = "Not read"
	case len(apps) > 0:
		changed := 0
		for _, a := range apps {
			if changedCount(a.Settings) > 0 {
				changed++
			}
		}
		count, ink = plural(len(apps), "app", "apps"), t.ink
		if changed > 0 {
			count += fmt.Sprintf(" %s %d with settings changed", sep(), changed)
		}
	}
	packed := []string{bold(t.ink).Render("Packed apps"), fg(ink).Render(trunc(count, w))}
	tight = m.facts(w, append([][2]string{{"CPU code", strings.Join(d.ABIs, " "+sep()+" ")}}, append(about, [2]string{"Packed apps", count})...)...)
	return title, [][]string{code, dev, packed}, tight
}

// appDetails are the selected app's details: its name and what packed it,
// then its settings, those changed from the default first, and what it is,
// as sections, and the same close together.
func (m model) appDetails(w int) (title []string, sections [][]string, tight []string) {
	t := m.th
	apps := m.appsOn()
	a := apps[min(m.app, len(apps)-1)]
	d, _ := m.device()
	title = []string{bold(t.ink).Render(trunc(a.Label, w)), bold(t.brand).Render(trunc(packedBy(a), w))}
	if a.Outdated {
		title = append(title, fg(t.cat[catWarn]).Render(trunc(olderWords, w)))
	}
	about := m.facts(w, append(appFacts(a), [2]string{"Device", m.nameIn(d, w-9)})...)
	app := append([]string{bold(t.ink).Render("App")}, about...)
	head := bold(t.ink).Render("Settings")
	if why, ink := m.noSettings(a); why != "" {
		var set []string
		for _, l := range wrap(why, w) {
			set = append(set, fg(ink).Render(l))
		}
		return title, [][]string{append([]string{head}, set...), app}, append(append(set, ""), about...)
	}
	list := tilesFor(appSettings(a))
	nameW := nameWidth(catalogue)
	var changed, rest []string
	for _, c := range list {
		words := c.words(a.Settings)
		name := fg(t.muted).Render(padCells(c.name, nameW+2))
		if !c.custom(a.Settings) {
			rest = append(rest, name+fg(t.muted).Render(words))
			continue
		}
		// With where it comes from, quieter, when the column has room.
		val := bold(t.ink).Render(trunc(words, max(8, w-nameW-4))) + " " + fg(t.brand).Render("•")
		from := a.Sources[c.key]
		if c.parts != nil && tileGroups[c.name].plain == "" && valueOf(a.Settings, c.parts[0]) != c.parts[0].def() {
			// A tile of several that says its first one's value first: where that comes from.
			from = a.Sources[c.parts[0].key]
		}
		if word := sourceWords[from]; word != "" && nameW+2+lipgloss.Width(val)+1+len(word) <= w {
			val += " " + fg(t.muted).Italic(true).Render(word)
		}
		changed = append(changed, name+val)
	}
	set := append(changed, rest...)
	return title, [][]string{append([]string{head}, set...), app}, append(append(slices.Clone(set), ""), about...)
}

// plural is a count with its noun.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// homeKeys are the home screen's keys, for the bar.
func (m model) homeKeys() [][2]string {
	if !m.loaded {
		// What needs no device works already.
		return append([][2]string{{"p", "Pack an app"}, {"m", "Move an app"}}, append(m.updateKey(), [][2]string{{"k", "Signing key"}, {"?", "Help"}, {"q", "Quit"}}...)...)
	}
	keys := [][2]string{}
	if m.focus == 1 && len(m.appsOn()) > 0 {
		keys = append(keys, [2]string{"⏎", "Settings"}, [2]string{"s", "Start"})
		if m.appsOn()[min(m.app, len(m.appsOn())-1)].Refreshable() {
			keys = append(keys, [2]string{"f", "Refresh"})
		}
	} else if slices.ContainsFunc(m.appsOn(), core.InstalledApp.Refreshable) {
		keys = append(keys, [2]string{"f", "Refresh apps"})
	}
	keys = append(append(keys, [2]string{"p", "Pack an app"}, [2]string{"m", "Move an app"}), m.updateKey()...)
	if len(m.devices) > 0 {
		keys = append(keys, [2]string{"↑↓", "Select"})
	}
	if len(m.appsOn()) > 0 {
		to := "Apps"
		if m.focus == 1 {
			to = "Devices"
		}
		keys = append(keys, [2]string{"tab", to})
	}
	return append(keys, [2]string{"k", "Signing key"}, [2]string{"r", "Reload"}, [2]string{"?", "Help"}, [2]string{"q", "Quit"})
}

// updateKey is the key that updates arm32on64, while there is a newer one.
func (m model) updateKey() [][2]string {
	if !m.newest.Newer || m.upd != nil {
		return nil
	}
	return [][2]string{{"u", "Update"}}
}

// homeKey takes a key on the home screen.
func (m model) homeKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch keyName(k) {
	case "q":
		return m.quit()
	case "?":
		return m.help()
	case "r":
		return m.reload()
	case "p":
		return m.openWizard()
	case "m":
		return m.openMove()
	case "k":
		return m.openKey()
	case "u":
		return m.askUpdate()
	}
	if !m.loaded || len(m.devices) == 0 {
		return m, nil
	}
	// Whoever moves on is not taken back to the app just installed.
	m.land = place{}
	switch key := keyName(k); key {
	case "pgup", "pgdown":
		w, h := m.detailRoom()
		m.detailAt = scrolled(key, m.detailAt, len(m.details(w, h)), h)
		return m, nil
	}
	// Another row's details start at their top.
	m.detailAt, m.picked = 0, true
	switch keyName(k) {
	case "up":
		if m.focus == 1 {
			m.app = max(0, m.app-1)
		} else if m.dev > 0 {
			m.dev--
			m.app = 0
		}
	case "down":
		if m.focus == 1 {
			m.app = min(len(m.appsOn())-1, m.app+1)
		} else if m.dev < len(m.devices)-1 {
			m.dev++
			m.app = 0
		}
	case "tab", "shift+tab":
		if len(m.appsOn()) > 0 {
			m.focus = 1 - m.focus
		}
	case "enter", "right":
		if m.focus == 0 && len(m.appsOn()) > 0 {
			m.focus = 1
			return m, nil
		}
		if m.focus == 1 && len(m.appsOn()) > 0 {
			return m.openApp()
		}
	case "left", "esc":
		m.focus = 0
	case "s":
		if m.focus == 1 && len(m.appsOn()) > 0 {
			d, _ := m.device()
			return m.startApp(d.Serial, m.appsOn()[m.app])
		}
	case "f":
		if m.focus == 1 && len(m.appsOn()) > 0 {
			d, _ := m.device()
			return m.askRefresh(d, m.appsOn()[m.app], "", nil)
		}
		if d, ok := m.device(); ok && len(m.appsOn()) > 0 {
			return m.askRefreshAll(d)
		}
	}
	return m, nil
}

// startApp starts an app on a device.
func (m model) startApp(serial string, a core.InstalledApp) (tea.Model, tea.Cmd) {
	svc, ctx := m.svc, m.ctx
	// Said at once: over a wireless connection the answer takes a while.
	m.toast = &toast{cat: catNeeds, text: "Starting " + a.Label}
	return m, func() tea.Msg {
		return startMsg{label: a.Label, err: svc.Start(ctx, serial, a.Package)}
	}
}

// gotStart says whether the app started.
func (m model) gotStart(msg startMsg) model {
	if msg.err != nil {
		m.toast = nil
		return m.tell(errorBox("Could not start "+msg.label, msg.err))
	}
	m.toast = &toast{cat: catNative, text: "Started " + msg.label}
	return m
}

// click takes a click: a row is selected, a click on the selected row
// opens it as ⏎ would.
func (m model) click(at tea.Mouse) (tea.Model, tea.Cmd) {
	if at.Button != tea.MouseLeft || m.dlg != nil || m.quitting || m.tooSmall() {
		return m, nil
	}
	var hits []hit
	switch m.screen {
	case scrHome:
		_, hits = m.homeBody()
		// The body starts under the header and its rule.
		for i := range hits {
			hits[i].y += 2
		}
	case scrWizard:
		hits = m.wizardHits()
	case scrApp:
		hits = m.appHits()
	}
	for _, h := range hits {
		if at.Y != h.y || at.X < h.x0 || at.X >= h.x1 {
			continue
		}
		return m.clicked(h)
	}
	return m, nil
}

// clicked acts on the row clicked.
func (m model) clicked(h hit) (tea.Model, tea.Cmd) {
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	m.land, m.detailAt, m.picked = place{}, 0, true
	switch h.kind {
	case "device":
		if m.focus == 0 && m.dev == h.i {
			return m.homeKey(enter)
		}
		if m.dev != h.i {
			m.app = 0
		}
		m.dev, m.focus = h.i, 0
	case "app":
		if m.focus == 1 && m.app == h.i {
			return m.openApp()
		}
		m.app, m.focus = h.i, 1
	case "file":
		if m.wiz.sel == h.i {
			return m.wizardKey(enter)
		}
		m.wiz.sel = h.i
	case "from":
		if d := m.devices[h.i]; d.Serial == m.wiz.from.Serial {
			return m.wizardKey(enter)
		} else if ready(d) {
			m.wiz.from = d
		}
	case "phoneapp":
		if m.wiz.pick == h.i {
			return m.wizardKey(enter)
		}
		m.wiz.pick = h.i
	case "pick":
		if m.chosenRow() == h.i {
			return m.wizardKey(enter)
		}
		if t := m.targets()[h.i]; m.canGo(t) {
			return m.choose(t), nil
		}
	case "action":
		if m.wiz.action == h.i {
			return m.wizardKey(enter)
		}
		m.wiz.action = h.i
	case "tile":
		if m.screen == scrApp {
			if m.ap.tile == h.i {
				return m.appKey(enter)
			}
			m.ap.tile = h.i
		} else {
			if m.wiz.tile == h.i {
				return m.wizardKey(enter)
			}
			m.wiz.tile = h.i
		}
	}
	return m, nil
}
