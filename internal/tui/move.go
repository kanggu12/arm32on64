package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/version"
)

// The wizard's other work: an app on a phone taken to another one, or into a
// file, with its data; such a file put on a phone; and a packed app given
// this version's runtime. All of it shares the pack wizard's pages, with
// words of its own, and adds the two that choose an app on a phone.

// job is what the wizard was opened for.
type job int

const (
	jobPack    job = iota // an app file: packed, installed as it is or, where it is a backup, restored
	jobMove               // an app on a phone, to another phone or into a file
	jobRefresh            // a packed app on a phone, for this version's runtime
)

// deed is what the wizard's work does, as its choices stand.
type deed int

const (
	deedPack    deed = iota // packs an app file, and installs it where a device is chosen
	deedInstall             // installs an app file as it is
	deedMove                // takes an app and its data to another phone
	deedSave                // writes an app and its data into a file
	deedRestore             // puts an app and its data from such a file on a phone
	deedRefresh             // gives a packed app this version's runtime
)

// deedWords are how the screens say what the work does: the screen's title,
// the work under way, and its failure.
var deedWords = map[deed]struct{ title, doing, failed string }{
	deedPack:    {"Pack an app", "Packing", "Packing failed"},
	deedInstall: {"Install an app", "Installing", "Installing failed"},
	deedMove:    {"Move an app", "Moving", "Moving failed"},
	deedSave:    {"Back up an app", "Backing up", "Backing up failed"},
	deedRestore: {"Restore an app", "Restoring", "Restoring failed"},
	deedRefresh: {"Refresh an app", "Refreshing", "Refreshing failed"},
}

// deed is what the wizard's work does.
func (m model) deed() deed {
	switch {
	case m.wiz.job == jobRefresh:
		return deedRefresh
	case m.wiz.job == jobMove && m.wiz.to.file && m.wiz.step >= wDevice:
		return deedSave
	case m.wiz.job == jobMove:
		return deedMove
	case m.restoring():
		return deedRestore
	case m.asIs():
		return deedInstall
	}
	return deedPack
}

// restoring reports whether the chosen file is a backup.
func (m model) restoring() bool {
	return m.wiz.job == jobPack && m.fileKnown() && m.wiz.info.Backup != nil
}

// withData reports whether the app comes with its data: a move or a restore.
func (m model) withData() bool { return m.wiz.job == jobMove || m.restoring() }

// renews reports whether an app file was packed by an older version: it is
// packed again, which replaces its runtime.
func renews(info core.ApkInfo) bool { return info.Packed && version.Newer(Version, info.PackedBy) }

// openMove opens the wizard on the phones to take an app from.
func (m model) openMove() (tea.Model, tea.Cmd) {
	m.wiz = wizard{job: jobMove, step: wFrom, dir: m.wiz.dir, settings: defaults()}
	m.wiz.from = m.suggestFrom()
	m.wiz.to = m.suggest()
	m.screen = scrWizard
	return m, nil
}

// suggestFrom is the phone to take an app from unless the person chooses: the
// one selected on the home screen when it runs 32-bit apps, else the first
// that does, as the old phone is, else one that has packed apps.
func (m model) suggestFrom() core.Device {
	if d, ok := m.device(); ok && m.picked && ready(d) && d.Supports32 {
		return d
	}
	for _, d := range m.devices {
		if ready(d) && d.Supports32 {
			return d
		}
	}
	if d, ok := m.device(); ok && m.picked && ready(d) {
		return d
	}
	if i := slices.IndexFunc(m.devices, ready); i >= 0 {
		return m.devices[i]
	}
	return core.Device{}
}

// moveFrom chooses the next ready phone down or up from the chosen one.
func (m model) moveFrom(by int) model {
	i := slices.IndexFunc(m.devices, func(d core.Device) bool { return d.Serial == m.wiz.from.Serial })
	if i < 0 && by < 0 {
		i = len(m.devices)
	}
	for i += by; i >= 0 && i < len(m.devices); i += by {
		if ready(m.devices[i]) {
			m.wiz.from = m.devices[i]
			return m
		}
	}
	return m
}

// recheckFrom holds the phone an app is taken from to the devices just read,
// as retarget does where it goes: one that is gone leaves its page to choose
// another.
func (m model) recheckFrom() model {
	w := &m.wiz
	if w.job != jobMove || w.step >= wPacking {
		return m
	}
	d, there := m.deviceBySerial(w.from.Serial)
	switch {
	case there && ready(d):
		w.from = d
	case w.step == wFrom:
		w.from = m.suggestFrom()
	case m.err == nil:
		why := " is not connected any more"
		if there {
			why = " is not ready any more"
		}
		m.toast = &toast{cat: catWarn, text: m.nameOf(w.from) + why}
		m = m.forget()
		m.wiz.from, m.wiz.step, m.wiz.foundOn = m.suggestFrom(), wFrom, ""
	}
	return m
}

// findApps reads the apps on the chosen phone that can be taken from it.
func (m model) findApps() (model, tea.Cmd) {
	m = m.forget()
	w := &m.wiz
	ctx, cancel := context.WithCancel(m.ctx)
	r, svc, serial := newRun(cancel), m.svc, w.from.Serial
	w.step, w.scan, w.scanErr = wApps, r, nil
	if w.foundOn != serial {
		// Another phone's apps are none of this one's.
		w.found, w.foundOn, w.pick = nil, "", 0
	}
	return m.begin(r, func() runDoneMsg {
		apps, err := svc.Scan(ctx, serial, r.record)
		return runDoneMsg{run: r, apps: apps, err: err}
	})
}

// finding reports whether a phone's apps are being read.
func (m model) finding() bool { return m.wiz.scan != nil && !m.wiz.scan.ended }

// gotFound takes how far the reading of a phone's apps is, and the apps.
func (m model) gotFound(msg progressMsg) (tea.Model, tea.Cmd) {
	w, r := &m.wiz, m.wiz.scan
	r.steps = msg.steps
	if msg.then == nil {
		if m.still {
			return m, nil
		}
		return m, r.wait()
	}
	r.ended = true
	r.cancel()
	if msg.then.err != nil {
		w.scanErr, w.found, w.foundOn, w.pick = msg.then.err, nil, "", 0
		return m, nil
	}
	// The app that was selected, wherever it stands now.
	was := w.renewed
	if w.renewed = ""; was == "" && w.pick < len(w.found) {
		was = w.found[w.pick].App.Package
	}
	w.found, w.foundOn = msg.then.apps, w.from.Serial
	for i := range w.found {
		// As for every app: its own words, made plain.
		a := &w.found[i].App
		a.Label, a.Package, a.VersionName = clean(a.Label), clean(a.Package), clean(a.VersionName)
	}
	w.pick = max(0, slices.IndexFunc(w.found, func(a core.PhoneApp) bool { return a.App.Package == was }))
	return m, nil
}

// fromKey takes a key on the page of the phones.
func (m model) fromKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "up":
		return m.moveFrom(-1), nil
	case "down":
		return m.moveFrom(1), nil
	case "r":
		return m.reload()
	case "enter":
		switch {
		case m.wiz.from.Serial == "":
			return m, nil
		case m.wiz.foundOn == m.wiz.from.Serial:
			// Read already: r reads them again.
			m.wiz.step = wApps
			return m, nil
		}
		return m.findApps()
	}
	return m, nil
}

// appsKey takes a key on the page of a phone's apps.
func (m model) appsKey(key string) (tea.Model, tea.Cmd) {
	w := &m.wiz
	last := max(0, len(w.found)-1)
	switch key {
	case "up":
		w.pick = max(0, w.pick-1)
	case "down":
		w.pick = min(last, w.pick+1)
	case "pgup":
		w.pick = max(0, w.pick-10)
	case "pgdown":
		w.pick = min(last, w.pick+10)
	case "r":
		if !m.finding() {
			return m.findApps()
		}
	case "enter":
		if m.finding() || len(w.found) == 0 {
			return m, nil
		}
		if a := w.found[w.pick]; a.Data == core.DataRefresh {
			// It would end at the first step: what helps is offered instead.
			return m.askRefresh(w.from, core.InstalledApp{Package: a.App.Package, Label: a.App.Label, VersionName: a.App.VersionName, RuntimeVersion: a.App.PackedBy},
				"The version that packed it had no way to take its data out.", nil)
		}
		w.info, w.data, w.folders = w.found[w.pick].App, w.found[w.pick].Data, w.found[w.pick].Folders
		w.step, w.left = wDevice, ""
		if !w.to.chosen || !m.canGo(w.to) {
			w.to = m.suggest()
		}
	case "backspace", "left", "shift+tab":
		m = m.forget()
		m.wiz.step = wFrom
	}
	return m, nil
}

// fromPage is the phones an app can be taken from.
func (m model) fromPage(w, h int) ([]string, []hit) {
	t := m.th
	lines := []string{bold(t.ink).Render("Take an app from"), ""}
	nameW := 0
	for _, d := range m.devices {
		nameW = max(nameW, lipgloss.Width(m.nameOf(d)))
	}
	nameW = min(nameW, w/2)
	below := m.deviceWords(w)
	room := h - len(lines)
	if len(below) > 0 {
		room -= len(below) + 1
	}
	room = max(1, room)
	cur := slices.IndexFunc(m.devices, func(d core.Device) bool { return d.Serial == m.wiz.from.Serial })
	first := window(len(m.devices), cur, room)
	lines[0] = m.titleRow(lines[0], first, room, len(m.devices), w+1)
	var hits []hit
	for i := first; i < len(m.devices) && i < first+room; i++ {
		d := m.devices[i]
		cat, word, _ := deviceVerdict(d)
		note := "  " + fg(t.muted).Render(word)
		switch {
		case d.State == core.Asking:
			note = "  " + m.spinner() + " " + fg(t.muted).Render(word)
		case !ready(d):
			if cat != catOff {
				note = "  " + fg(t.cat[cat]).Render(word)
			}
		default:
			// The old phone has the apps as they came; the new one, the packed ones.
			word = "runs 32-bit apps"
			if !d.Supports32 {
				word = plural(len(m.apps[d.Serial]), "packed app", "packed apps")
				if !m.appsKnown(d.Serial) || m.appsErr[d.Serial] != nil {
					word = "packed apps"
				}
			}
			note = "  " + fg(t.muted).Render(fit("Android "+d.Android, len("Android ")+6)) + fg(t.muted).Render(word)
		}
		hits = append(hits, hit{y: len(lines), x0: 0, x1: w, kind: "from", i: i})
		lines = append(lines, fit(m.option(i == cur, ready(d), m.nameIn(d, nameW), note, nameW), w))
	}
	if len(below) > 0 {
		if len(m.devices) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, below...)
	}
	return lines, hits
}

// appsPage is the apps on the phone that can be taken from it, and under them
// what comes along with the one selected.
func (m model) appsPage(w, h int, panel bool) ([]string, []hit) {
	t, wz, sf := m.th, m.wiz, surface{t: m.th, on: panel}
	on := "On " + m.nameIn(wz.from, w-3)
	lines := []string{bold(t.ink).Render("Choose an app"), fg(t.muted).Render(on), ""}
	switch {
	case m.finding() && len(wz.found) == 0:
		word := "Reading the apps"
		if n := len(wz.scan.steps); n > 0 && wz.scan.steps[n-1].Total > 0 {
			word += fmt.Sprintf(" %s %d of %d", sep(), wz.scan.steps[n-1].Done, wz.scan.steps[n-1].Total)
		}
		return append(lines, m.spinner()+" "+fg(t.muted).Render(word)), nil
	case wz.scanErr != nil:
		for i, l := range wrap(sentence(wz.scanErr), w-2) {
			lead := fg(t.cat[catFail]).Render("✗") + " "
			if i > 0 {
				lead = "  "
			}
			lines = append(lines, lead+fg(t.ink).Render(l))
		}
		return lines, nil
	case len(wz.found) == 0:
		for _, l := range wrap("No app here needs packing for a phone that runs 64-bit apps only.", w) {
			lines = append(lines, fg(t.ink).Render(l))
		}
		return lines, nil
	}
	// The columns: the name, its version, its size, and how much of its data
	// comes along.
	const sizeW, dataW = 9, len("refresh first")
	longest, verW := 12, len("VERSION")
	for _, a := range wz.found {
		longest = max(longest, lipgloss.Width(a.App.Label))
		verW = max(verW, lipgloss.Width(a.App.VersionName))
	}
	verW = min(verW, maxVersionW)
	nameW := min(longest+4, w-2-2-verW-2-sizeW-2-dataW)
	lines = append(lines, fg(t.muted).Render("  "+fit("NAME", nameW)+"  "+fit("VERSION", verW)+"  "+fitRight("SIZE", sizeW)+"  "+"DATA"))
	foot := m.alongLines(wz.found[wz.pick], w)
	rows := max(1, h-len(lines)-1-len(foot))
	first := window(len(wz.found), wz.pick, rows)
	lines[1] = m.titleRow(lines[1], first, rows, len(wz.found), w+1)
	var hits []hit
	for i := first; i < len(wz.found) && i < first+rows; i++ {
		a := wz.found[i]
		size := "—"
		if a.App.SizeBytes > 0 {
			size = humanSize(a.App.SizeBytes)
		}
		data := fg(t.muted).Render(a.Data.Word())
		if a.Data != core.DataAll {
			data = fg(t.cat[catWarn]).Render(a.Data.Word())
		}
		row := fg(t.brand).Render(block+" ") + fg(t.ink).Render(fit(a.App.Label, nameW)) + "  " + fg(t.muted).Render(fit(a.App.VersionName, verW)) +
			"  " + fg(t.ink).Render(fitRight(size, sizeW)) + "  " + data
		if i == wz.pick {
			row = t.selectRow(row, sf.raised(), w)
		}
		hits = append(hits, hit{y: len(lines), x0: 0, x1: w, kind: "phoneapp", i: i})
		lines = append(lines, row)
	}
	return append(append(lines, ""), foot...), hits
}

// alongLines say what an app on a phone is and what comes along with it, in
// as many rows for every app, so the table over them keeps its height.
func (m model) alongLines(a core.PhoneApp, w int) []string {
	const rows = 3
	t := m.th
	about := a.App.Package
	if a.App.Packed {
		about += " " + sep() + " packed by arm32on64 " + clean(a.App.PackedBy)
	}
	lines := []string{fg(t.muted).Render(fitPieces(about, w))}
	say, ink := "Comes with all its data", t.ink
	if len(a.Folders) > 0 {
		say = "Comes with all its data and its folder " + clean(strings.Join(a.Folders, ", "))
	}
	if note := a.Data.Note(); note != "" {
		say, ink = note, t.cat[catWarn]
	}
	for _, l := range cutLines(wrap(say, w), rows-1, w) {
		lines = append(lines, fg(ink).Render(l))
	}
	for len(lines) < rows {
		lines = append(lines, "")
	}
	return lines
}

// takenTo is how an app with its data gets on a device.
func (m model) takenTo(d core.Device) verdict {
	cat, word, _ := deviceVerdict(d)
	is := func(g going, cat category, word string) verdict { return verdict{g, cat, word, word} }
	info := m.wiz.info
	switch {
	case !ready(d):
		return is(goesNowhere, cat, word)
	case d.PackABI == "":
		return is(goesNowhere, catOff, "runs no 64-bit code")
	case d.SDK < core.RestoreSDK:
		return is(goesNowhere, catOff, "needs "+androidOf(core.RestoreSDK))
	case d.SDK < info.MinSDK:
		return is(goesNowhere, catOff, "needs "+androidOf(info.MinSDK))
	case m.packedOn(d):
		// Its data there is asked about before any of it is replaced.
		return is(goesWithData, catWarn, "has the app already")
	case info.Backup != nil && !info.Backup.App:
		return is(goesNowhere, catOff, "does not have the app")
	}
	return is(goesWithData, cat, word)
}

// fileChoice is the device page's last choice, which needs no device: its
// name, and what it gives.
func (m model) fileChoice() (label, note string) {
	if m.wiz.job == jobMove {
		return "Only back it up", "a file to restore later"
	}
	return "Only pack it", "a file to install later"
}

// restoreWork puts a backup on the device chosen.
func (m model) restoreWork(ctx context.Context, r *runState, file string) func() runDoneMsg {
	svc, replace, other := m.svc, m.wiz.replace, m.wiz.other
	return func() runDoneMsg {
		back, err := svc.Restore(ctx, r.serial, file, core.RestoreOptions{Replace: replace, OtherPublisher: other}, r.record)
		return runDoneMsg{run: r, back: back, err: err}
	}
}

// dataWork is the work for an app with its data, and for a new runtime: nil
// for any other.
func (m model) dataWork(ctx context.Context, r *runState) func() runDoneMsg {
	w, svc, pkg, replace, other := m.wiz, m.svc, m.wiz.info.Package, m.wiz.replace, m.wiz.other
	switch m.deed() {
	case deedRefresh:
		if len(w.all) > 0 {
			return func() runDoneMsg { return refreshAll(ctx, svc, r, w.all) }
		}
		return func() runDoneMsg {
			res, err := svc.Refresh(ctx, r.serial, pkg, nil, r.record)
			if err == nil && len(w.after) > 0 {
				// On the device, as Apply sets them: there they go over what the app was packed with.
				if _, err = svc.Set(ctx, r.serial, pkg, w.after); err != nil {
					err = fmt.Errorf("the app has its new runtime, and the settings changed here did not go into it: %w", err)
				}
			}
			return runDoneMsg{run: r, res: res, err: err}
		}
	case deedRestore:
		return m.restoreWork(ctx, r, w.path)
	case deedSave:
		// Beside where a report goes: the folder the command ran in.
		dir := m.fs.start()
		return func() runDoneMsg {
			saved, err := svc.Backup(ctx, w.from.Serial, pkg, core.BackupOptions{Output: dir}, r.record)
			return runDoneMsg{run: r, saved: saved, err: err}
		}
	case deedMove:
		if w.left != "" {
			// The first half was done before: the person is asked nothing
			// again on the old phone.
			return m.restoreWork(ctx, r, w.left)
		}
		return func() runDoneMsg {
			res, err := svc.Move(ctx, w.from.Serial, r.serial, pkg, core.MoveOptions{Replace: replace, OtherPublisher: other}, r.record)
			return runDoneMsg{run: r, back: res.RestoreResult, left: res.Kept, err: err}
		}
	}
	return nil
}

// askReplace asks whether the data the app has on the device may go, and goes
// on with the work when it may.
func (m model) askReplace(has *core.HasDataError) model {
	// What is there, in one sentence.
	var what []string
	if has.Files > 0 {
		what = append(what, fmt.Sprintf("%s, %s", plural(int(has.Files), "file", "files"), humanSize(has.Bytes)))
	}
	if n := len(has.Folders); n > 0 {
		word := "the folder "
		if n > 1 {
			word = "the folders "
		}
		what = append(what, word+clean(strings.Join(has.Folders, ", ")))
	}
	there := "The app has data on " + m.nameOf(m.wiz.to.dev) + " already: " + strings.Join(what, ", and ") + "."
	if has.Unknown {
		there = "The app is on " + m.nameOf(m.wiz.to.dev) + " already, and cannot say whether it has data there."
		if len(what) > 0 {
			there = capital(strings.Join(what, ", and ")) + " on " + m.nameOf(m.wiz.to.dev) + ": the app has files there already, and cannot say whether it has more data."
		}
	}
	from := "The backup's data"
	if m.wiz.job == jobMove {
		from = "The data from " + m.nameOf(m.wiz.from)
	}
	return m.tell(&dialog{cat: catWarn, mark: "?", title: "Replace the data of " + m.wiz.info.Label + "?",
		text: []string{there, from + " takes its place."},
		yes:  "Replace", ok: func(m model) (model, tea.Cmd) {
			m.dlg, m.wiz.replace = nil, true
			return m.startRun()
		}})
}

// askOtherPublisher asks whether the app may go over the packed app on the device that was made from another publisher's
// app, which it would get the data of, and goes on with the work when it may.
func (m model) askOtherPublisher(e *core.PublisherError) model {
	return m.tell(&dialog{cat: catWarn, mark: "?", title: "Install it over another publisher's app?",
		text: []string{m.wiz.info.Label + " on " + m.nameOf(m.wiz.to.dev) + " " + clean(e.There) + ".",
			clean(e.File) + " " + clean(e.Says) + ".", gets(e)},
		yes: "Install anyway", ok: func(m model) (model, tea.Cmd) {
			m.dlg, m.wiz.other = nil, true
			return m.startRun()
		}})
}

// gets says what the new app gets, in a question whether it may go over the one there: someone else's app gets its
// data, and one that cannot say whose it is may be.
func gets(e *core.PublisherError) string {
	if e.Unsure {
		return "It may be another publisher's, and installed over it, it gets all of the app's data."
	}
	return "Installed over it, the new one gets all of its data."
}

// askRefresh asks whether to give a packed app this version's runtime. why is what it is needed for, if something did not
// go without it, and after the changed settings that go into the app then.
func (m model) askRefresh(d core.Device, a core.InstalledApp, why string, after core.Settings) (model, tea.Cmd) {
	if why == "" && !a.Refreshable() {
		m.toast = &toast{cat: catNative, text: a.Label + " has this version's runtime already"}
		return m, nil
	}
	has := "It gets the runtime of arm32on64 " + Version + "."
	if a.RuntimeVersion != "" {
		has = "It gets the runtime of arm32on64 " + Version + " in place of " + a.RuntimeVersion + "."
	}
	stays := "Its data and its settings stay."
	switch n := len(after); {
	case n == 1:
		stays += " The setting changed here is applied after it."
	case n > 1:
		stays += fmt.Sprintf(" The %d settings changed here are applied after it.", n)
	}
	text := []string{has, stays}
	if why != "" {
		text = append([]string{why}, text...)
	}
	// Asked for on the way to another phone: that goes on after it.
	var from core.Device
	if m.screen == scrWizard {
		from = d
	}
	m.dlg = &dialog{cat: catNeeds, mark: block, title: "Refresh " + a.Label + "?", text: text,
		yes: "Refresh", ok: func(m model) (model, tea.Cmd) {
			m.dlg = nil
			m.wiz = wizard{job: jobRefresh, dir: m.wiz.dir, settings: defaults(), after: after, from: from, to: target{dev: d, chosen: true},
				info: core.ApkInfo{Package: a.Package, Label: a.Label, VersionName: a.VersionName, Packed: true, PackedBy: a.RuntimeVersion}}
			m.screen = scrWizard
			return m.startRun()
		}}
	return m, nil
}

// askRefreshAll asks whether to give every app on a device that an older
// version packed this one's runtime.
func (m model) askRefreshAll(d core.Device) (model, tea.Cmd) {
	var all []core.InstalledApp
	var names []string
	for _, a := range m.appsOn() {
		if a.Refreshable() {
			all, names = append(all, a), append(names, a.Label)
		}
	}
	switch len(all) {
	case 0:
		m.toast = &toast{cat: catNative, text: "Every app here has this version's runtime already"}
		return m, nil
	case 1:
		return m.askRefresh(d, all[0], "", nil)
	}
	several := fmt.Sprintf("%d apps", len(all))
	m.dlg = &dialog{cat: catNeeds, mark: block, title: "Refresh " + several + "?",
		text: []string{strings.Join(names, ", ") + ".", "They get the runtime of arm32on64 " + Version + ". Their data and their settings stay."},
		yes:  "Refresh", ok: func(m model) (model, tea.Cmd) {
			m.dlg = nil
			m.wiz = wizard{job: jobRefresh, dir: m.wiz.dir, settings: defaults(), to: target{dev: d, chosen: true}, all: all, info: core.ApkInfo{Label: several}}
			m.screen = scrWizard
			return m.startRun()
		}}
	return m, nil
}

// refreshAll refreshes apps one after the other, each a step under its name.
// One that fails keeps no other from its turn.
func refreshAll(ctx context.Context, svc core.Service, r *runState, all []core.InstalledApp) runDoneMsg {
	end := runDoneMsg{run: r}
	var failed []error
	for i, a := range all {
		if err := ctx.Err(); err != nil {
			// Stopped: this one and what comes after it stay as they were, as do the ones that failed.
			end.rest, end.err = append(end.rest, all[i:]...), err
			return end
		}
		name := a.Label
		if slices.ContainsFunc(all, func(o core.InstalledApp) bool { return o.Label == a.Label && o.Package != a.Package }) {
			name += " (" + a.Package + ")"
		}
		r.record(core.Step{Name: name})
		res, err := svc.Refresh(ctx, r.serial, a.Package, nil, func(s core.Step) {
			// What the device asks is said under the app it is about.
			r.record(core.Step{Name: name, Asks: s.Asks})
		})
		if key := res.Pack.NewKey; key != "" {
			end.res.Pack.NewKey = key
		}
		if err != nil && ctx.Err() != nil {
			end.rest, end.err = append(end.rest, all[i:]...), err
			return end
		}
		if err != nil {
			failed, end.rest = append(failed, fmt.Errorf("%s: %w", name, err)), append(end.rest, a)
			continue
		}
		r.record(core.Step{Name: name, Done: 1, Total: 1})
	}
	if len(failed) > 0 {
		end.err = errors.Join(failed...)
		if done := len(all) - len(failed); done > 0 {
			end.err = fmt.Errorf("%d of %d done. %w", done, len(all), end.err)
		}
	}
	return end
}

// aboutData reports whether a step is one of an app's data on its new phone:
// the app itself is there by then.
func aboutData(s core.Step) bool {
	return s.Name == "Putting the data in" || s.Name == "Copying folders" || s.Name == "Putting it in place" || s.Name == core.ClearStep
}

// whereTo says between which places the work goes, under its title.
func (m model) whereTo() string {
	r := m.wiz.run
	switch m.deed() {
	case deedMove:
		return "from " + m.nameOf(m.wiz.from) + " to " + r.device
	case deedSave:
		return "from " + m.nameOf(m.wiz.from) + " into a file"
	case deedInstall, deedRestore, deedRefresh:
		return "on " + r.device
	}
	if r.serial != "" {
		return "for " + r.device
	}
	return "into a file"
}

// waits says where the person is waited for: with two phones, on which.
func (m model) waits() string {
	if m.wiz.job != jobMove {
		return waitsForYou
	}
	if m.lastStep().Name == "Installing" {
		return "Waiting for you on " + m.wiz.run.device
	}
	return "Waiting for you on " + m.nameOf(m.wiz.from)
}

// dataStopWords say what stopping the work now leaves of an app with its
// data, or of one that gets a new runtime; "" for other work.
func (m model) dataStopWords() string {
	// What was copied is cleared away by then, and what that leaves is said below.
	if s := m.lastStep(); s.Ends && s.Name != core.ClearStep {
		return "The rest goes in place first, so that nothing stays halfway."
	}
	switch m.deed() {
	case deedSave:
		return "No backup is kept."
	case deedRefresh:
		if len(m.wiz.all) > 0 {
			return "The apps that are done keep the new runtime, and the others stay as they were."
		}
		return "The app stays as it was."
	case deedMove, deedRestore:
		switch {
		case m.onDevice() && m.keepsData():
			return "The app stays, with the data it had there."
		case m.onDevice():
			return "The app stays, without its data."
		}
		return "Nothing is installed."
	}
	return ""
}

// keepsData reports whether the app was on the phone before, and has the data
// it had: while the new data is copied, and where that did not get there.
func (m model) keepsData() bool {
	if s := m.lastStep(); aboutData(s) {
		return s.Keeps
	}
	return m.wiz.res.Updated
}

// savedOf is what came of the app's data: of the backup written, or of the
// one put on the device.
func (w wizard) savedOf() core.Saved {
	if w.saved.Path != "" {
		return w.saved.Saved
	}
	return w.back.Saved
}

// cameAlong says what came along with the app, and what did not: the lines
// of the done page between its heading and what packing changed.
func (m model) cameAlong(w int) []string {
	t, s := m.th, m.wiz.savedOf()
	line := func(mark, say string) (out []string) {
		for i, l := range wrap(capital(clean(say)), w-2) {
			lead := mark + " "
			if i > 0 {
				lead = "  "
			}
			out = append(out, lead+fg(t.ink).Render(l))
		}
		return out
	}
	tick := fg(t.cat[catNative]).Render("✓")
	lines := []string{"", bold(t.ink).Render("What came along")}
	if s.App {
		lines = append(lines, line(tick, "the app, version "+s.VersionName)...)
	}
	// Of a restore, what was put in place: a backup that someone else made may say anything of itself. Counted as the
	// backup counts it, the folders' files apart.
	files, bytes, folders, folderFiles, folderBytes := s.Files, s.Bytes, s.Folders, s.FolderFiles, s.FolderBytes
	if m.wiz.saved.Path == "" {
		r := m.wiz.back
		files, bytes, folders, folderFiles, folderBytes = r.Files, r.Bytes, r.Folders, r.FolderFiles, r.FolderBytes
	}
	if files > 0 {
		lines = append(lines, line(tick, fmt.Sprintf("%s of data in %s", humanSize(bytes), plural(int(files), "file", "files")))...)
	}
	for _, f := range folders {
		say := "the folder " + f + " in the shared storage"
		// The files of one folder with it, of several after them.
		if folderFiles > 0 && len(folders) == 1 {
			say += fmt.Sprintf(", %s in %s", humanSize(folderBytes), plural(int(folderFiles), "file", "files"))
		}
		lines = append(lines, line(tick, say)...)
	}
	if folderFiles > 0 && len(folders) > 1 {
		lines = append(lines, line(tick, fmt.Sprintf("%s in %s in those folders", humanSize(folderBytes), plural(int(folderFiles), "file", "files")))...)
	}
	if m.wiz.back.Storage {
		lines = append(lines, line(tick, core.StorageForFolders)...)
	}
	for _, miss := range s.Missing {
		lines = append(lines, line(fg(t.cat[catWarn]).Render("!"), "not "+miss)...)
	}
	for _, n := range m.wiz.back.Notes {
		lines = append(lines, line(fg(t.cat[catWarn]).Render("!"), n)...)
	}
	return lines
}

// backupFacts are what the app page says of a backup: when it was made, what
// is in it and what is not.
func (m model) backupFacts(w int) []string {
	t, b := m.th, m.wiz.info.Backup
	what := "the app and its data"
	switch {
	case !b.App:
		what = "its data alone"
	case b.Files == 0 && b.FolderFiles == 0:
		what = "the app, without data"
	}
	pairs := [][2]string{{"Made", b.Created.Local().Format("2 January 2006, 15:04")}, {"Holds", what}}
	if b.Files > 0 {
		pairs = append(pairs, [2]string{"Data", humanSize(b.Bytes) + " " + sep() + " " + plural(int(b.Files), "file", "files")})
	}
	if len(b.Folders) > 0 {
		// Their files apart from the data's, as a restore counts them.
		say := strings.Join(b.Folders, ", ")
		if b.FolderFiles > 0 {
			say += " " + sep() + " " + humanSize(b.FolderBytes) + " " + sep() + " " + plural(int(b.FolderFiles), "file", "files")
		}
		pairs = append(pairs, [2]string{"Folders", say})
	}
	pairs = append(pairs, [2]string{"From", middle(m.tilde(m.wiz.path), w-12)})
	lines := m.facts(w, pairs...)
	if len(b.Missing) == 0 {
		return lines
	}
	lines = append(lines, "", bold(t.ink).Render("What is not in it"))
	for _, miss := range b.Missing {
		for i, l := range wrap(capital(clean(miss)), w-2) {
			lead := fg(t.cat[catWarn]).Render("!") + " "
			if i > 0 {
				lead = "  "
			}
			lines = append(lines, lead+fg(t.ink).Render(l))
		}
	}
	return lines
}

// moveFailure is why a move failed, without the command that goes on from its
// backup: the page says where that is, and trying again here does it.
func moveFailure(err error) error {
	if kept := (*core.KeptError)(nil); errors.As(err, &kept) {
		return kept.Err
	}
	return err
}

// isBackup reports whether a file is named as backups are.
func isBackup(name string) bool { return strings.HasSuffix(strings.ToLower(name), ".backup.zip") }

// maybeBackup reports whether a file may be a backup under another name,
// which only reading it tells.
func maybeBackup(name string) bool { return strings.EqualFold(filepath.Ext(name), ".zip") }

// otherPublisher is the error of an install that waits for the person's word
// on the other publisher of the app there, or nil.
func otherPublisher(err error) *core.PublisherError {
	var e *core.PublisherError
	if errors.As(err, &e) {
		return e
	}
	return nil
}

// replaceable is the error of a restore that waits for the person's word on
// the data there, or nil.
func replaceable(err error) *core.HasDataError {
	var has *core.HasDataError
	if errors.As(err, &has) {
		return has
	}
	return nil
}
