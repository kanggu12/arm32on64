package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// wizStep is a page of the pack wizard.
type wizStep int

const (
	wFrom     wizStep = iota // choose the phone an app is taken from
	wApps                    // choose the app there
	wFile                    // choose the app file
	wApp                     // what the app is, and whether it needs packing
	wDevice                  // where it goes: a device, or only a file
	wSettings                // the settings packed into it
	wPacking                 // the work, step by step
	wDone                    // what was done, and what to do next
)

// stepNames are the pages' names, on the rail and in the header.
var stepNames = []string{"From", "The app", "File", "The app", "Device", "Settings", "Packing", "Done"}

// The pages an app goes through: every one, or without the settings where
// none applies: a file installed as it is, and a device that runs the app's
// 32-bit code itself. An app taken from a phone is chosen there, and a new
// runtime for a packed one is nothing but the work.
var (
	fullRoute    = []wizStep{wFile, wApp, wDevice, wSettings, wPacking, wDone}
	plainRoute   = []wizStep{wFile, wApp, wDevice, wPacking, wDone}
	moveRoute    = []wizStep{wFrom, wApps, wDevice, wPacking, wDone}
	refreshRoute = []wizStep{wPacking, wDone}
)

// route is the pages the chosen file goes through.
func (m model) route() []wizStep {
	switch {
	case m.wiz.job == jobMove:
		return moveRoute
	case m.wiz.job == jobRefresh:
		return refreshRoute
	case m.going() == goesPacked:
		return fullRoute
	}
	return plainRoute
}

// at is where on the route the open page is.
func (m model) at() int {
	for i, s := range m.route() {
		if s == m.wiz.step {
			return i
		}
	}
	return 0
}

// target is where the app goes: a device or only a file, or neither while
// nothing is chosen. It holds the device itself, not its place in the
// list: the list is read again while the wizard is open, and another
// device may stand in that place then.
type target struct {
	dev  core.Device // the device, as last read
	file bool        // only a file, for no device
	// chosen is set once the person has chosen it. Until then it is a
	// suggestion, and the devices read next may make a better one.
	chosen bool
	// gone is set when the device chosen went away: nothing is suggested in
	// its place.
	gone bool
}

// none reports whether nothing is chosen or suggested yet.
func (t target) none() bool { return !t.file && t.dev.Serial == "" }

// wizard is the pack wizard's state.
type wizard struct {
	job  job
	step wizStep

	// The pages of an app on a phone: the phone, the apps read on it and on
	// which that was, the reading while it goes on, why it failed, and the
	// selected app, with how much of its data and which folders come along.
	from    core.Device
	found   []core.PhoneApp
	foundOn string
	// renewed is the app that a refresh just made ready to be taken: selected
	// once the phone's apps are read.
	renewed string
	scan    *runState
	scanErr error
	pick    int
	data    core.DataAccess
	folders []string

	// after are the changed settings that go into an app once it is refreshed,
	// and all the apps to refresh where they are several.
	after core.Settings
	all   []core.InstalledApp

	// The file page: the folder, what it shows, the selected row, and how
	// many names it leaves out.
	dir     string
	want    string // the folder asked for last, until it is read
	entries []fileEntry
	hidden  int
	sel     int

	// at is how far the open page is scrolled, where it is longer than its
	// room.
	at int

	// The app page: the app, and what packing it would do with the device
	// and the settings chosen, which planFor names.
	path       string
	inspecting bool
	info       core.ApkInfo
	planning   bool
	planFor    string
	plan       core.PackPlan
	planErr    error

	// The device page: where the app goes.
	to target

	// The settings page. tile is the setting the arrows are on, or one past
	// the last for the button under them.
	settings core.Settings
	tile     int
	sheet    *sheet

	// The packing and done pages.
	run    *runState
	res    core.InstallResult
	runErr error
	action int
	// back and saved are what came of an app's data, on a phone and in a
	// file. left is the backup of a move that did not come to its end, which
	// trying again goes on from; replace, that data on the phone may go.
	back    core.RestoreResult
	saved   core.BackupResult
	left    string
	replace bool
	// other is that the app may go over a packed app made from another publisher's app, as the person said.
	other bool
	kept  string // where a copy of the new key was saved from the done page
}

// The wizard's layout: from this size a rail of the steps and a raised
// panel; below it the page alone, the steps as the bar under the header.
const (
	wideWizard     = 98
	wideWizardRows = 22
)

// openWizard opens the wizard on its first page, in the folder it last
// read, the device selected on the home screen as where the app goes.
func (m model) openWizard() (tea.Model, tea.Cmd) {
	dir := m.wiz.dir
	if dir == "" {
		dir = m.fs.start()
	}
	m.wiz = wizard{step: wFile, dir: dir, settings: defaults()}
	m.wiz.to = m.suggest()
	m.screen = scrWizard
	return m.readFolder(dir, "")
}

// suggest is where a new pack goes unless the person chooses: the device
// they selected on the home screen when it is ready, else the first that needs
// arm32on64, else the first ready one, else only a file. While a device may
// still turn out to be the one that needs it, none of the last two is
// suggested, and nothing at all while that is open for the selected one.
func (m model) suggest() target {
	if d, ok := m.device(); ok && m.picked {
		switch {
		case m.canGo(target{dev: d}):
			return target{dev: d}
		case m.undecided(d):
			return target{}
		}
	}
	var rest target
	open := m.asking
	for _, d := range m.targets() {
		switch {
		case !m.canGo(d):
			open = open || m.undecided(d.dev)
		case !d.file && !d.dev.Supports32:
			return d
		case rest.none():
			// The file is the last of them.
			rest = d
		}
	}
	if open {
		return target{}
	}
	return rest
}

// packable reports whether there is anything to pack in the chosen file;
// until it is read there may be.
func (m model) packable() bool {
	return !m.fileKnown() || needsPacking(m.wiz.info)
}

// keepable reports whether the app can go into a file alone: packed, or with
// its data from the phone it is on.
func (m model) keepable() bool { return m.wiz.job == jobMove || m.packable() }

// targets are the device page's rows: each device but the one the app is
// taken from, then only a file, which is no choice for an app that needs no
// packing.
func (m model) targets() []target {
	var out []target
	for _, d := range m.devices {
		if m.wiz.job != jobMove || d.Serial != m.wiz.from.Serial {
			out = append(out, target{dev: d})
		}
	}
	if m.keepable() {
		out = append(out, target{file: true})
	}
	return out
}

// chosenRow is the device page's row of what is chosen, or -1.
func (m model) chosenRow() int {
	for i, t := range m.targets() {
		if !m.wiz.to.none() && t.file == m.wiz.to.file && t.dev.Serial == m.wiz.to.dev.Serial {
			return i
		}
	}
	return -1
}

// canGo reports whether the app can go there now: a device that is
// connected, ready and runs it, or only a file, where there is something to
// pack.
func (m model) canGo(t target) bool {
	if t.file {
		return m.keepable()
	}
	d, ok := m.deviceBySerial(t.dev.Serial)
	if m.wiz.job == jobMove && d.Serial == m.wiz.from.Serial {
		return false
	}
	return ok && m.goingTo(d).going != goesNowhere
}

// chooseAny reports whether the device page has a row that can be chosen.
func (m model) chooseAny() bool { return slices.ContainsFunc(m.targets(), m.canGo) }

// moveChoice chooses the next row of the device page that can be chosen,
// down or up from the chosen one.
func (m model) moveChoice(by int) model {
	rows, i := m.targets(), m.chosenRow()
	if i < 0 && by < 0 {
		// Nothing is chosen: up starts from the last row, as down does from
		// the first.
		i = len(rows)
	}
	for i += by; i >= 0 && i < len(rows); i += by {
		if m.canGo(rows[i]) {
			return m.choose(rows[i])
		}
	}
	return m
}

// choose chooses where the app goes.
func (m model) choose(t target) model {
	m.wiz.to = t
	m.wiz.to.chosen = true
	return m
}

// retarget holds where the app goes to the devices just read. What was only
// suggested is suggested anew; a chosen device that is gone or not ready any
// more leaves nothing chosen, and the wizard on the device page, rather than
// the app on another device.
func (m model) retarget() (model, tea.Cmd) {
	w := &m.wiz
	open := m.screen == scrWizard || (m.screen == scrHelp && m.helpFrom == scrWizard)
	// A pack under way and one that has ended keep the device they had, and
	// so does one about to start when the devices could not be read: the
	// install says what is wrong with it.
	if !open || w.step >= wPacking || (m.err != nil && w.step == wSettings) {
		return m, nil
	}
	m = m.recheckFrom()
	w = &m.wiz
	switch d, there := m.deviceBySerial(w.to.dev.Serial); {
	case w.to.file && w.to.chosen:
	case w.to.gone:
	case !w.to.chosen && !w.to.file && w.step == wDevice && m.canGo(w.to):
		// On the page it is chosen on, a suggestion does not change under
		// the person's hands.
		w.to.dev = d
	case !w.to.chosen || m.err != nil || (w.step < wDevice && !ready(d)):
		w.to = m.suggest()
	case ready(d):
		w.to.dev = d
	default:
		why := " is not connected any more"
		if there {
			why = " is not ready any more"
		}
		m.toast = &toast{cat: catWarn, text: m.nameOf(w.to.dev) + why}
		w.to, w.step, w.sheet = target{gone: true}, wDevice, nil
	}
	if w.step == wApp && !w.inspecting {
		// The app page says what packing does for that device.
		return m.replan()
	}
	return m, nil
}

// readFolder lists a folder; sel names the row to select once read.
func (m model) readFolder(dir, sel string) (model, tea.Cmd) {
	m.wiz.want = dir
	fs := m.fs
	return m, func() tea.Msg {
		entries, err := fs.readDir(dir)
		return folderMsg{dir: dir, entries: entries, err: err, sel: sel}
	}
}

// gotFolder shows a folder read, its parent first, the first app file
// selected or the one named. Only the folder asked for last is shown: a
// slow one may answer after the person went elsewhere.
func (m model) gotFolder(msg folderMsg) model {
	if msg.dir != m.wiz.want {
		return m
	}
	m.wiz.want = ""
	if msg.err != nil && (m.screen != scrWizard || m.wiz.step != wFile) {
		// Nobody is looking at folders any more.
		return m
	}
	if msg.err != nil {
		return m.tell(errorBox("Could not open "+m.tilde(msg.dir), msg.err))
	}
	shown, hidden := listing(msg.entries)
	if parent := m.fs.paths().dir(msg.dir); parent != msg.dir {
		shown = append([]fileEntry{{name: "..", dir: true}}, shown...)
	}
	m.wiz.dir, m.wiz.entries, m.wiz.hidden, m.wiz.sel = msg.dir, shown, hidden, 0
	for i, e := range shown {
		if msg.sel != "" && e.name == msg.sel {
			m.wiz.sel = i
			return m
		}
	}
	if msg.sel == "" {
		for i, e := range shown {
			if !e.dir {
				m.wiz.sel = i
				break
			}
		}
	}
	return m
}

// inspect reads the chosen app file.
func (m model) inspect(path string) (model, tea.Cmd) {
	m.wiz.path, m.wiz.inspecting, m.wiz.step, m.wiz.at = path, true, wApp, 0
	ctx, svc := m.ctx, m.svc
	return m, func() tea.Msg {
		info, err := svc.Inspect(ctx, path)
		return inspectMsg{path: path, info: info, err: err}
	}
}

// fileName is the chosen app file's name.
func (m model) fileName() string { return m.fs.paths().base(m.wiz.path) }

// forget gives up on an app file or a phone's apps still being read, whose
// page is left: what the reading answers then is for nobody.
func (m model) forget() model {
	if m.finding() {
		m.wiz.scan.cancel()
		m.wiz.scan = nil
	}
	if m.wiz.inspecting {
		m.wiz.path, m.wiz.inspecting = "", false
	}
	return m
}

// gotInspect shows what the app is; a file that is not one goes back to the
// file page, with a box that says why.
func (m model) gotInspect(msg inspectMsg) (model, tea.Cmd) {
	if msg.path != m.wiz.path || !m.wiz.inspecting {
		return m, nil
	}
	m.wiz.inspecting = false
	if msg.err != nil {
		m.wiz.step = wFile
		return m.tell(errorBox("Could not read "+m.fileName(), msg.err, m.fileName())), nil
	}
	m.wiz.info = msg.info
	// As for an app on a device: its own words, made plain.
	info := &m.wiz.info
	info.Label, info.Package, info.VersionName = clean(info.Label), clean(info.Package), clean(info.VersionName)
	m.wiz.planFor = ""
	// Where the app goes was decided before it was known what it is.
	if !m.canGo(m.wiz.to) {
		m.wiz.to = m.suggest()
	}
	return m.replan()
}

// packOptions are the pack's options as the wizard stands: the app file,
// every setting the settings page shows, and the device's build.
func (m model) packOptions() core.PackOptions {
	w := m.wiz
	set := core.Settings{}
	for _, c := range shownSettings(true, w.info.Engine) {
		set[c.key] = valueOf(w.settings, c)
	}
	opts := core.PackOptions{Input: w.path, Settings: set, OtherPublisher: w.other}
	// Only packing makes the phones' build, the service's own choice, and a
	// device without 64-bit code gets that too: it runs the app's own code.
	if d := w.to.dev; !w.to.file && d.Serial != "" {
		if opts.HostABI = d.PackABI; opts.HostABI == "" {
			opts.HostABI = "arm64-v8a"
		}
		// The plan signs it as the install there will.
		opts.Device = d.Serial
	}
	return opts
}

// replan asks the service what packing would do, when the app gets packed
// and the choices it depends on changed since it last asked.
func (m model) replan() (model, tea.Cmd) {
	if m.asIs() || !needsPacking(m.wiz.info) {
		return m, nil
	}
	opts := m.packOptions()
	key := opts.Input + "|" + opts.HostABI + "|" + opts.Device + "|" + opts.Settings[core.KeyRaiseTarget]
	if key == m.wiz.planFor {
		return m, nil
	}
	m.wiz.planFor, m.wiz.planning = key, true
	ctx, svc := m.ctx, m.svc
	return m, func() tea.Msg {
		plan, err := svc.Plan(ctx, opts)
		return planMsg{key: key, plan: plan, err: err}
	}
}

// gotPlan keeps what packing would do, if it answers the latest question.
func (m model) gotPlan(msg planMsg) model {
	if msg.key != m.wiz.planFor {
		return m
	}
	m.wiz.planning, m.wiz.plan, m.wiz.planErr = false, msg.plan, msg.err
	return m
}

// needsPacking reports whether packing the app does anything, by the
// verdict the command line goes by too, and for one that an older version
// packed.
func needsPacking(info core.ApkInfo) bool {
	v, _ := info.Verdict()
	return v == core.NeedsPacking || renews(info)
}

// runsAsIs reports whether the app file is one to install as it is. One that
// cannot be packed is neither.
func runsAsIs(info core.ApkInfo) bool {
	v, _ := info.Verdict()
	return v == core.RunsAsIs || v == core.PackedBefore && !renews(info)
}

// deadEnd reports whether the app page leads only to another file: the app
// cannot be packed, or the packer has said that it will not.
func (m model) deadEnd() bool {
	v, _ := m.wiz.info.Verdict()
	return v == core.CannotPack || (!m.asIs() && !m.restoring() && !m.wiz.planning && m.wiz.planErr != nil)
}

// startRun does the work: it packs the app, and installs it on the device
// chosen, or what else the wizard was opened for.
func (m model) startRun() (model, tea.Cmd) {
	w := &m.wiz
	ctx, cancel := context.WithCancel(m.ctx)
	r := newRun(cancel)
	r.going = m.going()
	if !w.to.file {
		r.serial, r.device = w.to.dev.Serial, m.nameOf(w.to.dev)
	}
	// Every setting the page shows, so the packed app holds what was seen;
	// a file installed as it is takes none.
	opts := m.packOptions()
	if m.asIs() {
		opts = core.PackOptions{Input: w.path, AsIs: true}
	}
	svc := m.svc
	work := m.dataWork(ctx, r)
	if work == nil {
		work = func() runDoneMsg {
			if r.serial == "" {
				res, err := svc.Pack(ctx, opts, r.record)
				return runDoneMsg{run: r, res: core.InstallResult{Pack: res}, err: err}
			}
			res, err := svc.Install(ctx, r.serial, opts, r.record)
			return runDoneMsg{run: r, res: res, err: err}
		}
	}
	w.run, w.step, w.res, w.runErr, w.action = r, wPacking, core.InstallResult{}, nil, 0
	w.back, w.saved, w.replace, w.other = core.RestoreResult{}, core.BackupResult{}, false, false
	return m.begin(r, work)
}

// begin starts work that says how far it is, and waits for its first word.
func (m model) begin(r *runState, work func() runDoneMsg) (model, tea.Cmd) {
	guarded := func() (d runDoneMsg) {
		defer close(r.over)
		// The screen's own loop gives the terminal back when something in
		// it breaks; the work runs beside it, where a break would end the
		// program with the terminal left as it is. It ends the work alone.
		defer func() {
			if p := recover(); p != nil {
				d = runDoneMsg{run: r, err: fmt.Errorf("arm32on64 itself went wrong here, not the app: %v", p)}
			}
		}()
		d = work()
		if half := (*core.UnfinishedError)(nil); errors.As(d.err, &half) {
			r.halfway = d.err
		}
		return d
	}
	if m.still {
		// A snapshot: the work runs inside the command, and a service that
		// stops it part way leaves the frame under way.
		return m, func() tea.Msg {
			d := guarded()
			p := progressMsg{run: r, steps: r.snapshot()}
			if !errors.Is(d.err, errStillRunning) {
				p.then = &d
			}
			return p
		}
	}
	go func() { r.done <- guarded() }()
	return m, r.wait()
}

// gotProgress shows how far the pack has gone, and its end when it comes.
func (m model) gotProgress(msg progressMsg) (tea.Model, tea.Cmd) {
	if msg.run != nil && msg.run == m.wiz.scan {
		return m.gotFound(msg)
	}
	r := m.wiz.run
	if msg.run != r || r == nil {
		return m, nil
	}
	r.steps = msg.steps
	if m.dlg != nil && m.dlg.run == r {
		// An open question whether to stop: what stopping leaves changes
		// with the step, and there is nothing to stop once it has ended.
		m.dlg.text = []string{m.stopWords()}
		if msg.then != nil {
			m.dlg = nil
		}
	}
	if msg.then == nil {
		if m.still {
			return m, nil
		}
		return m, r.wait()
	}
	r.ended = true
	r.cancel()
	if m.quitting {
		return m, tea.Quit
	}
	w, end := &m.wiz, msg.then
	if has := replaceable(end.err); has != nil {
		// Nothing was done yet: the person says whether it may be.
		w.step, w.left = wDevice, cmp.Or(end.left, w.left)
		return m.askReplace(has), nil
	}
	if other := otherPublisher(end.err); other != nil {
		// The same: nothing was changed on the phone.
		w.step, w.left = wDevice, cmp.Or(end.left, w.left)
		return m.askOtherPublisher(other), nil
	}
	w.step, w.res, w.runErr, w.action, w.at = wDone, end.res, end.err, 0, 0
	w.back, w.saved = end.back, end.saved
	if end.back.Install != nil {
		w.res = *end.back.Install
	}
	if end.left != "" {
		w.left = end.left
	}
	if len(end.rest) > 0 {
		// Trying again takes the ones that are left.
		w.all, w.info.Label = end.rest, plural(len(end.rest), "app", "apps")
	}
	if r.serial != "" {
		// Read the device again, however it ended: what failed or was
		// stopped after the install leaves the app there too.
		return m.reload()
	}
	return m, nil
}

// keepKey is the done page's offer to keep a copy of a key just made.
const keepKey = "Keep a copy of the key"

// doneActions are what the done page offers next.
func (m model) doneActions() []string {
	w := m.wiz
	var out []string
	// Offered the one time the key was made, when nothing holds a copy yet:
	// also when the pack or the install it was made for failed.
	keep := func() {
		if w.res.Pack.NewKey != "" {
			out = append(out, keepKey)
		}
	}
	if w.runErr != nil {
		out = append(out, "Try again")
		if slices.Contains(m.route(), wSettings) {
			out = append(out, "Change settings")
		}
		keep()
		return append(out, "Back to devices")
	}
	if w.job == jobRefresh && w.from.Serial != "" {
		// What the refresh was for.
		out = append(out, "Move the app")
	}
	if w.run != nil && w.run.serial != "" && len(w.all) == 0 {
		out = append(out, "Start the app")
	}
	// An install keeps no packed file: the service packs it aside.
	if m.open != nil && w.res.Pack.Output != "" {
		out = append(out, "Show the packed file")
	}
	if m.open != nil && w.saved.Path != "" {
		out = append(out, "Show the backup")
	}
	keep()
	switch w.job {
	case jobMove:
		out = append(out, "Take another app")
	case jobPack:
		out = append(out, "Pack another app")
	}
	return append(out, "Back to devices")
}

// wizardKey takes a key in the wizard.
func (m model) wizardKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	w := &m.wiz
	key := keyName(k)
	if w.sheet != nil {
		return m.sheetKey(k, w.settings, func(m *model) *sheet { return m.wiz.sheet }, func(m *model, v string) {
			m.wiz.settings[m.wiz.sheet.set.key] = v
			m.wiz.sheet = m.wiz.sheet.over
		}, func(m *model, sh *sheet) { m.wiz.sheet = sh })
	}
	// Leaving: while a pack runs it asks first.
	switch key {
	case "q":
		return m.quit()
	case "?":
		return m.help()
	case "esc":
		if r := w.run; r != nil && !r.ended {
			if r.stopping {
				// Asked and answered: it ends once it has cleaned up.
				return m, nil
			}
			m.dlg = &dialog{cat: catWarn, mark: "?", title: "Stop " + m.doing() + "?",
				text: []string{m.stopWords()}, run: r, yes: "Stop",
				ok: func(m model) (model, tea.Cmd) { r.stop(); m.dlg = nil; return m, nil }}
			return m, nil
		}
		m.screen = scrHome
		m = m.forget().selectInstalled()
		return m, nil
	}
	switch w.step {
	case wFrom:
		return m.fromKey(key)
	case wApps:
		return m.appsKey(key)
	case wFile:
		return m.fileKey(key)
	case wApp:
		switch key {
		case "enter":
			switch {
			case w.inspecting:
				return m, nil
			case m.deadEnd():
				w.step = wFile
			default:
				w.step = wDevice
			}
		case "backspace", "left", "shift+tab":
			w.step = wFile
			m = m.forget()
		default:
			h := m.wizardPageHeight()
			w.at = scrolled(key, w.at, len(m.appPage(m.wizardPageWidth(), h)), h)
		}
	case wDevice:
		switch key {
		case "up":
			return m.moveChoice(-1), nil
		case "down":
			return m.moveChoice(1), nil
		case "enter":
			if !m.canGo(w.to) {
				return m, nil
			}
			// Going on chooses what was suggested.
			m = m.choose(w.to)
			if !slices.Contains(m.route(), wSettings) {
				return m.startRun()
			}
			// ⏎ is the way forward here too: the button is chosen.
			m.wiz.step, m.wiz.tile = wSettings, len(m.packTiles())
		case "r":
			return m.reload()
		case "backspace", "left", "shift+tab":
			if w.job == jobMove {
				w.step = wApps
				return m, nil
			}
			// The device chosen may change what packing does: ask again.
			w.step, w.at = wApp, 0
			return m.replan()
		}
	case wSettings:
		list, g := m.packTiles(), m.packGrid()
		// The button is one more place, under the last row of settings.
		button := len(list)
		last := (button - 1) / g.cols * g.cols
		switch key {
		case "up":
			if w.tile == button {
				w.tile = last
			} else {
				w.tile = g.move(w.tile, button, 0, -1)
			}
		case "down":
			if w.tile >= last {
				w.tile = button
			} else {
				w.tile = g.move(w.tile, button, 0, 1)
			}
		case "left":
			w.tile = max(0, w.tile-1)
		case "right":
			w.tile = min(button, w.tile+1)
		case "enter", "space":
			if w.tile == button {
				return m.startRun()
			}
			w.sheet = sheetFor(list[w.tile], w.settings)
		case "p":
			return m.startRun()
		case "backspace", "shift+tab":
			w.step = wDevice
		}
	case wDone:
		acts := m.doneActions()
		switch key {
		case "up":
			w.action = max(0, w.action-1)
		case "down":
			w.action = min(len(acts)-1, w.action+1)
		case "enter":
			return m.doneAction(acts[w.action])
		case "pgup", "pgdown":
			room := m.doneRoom(m.wizardPageHeight())
			w.at = scrolled(key, w.at, len(m.doneText(m.wizardPageWidth(), room)), room)
		}
	}
	return m, nil
}

// fileKey takes a key on the file page.
func (m model) fileKey(key string) (tea.Model, tea.Cmd) {
	w, paths := &m.wiz, m.fs.paths()
	switch key {
	case "up":
		w.sel = max(0, w.sel-1)
	case "down":
		w.sel = min(len(w.entries)-1, w.sel+1)
	case "pgup":
		w.sel = max(0, w.sel-10)
	case "pgdown":
		w.sel = min(len(w.entries)-1, w.sel+10)
	case "left", "backspace":
		if parent := paths.dir(w.dir); parent != w.dir {
			return m.readFolder(parent, paths.base(w.dir))
		}
	case "~":
		if h := m.fs.home(); h != "" {
			return m.readFolder(h, "")
		}
	case "/":
		m.dlg = m.pathBox()
	case "enter", "right":
		if w.sel < 0 || w.sel >= len(w.entries) {
			return m, nil
		}
		e := w.entries[w.sel]
		switch {
		case e.name == "..":
			return m.readFolder(paths.dir(w.dir), paths.base(w.dir))
		case e.dir:
			return m.readFolder(paths.join(w.dir, e.name), "")
		case key == "enter":
			return m.inspect(paths.join(w.dir, e.name))
		}
	}
	return m, nil
}

// pathBox asks for a path to go to: a folder opens, an app file is chosen.
func (m model) pathBox() *dialog {
	home, paths := m.fs.home(), m.fs.paths()
	f := field{label: "Path", hint: "~/Downloads/app.apk", value: []rune(m.tilde(m.wiz.dir) + paths.sep), paths: &paths}
	return &dialog{cat: catNeeds, mark: block, title: "Go to a folder or an app file", fields: []field{f}, yes: "Go",
		ok: func(m model) (model, tea.Cmd) {
			p := paths.untilde(bare(m.dlg.fields[0].text()), home)
			if p == "" {
				m.dlg.err = "Type a path first."
				return m, nil
			}
			if !paths.isAbs(p) {
				p = paths.join(m.wiz.dir, p)
			}
			e, err := m.fs.stat(p)
			switch {
			case err != nil:
				m.dlg.err = "Nothing is at " + m.tilde(p) + "."
				return m, nil
			case e.dir:
				m.dlg = nil
				return m.readFolder(paths.clean(p), "")
			case appKind(p) == "" && !maybeBackup(p):
				m.dlg.err = "That is not an app file: choose an .apk, .apks, .xapk or .apkm, or a backup."
				return m, nil
			}
			m.dlg = nil
			// Its folder too, with the file selected: the file page then
			// shows where it is when the person comes back to it.
			m, folder := m.readFolder(paths.dir(p), paths.base(p))
			m, inspect := m.inspect(p)
			return m, tea.Batch(folder, inspect)
		}}
}

// selectInstalled selects the app this wizard packed, on the device it was
// for, where that device has it: what people come back to the home screen
// for. A file installed as it is is not listed and leaves the selection.
func (m model) selectInstalled() model {
	w := m.wiz
	if w.step != wDone || w.run == nil {
		return m
	}
	p := place{serial: w.run.serial, pkg: w.info.Package}
	if next, ok := m.sel(p); ok {
		m = next
		m.focus = 1
	}
	if m.loading {
		// The device is being read for it now.
		m.land = p
	}
	return m
}

// doneAction does what the done page's chosen action says.
func (m model) doneAction(act string) (tea.Model, tea.Cmd) {
	w := &m.wiz
	switch act {
	case "Start the app":
		info := w.res.Pack.Info
		return m.startApp(w.run.serial, core.InstalledApp{Label: clean(info.Label), Package: info.Package})
	case "Show the packed file":
		out := w.res.Pack.Output
		open, dir := m.open, m.fs.paths().dir
		return m, func() tea.Msg { return openedMsg{path: out, err: open(dir(out))} }
	case "Show the backup":
		out := w.saved.Path
		open, dir := m.open, m.fs.paths().dir
		return m, func() tea.Msg { return openedMsg{path: out, err: open(dir(out))} }
	case "Pack another app":
		return m.openWizard()
	case "Move the app":
		// On the same page as before, read again: its data comes along now.
		from, pkg := w.from, w.info.Package
		m.wiz = wizard{job: jobMove, dir: w.dir, settings: defaults(), from: from, renewed: pkg}
		m.wiz.to = m.suggest()
		return m.findApps()
	case "Take another app":
		// From the same phone, whose apps are read already.
		w.step, w.run, w.left = wApps, nil, ""
	case "Back to devices":
		m.screen = scrHome
		m = m.selectInstalled()
	case "Try again", "Change settings":
		if w.job == jobRefresh {
			// The service says it when the device is gone.
			return m.startRun()
		}
		// Back where the pack started from: the devices were read since it
		// ended, and the one it was for may be gone.
		w.step = wSettings
		m, cmd := m.retarget()
		if act == "Change settings" || m.wiz.step != wSettings {
			m.wiz.tile = 0
			return m, cmd
		}
		return m.startRun()
	case keepKey:
		// Over this page, which has the app to start under it.
		if !m.key.working {
			m.dlg = m.exportBox()
		}
	}
	return m, nil
}

// gotOpened says whether the folder opened.
func (m model) gotOpened(msg openedMsg) model {
	if msg.err != nil {
		d := errorBox("Could not open the folder", msg.err)
		d.path = msg.path
		return m.tell(d)
	}
	m.toast = &toast{cat: catNative, text: "Opened " + m.tilde(m.fs.paths().dir(msg.path))}
	return m
}

// sheetKey takes a key while a sheet is open: the arrows move along its
// choices, ⏎ sets the one they are on or opens the setting they are on, esc
// closes it as it was, onto the list it was opened from where there is one.
func (m model) sheetKey(k tea.KeyPressMsg, s core.Settings, get func(*model) *sheet, set func(*model, string), show func(*model, *sheet)) (tea.Model, tea.Cmd) {
	sh := get(&m)
	switch keyName(k) {
	case "up":
		sh.cur = max(0, sh.cur-1)
	case "down":
		sh.cur = min(sh.rows()-1, sh.cur+1)
	case "enter", "space":
		if sh.set.parts != nil {
			next := sheetFor(sh.set.parts[sh.cur], s)
			next.over = sh
			show(&m, next)
			return m, nil
		}
		set(&m, sh.set.choices[sh.cur].value)
	case "esc", "q", "backspace", "left":
		show(&m, sh.over)
	}
	return m, nil
}

// wizardWide reports whether the wizard has room for its rail and panel.
func (m model) wizardWide() bool { return m.width >= wideWizard && m.height >= wideWizardRows }

// railWidth is the rail's width: the longest step's name, its mark, and a
// cell on each side.
func railWidth() int {
	n := 0
	for _, s := range stepNames {
		n = max(n, lipgloss.Width(s))
	}
	// The work's step is named after what it does.
	for _, d := range deedWords {
		n = max(n, lipgloss.Width(d.doing)-2)
	}
	return n + 6
}

// wizardPageWidth is the width the open page is laid out in.
func (m model) wizardPageWidth() int {
	if m.wizardWide() {
		return m.width - 1 - railWidth() - 1 - 1 - 4
	}
	return m.width - 4
}

// wizardPageHeight is the rows the open page is laid out in.
func (m model) wizardPageHeight() int {
	// Under the header, the bar and a blank; above a blank and the keys.
	h := m.height - 3 - 2
	if m.wizardWide() {
		// The panel's blank first and last rows.
		h -= 2
	}
	if m.status() != "" {
		// What the last key did stands at the page's foot, a blank row over
		// it.
		h -= 2
	}
	return h
}

// wizardOrigin is the screen cell the page's first line starts at.
func (m model) wizardOrigin() (x, y int) {
	if m.wizardWide() {
		return 1 + railWidth() + 1 + 2, 4
	}
	return 2, 3
}

// wizardView draws the wizard: the header with the step on its right, the
// bar of the steps in place of the rule, then the rail and the panel or
// the page alone, and the keys.
func (m model) wizardView() string {
	t := m.th
	lines := []string{m.withStep(), " " + m.segments(m.width-2), ""}
	pw, ph := m.wizardPageWidth(), m.wizardPageHeight()
	page, keys, _ := m.wizardPage(pw, ph, m.wizardWide())
	// The blank row over the keys is nobody's.
	page = page[:min(len(page), ph)]
	if s := m.status(); s != "" {
		for len(page) <= ph {
			page = append(page, "")
		}
		// In line with the page: the status line's own margin goes.
		page = append(page, strings.TrimPrefix(s, " "))
	}
	if m.wizardWide() {
		rw := railWidth()
		panelW := m.width - 1 - rw - 1 - 1
		rail := m.rail(rw)
		cur := m.at()
		bodyH := m.height - len(lines) - 2
		for i := 0; i < bodyH; i++ {
			r := ""
			if i < len(rail) {
				r = rail[i]
			}
			p := ""
			if i >= 1 && i-1 < len(page) {
				p = page[i-1]
			}
			gap := " "
			// The open step's row reaches the panel through the cell
			// between: it is the panel's tab.
			if i == cur {
				gap = highlight("", t.selected, 1)
			}
			lines = append(lines, " "+fit(r, rw)+gap+highlight("  "+p, t.selected, panelW))
		}
	} else {
		for _, p := range page {
			lines = append(lines, "  "+p)
		}
	}
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	if m.wiz.sheet != nil {
		keys = m.wiz.sheet.keys()
	}
	lines = append(lines[:m.height-1], m.keyBar(keys))
	screen := m.frame(lines)
	if sh := m.wiz.sheet; sh != nil {
		// From under the segments, which stand in the header's rule, down
		// to the blank row over the keys.
		screen = m.docked(screen, 2, sh.view(t, sheetWidth(m.width), m.height-4, m.wiz.settings, nil))
	}
	return screen
}

// wizardHits are the rows a click selects on the open page.
func (m model) wizardHits() []hit {
	if m.wiz.sheet != nil {
		return nil
	}
	_, _, hits := m.wizardPage(m.wizardPageWidth(), m.wizardPageHeight(), m.wizardWide())
	x, y := m.wizardOrigin()
	for i := range hits {
		hits[i].y += y
		hits[i].x0 += x
		hits[i].x1 += x
	}
	return hits
}

// withStep is the header with how far along on its right: the step's
// number and, in bold, its name; short of room the name goes first, then
// the number, the bar under it saying as much.
func (m model) withStep() string {
	t := m.th
	title := deedWords[m.deed()].title
	if len(m.wiz.all) > 0 {
		title = "Refresh apps"
	}
	head := " " + m.brand() + m.separator() + bold(t.ink).Render(title)
	count := fg(t.muted).Render(fmt.Sprintf("step %d of %d", m.at()+1, len(m.route())))
	full := count + fg(t.muted).Render(" "+sep()+" ") + bold(t.ink).Render(m.stepName(m.wiz.step))
	for _, step := range []string{full, count} {
		if gap := m.width - lipgloss.Width(head) - lipgloss.Width(step) - 1; gap >= headerGap {
			return head + strings.Repeat(" ", gap) + step + " "
		}
	}
	return head
}

// stepName is a step's name; the last says how the pack ended.
func (m model) stepName(s wizStep) string {
	if s == wDone && m.wiz.step == wDone && m.wiz.runErr != nil {
		if errors.Is(m.wiz.runErr, context.Canceled) {
			return "Stopped"
		}
		return "Failed"
	}
	if s == wPacking {
		return deedWords[m.deed()].doing
	}
	return stepNames[s]
}

// segments is the wizard's progress in w cells: a segment a step, a cell
// between; those done in the brand's colour, the open one in ink, those to
// come as track.
func (m model) segments(w int) string {
	t := m.th
	n, cur := len(m.route()), m.at()
	seg := max(1, (w-(n-1))/n)
	// What the segments leave over goes to the first ones, a cell each, so
	// the bar spans the rule's whole width.
	extra := max(0, w-(n-1)-seg*n)
	var b strings.Builder
	for i := 0; i < n; i++ {
		c, cell := t.track, t.trackCell()
		switch {
		case i < cur || (i == cur && m.wiz.step == wDone):
			c, cell = t.brand, block
		case i == cur:
			c, cell = t.ink, block
			if t.plain {
				// Without colour the open step is told by its blocks
				// alone: those done are blocks too, those to come dots.
				cell = "▬"
			}
		}
		if i > 0 {
			b.WriteString(" ")
		}
		sw := seg
		if i < extra {
			sw++
		}
		b.WriteString(fg(c).Render(strings.Repeat(cell, sw)))
	}
	return b.String()
}

// rail is the steps, one a row: those done checked and quiet, the open
// one bold on the panel's colour, those to come faint.
func (m model) rail(rw int) []string {
	t := m.th
	cur := m.at()
	var out []string
	for i, s := range m.route() {
		name := m.stepName(s)
		switch {
		case i < cur:
			out = append(out, " "+fg(t.brand).Render("✓")+" "+fg(t.muted).Render(name))
		case i == cur:
			mark := fg(t.brand).Render(block)
			if m.wiz.step == wDone {
				mark = m.doneMark()
			}
			out = append(out, highlight(" "+mark+" "+bold(t.ink).Render(name), t.selected, rw))
		default:
			out = append(out, " "+fg(t.faint).Render(block+" "+name))
		}
	}
	return out
}

// doneMark is the done step's mark: ✓ when it worked, ✗ when not.
func (m model) doneMark() string {
	t := m.th
	switch {
	case m.wiz.runErr == nil:
		return fg(t.cat[catNative]).Render("✓")
	case errors.Is(m.wiz.runErr, context.Canceled):
		return fg(t.cat[catWarn]).Render("!")
	}
	return fg(t.cat[catFail]).Render("✗")
}

// option is one choice in a list: marked when chosen, in the brand's
// colour with the selection bar; faint when it cannot be chosen.
func (m model) option(chosen, can bool, label, note string, labelW int) string {
	t := m.th
	label = padCells(label, labelW)
	switch {
	case chosen:
		return fg(t.brand).Render("▌ ● ") + bold(t.brand).Render(label) + note
	case !can:
		return "  " + fg(t.faint).Render("○ "+label) + note
	}
	return "  " + fg(t.faint).Render("○ ") + fg(t.ink).Render(label) + note
}

// wizardPage is the open page in w cells and h rows, its keys, and the
// rows a click selects, counted from the page's first line.
func (m model) wizardPage(w, h int, panel bool) ([]string, [][2]string, []hit) {
	back := [2]string{"⌫", "Back"}
	closeKey := [2]string{"esc", "Close"}
	switch m.wiz.step {
	case wFrom:
		lines, hits := m.fromPage(w, h)
		keys := [][2]string{{"⏎", "Next"}, {"↑↓", "Choose"}, {"r", "Reload"}, closeKey}
		if m.wiz.from.Serial == "" {
			// No phone is ready to take one from.
			keys = keys[2:]
		}
		return lines, keys, hits
	case wApps:
		lines, hits := m.appsPage(w, h, panel)
		keys := [][2]string{{"⏎", "Choose"}, {"↑↓", "Select"}, {"r", "Read again"}, back, closeKey}
		switch {
		case m.finding():
			keys = keys[3:]
		case len(m.wiz.found) == 0:
			keys = keys[2:]
		}
		return lines, keys, hits
	case wFile:
		return m.filePage(w, h, panel)
	case wApp:
		lines, keys := m.appPage(w, h), [][2]string{{"⏎", "Next"}, back, closeKey}
		switch {
		case m.wiz.inspecting:
			return lines, keys[1:], nil
		case m.deadEnd():
			// The same page as ⌫ leads to, and the only way on.
			keys = [][2]string{{"⏎", "Choose another file"}, closeKey}
		}
		if len(lines) > h {
			keys = slices.Insert(keys, 1, [2]string{"↑↓", "Scroll"})
		}
		return m.th.part(lines, m.wiz.at, h, false), keys, nil
	case wDevice:
		lines, hits := m.devicePage(w, h)
		// What ⏎ does when no page follows before the work.
		next := map[going]string{goesPacked: "Next", goesPlain: "Pack and install", goesAsIs: "Install"}[m.going()]
		if m.withData() {
			next = map[deed]string{deedMove: "Move", deedSave: "Back up", deedRestore: "Restore"}[m.deed()]
		}
		keys := [][2]string{{"⏎", next}, {"↑↓", "Choose"}, {"r", "Reload"}, back, closeKey}
		// Nothing to go on with until something is chosen, and nothing to
		// choose until a device is ready.
		switch {
		case m.canGo(m.wiz.to):
		case m.chooseAny():
			keys = keys[1:]
		default:
			keys = keys[2:]
		}
		return lines, keys, hits
	case wSettings:
		lines, hits := m.settingsPage(w, h, panel)
		keys := [][2]string{{"⏎", "Change"}, {"p", m.packButton()}, {"←→↑↓", "Choose"}, back, closeKey}
		if m.wiz.tile == len(m.packTiles()) {
			keys = [][2]string{{"⏎", m.packButton()}, {"←→↑↓", "Settings"}, back, closeKey}
		}
		return lines, keys, hits
	case wPacking:
		if m.quitting {
			return m.packingPage(w), nil, nil
		}
		if m.wiz.run.stopping {
			return m.packingPage(w), [][2]string{{"q", "Quit"}}, nil
		}
		return m.packingPage(w), [][2]string{{"esc", "Stop"}}, nil
	}
	lines, hits := m.donePage(w, h)
	return lines, [][2]string{{"⏎", "Do it"}, {"↑↓", "Choose"}, {"esc", "Close"}}, hits
}

// filePage is the folder's folders and app files, a row selected.
func (m model) filePage(w, h int, panel bool) ([]string, [][2]string, []hit) {
	t := m.th
	wz := m.wiz
	sf := surface{t: t, on: panel}
	lines := []string{bold(t.ink).Render("Choose an app file or a backup"), fg(t.muted).Render(middle(m.tilde(wz.dir), w)), ""}
	// The columns: a mark, the name, its kind, its size, when it changed;
	// the time goes first where there is no room.
	const kindW, sizeW, dateW = 6, 9, 10
	showDate := w >= 60
	room := w - 2 - 2 - kindW - 2 - sizeW
	if showDate {
		room -= 2 + dateW
	}
	// The name column as wide as the longest name and a little room, so
	// a file's size stays near its name.
	longest := 20
	for _, e := range wz.entries {
		longest = max(longest, lipgloss.Width(clean(e.name))+1)
	}
	nameW := min(room, longest+4)
	head := "  " + fit("NAME", nameW) + "  " + fit("KIND", kindW) + "  " + fitRight("SIZE", sizeW)
	if showDate {
		head += "  " + fit("CHANGED", dateW)
	}
	lines = append(lines, fg(t.muted).Render(head))
	var hits []hit
	rows := max(1, h-len(lines)-2)
	from := window(len(wz.entries), wz.sel, rows)
	lines[1] = m.titleRow(strings.TrimRight(lines[1], " "), from, rows, len(wz.entries), w+1)
	for i := from; i < len(wz.entries) && i < from+rows; i++ {
		e := wz.entries[i]
		var row string
		switch {
		case e.name == "..":
			row = fg(t.muted).Render("↑ ") + fg(t.muted).Render(fit("..", nameW))
		case e.dir:
			row = fg(t.muted).Render("▸ ") + fg(t.ink).Render(fit(clean(e.name)+"/", nameW))
		default:
			row = fg(t.brand).Render(block+" ") + fg(t.ink).Render(fit(clean(e.name), nameW)) + "  " +
				fg(t.muted).Render(fit(appKind(e.name), kindW)) + "  " + fg(t.ink).Render(fitRight(humanSize(e.size), sizeW))
			if showDate {
				row += "  " + fg(t.muted).Render(fit(m.when(e.mod), dateW))
			}
		}
		if i == wz.sel {
			row = t.selectRow(row, sf.raised(), w)
		}
		hits = append(hits, hit{y: len(lines), x0: 0, x1: w, kind: "file", i: i})
		lines = append(lines, row)
	}
	if len(wz.entries) == 0 || (len(wz.entries) == 1 && wz.entries[0].name == "..") {
		lines = append(lines, "  "+fg(t.faint).Render("No folders or app files here"))
	}
	// How many names were left out, at the page's foot.
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	if wz.hidden > 0 {
		lines = append(lines, fg(t.faint).Render(plural(wz.hidden, "other file is not shown", "other files are not shown")))
	}
	keys := [][2]string{{"⏎", "Open"}, {"↑↓", "Select"}, {"←", "Up a folder"}, {"/", "Type a path"}, {"~", "Home"}, {"esc", "Close"}}
	if wz.sel >= 0 && wz.sel < len(wz.entries) && !wz.entries[wz.sel].dir {
		keys[0] = [2]string{"⏎", "Choose"}
	}
	return lines, keys, hits
}

// when is a file's time as the browser shows it: the day this year, the
// month before.
func (m model) when(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	if t.Year() == m.now.Year() {
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2006")
}

// humanSize is a size in bytes as people say it.
func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

// engineWords names an app's engine as its makers do.
func engineWords(e string) string {
	return map[string]string{core.EngineUnityIL2CPP: "Unity (IL2CPP)", core.EngineUnityMono: "Unity (Mono)",
		core.EngineUnreal: "Unreal Engine", core.EngineGodot: "Godot", core.EngineCocos: "Cocos2d-x",
		core.EngineLibGDX: "libGDX", core.EngineFlutter: "Flutter", core.EngineQt: "Qt", core.EngineSDL: "SDL",
		core.EngineApportable: "Apportable", core.EngineNative: "Native code"}[e]
}

// androidOf is the Android version an SDK level is.
func androidOf(sdk int) string {
	v := map[int]string{14: "4.0", 15: "4.0.3", 16: "4.1", 17: "4.2", 18: "4.3", 19: "4.4", 21: "5.0", 22: "5.1", 23: "6",
		24: "7.0", 25: "7.1", 26: "8.0", 27: "8.1", 28: "9", 29: "10", 30: "11", 31: "12", 32: "12L", 33: "13",
		34: "14", 35: "15", 36: "16", 37: "17"}[sdk]
	if v == "" {
		return fmt.Sprintf("SDK %d", sdk)
	}
	return "Android " + v
}

// appPage is what the chosen app is: its icon beside its name, version
// and verdict, the facts packing goes by, and what packing it would change,
// in the packer's own words. On a short screen the icon gives way first,
// and what is longer still scrolls.
func (m model) appPage(w, h int) []string {
	t := m.th
	if m.wiz.inspecting {
		return append(make([]string, h/2-1), m.spinner()+" "+fg(t.muted).Render("Reading "+clean(m.fileName())))
	}
	info := m.wiz.info
	v, why := info.Verdict()
	cat := map[core.Verdict]category{core.NeedsPacking: catNeeds, core.CannotPack: catFail}[v]
	if runsAsIs(info) {
		cat = catNative
	}
	if renews(info) {
		cat, why = catNeeds, "Packed by arm32on64 "+clean(info.PackedBy)+": packing it again gives it the runtime of "+Version
	}
	rest := append([]string{""}, m.appFacts(w)...)
	switch {
	case info.Backup != nil:
		cat, why = catNative, "A backup, which goes on a phone with its data"
		rest = append([]string{""}, m.backupFacts(w)...)
	case needsPacking(info) && m.asIs():
		// It would be packed elsewhere, and not for the device chosen.
		d := m.wiz.to.dev
		rest = append(rest, "", bold(t.ink).Render(fit(m.nameIn(d, w-len(runsItself))+runsItself, w)))
		rest = append(rest, fg(t.muted).Render(fit("It gets the original app, unchanged", w)))
	case needsPacking(info):
		rest = append(append(rest, ""), m.planLines(w)...)
	}
	if line := info.LeftOut(); line != "" && m.asIs() {
		// Packing says it among its changes.
		rest = append(rest, "")
		for _, l := range wrap(capital(line), w) {
			rest = append(rest, fg(t.muted).Render(l))
		}
	}
	icon := t.icon(info.IconPNG)
	page := append(m.appTitle(w, icon, cat, capital(why)), rest...)
	if len(page) > h && len(icon) > 0 {
		page = append(m.appTitle(w, nil, cat, capital(why)), rest...)
	}
	return page
}

// runsItself is what a device is said to do that needs no packed app.
const runsItself = " runs 32-bit code itself"

// appTitle is the app's name, package, version and verdict, beside its icon
// when it has one.
func (m model) appTitle(w int, icon []string, cat category, verdict string) []string {
	t, info := m.th, m.wiz.info
	tw := w
	if len(icon) > 0 {
		tw = w - iconPixels - 3
	}
	text := []string{bold(t.ink).Render(fit(info.Label, tw)), fg(t.muted).Render(fit(info.Package, tw)),
		fg(t.muted).Render(fit(fmt.Sprintf("Version %s (%d)", info.VersionName, info.VersionCode), tw)), ""}
	for _, l := range wrap(verdict, tw) {
		text = append(text, bold(t.cat[cat]).Render(l))
	}
	if len(icon) == 0 {
		return text
	}
	var lines []string
	for i := 0; i < max(len(icon), len(text)); i++ {
		ic, tx := strings.Repeat(" ", iconPixels), ""
		if i < len(icon) {
			ic = icon[i]
		}
		if i < len(text) {
			tx = text[i]
		}
		lines = append(lines, ic+"   "+tx)
	}
	return lines
}

// appFacts are the facts packing goes by: the app's code and engine, the
// Android it runs on, packed once the plan says so, and its files.
func (m model) appFacts(w int) []string {
	info := m.wiz.info
	code := strings.Join(info.ABIs, " "+sep()+" ")
	if code == "" {
		code = "none"
	}
	minSDK, target := info.MinSDK, info.TargetSDK
	if m.planReady() {
		minSDK, target = m.wiz.plan.MinSDK, m.wiz.plan.TargetSDK
	}
	android := androidOf(minSDK) + " and later " + sep() + fmt.Sprintf(" target SDK %d", target)
	files := plural(max(1, len(info.Splits)), "APK", "APKs")
	if len(info.OBBs) > 0 {
		files += " " + sep() + " " + plural(len(info.OBBs), "expansion file", "expansion files")
	}
	files += " " + sep() + " " + humanSize(info.SizeBytes)
	pairs := [][2]string{{"CPU code", code}}
	if e := engineWords(info.Engine); e != "" {
		pairs = append(pairs, [2]string{"Engine", e})
	}
	pairs = append(pairs, [2]string{"Runs on", words(android)}, [2]string{"Files", files}, [2]string{"From", middle(m.tilde(m.wiz.path), w-12)})
	return m.facts(w, pairs...)
}

// planReady reports whether the plan shown is for the choices made.
func (m model) planReady() bool {
	return !m.wiz.planning && m.wiz.planFor != "" && m.wiz.planErr == nil
}

// planLines are what packing would change, as the service says it will
// once it has packed, or why it would not pack.
func (m model) planLines(w int) []string {
	t, wz := m.th, m.wiz
	lines := []string{bold(t.ink).Render("What packing changes")}
	switch {
	case wz.planning:
		return append(lines, m.spinner()+" "+fg(t.muted).Render("Working it out"))
	case wz.planErr != nil:
		// It changes nothing: why stands alone.
		lines = nil
		for i, l := range wrap(sentence(wz.planErr, m.fileName()), w-2) {
			lead := fg(t.cat[catFail]).Render("✗") + " "
			if i > 0 {
				lead = "  "
			}
			lines = append(lines, lead+fg(t.ink).Render(l))
		}
		return lines
	}
	// The done page checks the same changes off once they are made.
	for _, c := range wz.plan.Changes {
		for i, l := range wrap(capital(c), w-2) {
			lead := fg(t.faint).Render(block) + " "
			if i > 0 {
				lead = "  "
			}
			lines = append(lines, lead+fg(t.ink).Render(l))
		}
	}
	return lines
}

// connectWords say what makes a phone show up, for someone who has never
// connected one.
const connectWords = "Turn on USB debugging in the phone's developer options, plug it in and allow this computer on its screen. Then press r."

// noteWidths are the cells the device page's columns beside the names get:
// the Android version's, 0 to leave it out, and whether the words beside it
// are the long ones.
func (m model) noteWidths(room int) (android int, long bool) {
	_, fileNote := m.fileChoice()
	word, short := len(fileNote), 0
	for _, d := range m.devices {
		v := m.goingTo(d)
		word, short = max(word, len(v.word)), max(short, len(v.short))
		if ready(d) {
			android = max(android, len("Android ")+lipgloss.Width(clean(d.Android))+2)
		}
	}
	// What the app gets there first, then in how many words, then Android.
	switch {
	case android+word <= room:
		return android, true
	case android+short <= room:
		return android, false
	}
	return 0, word <= room
}

// devicePage is where the app goes: each device with what the app gets
// there, or why it cannot go there, then only a file.
func (m model) devicePage(w, h int) ([]string, []hit) {
	t := m.th
	title := map[deed]string{deedMove: "Move " + m.wiz.info.Label + " to", deedSave: "Move " + m.wiz.info.Label + " to", deedRestore: "Restore it on"}[m.deed()]
	if title == "" {
		title = "Install it on"
	}
	lines := []string{bold(t.ink).Render(fit(title, w)), ""}
	// The names as wide as the longest, but for what the notes need.
	fileLabel, fileNote := m.fileChoice()
	nameW := len(fileLabel)
	// The devices it can go to: all but the one it is taken from.
	rows := m.targets()
	var devices []core.Device
	for _, to := range rows {
		if !to.file {
			devices = append(devices, to.dev)
		}
	}
	for _, d := range devices {
		nameW = max(nameW, lipgloss.Width(m.nameOf(d)))
	}
	// The mark and the bar before a name, two cells after it.
	nameW = min(nameW, max(w/2, w-4-2-len(fileNote)-12))
	androidW, long := m.noteWidths(w - 4 - nameW - 2)
	below := m.deviceWords(w)
	if m.wiz.job == jobMove && len(below) == 0 && !slices.ContainsFunc(devices, ready) {
		// The only one there is is the one it comes from.
		for _, l := range wrap("Connect the other phone too, or back the app up now and restore it there later.", w) {
			below = append(below, fg(t.muted).Render(l))
		}
	}
	var hits []hit
	// The rows left for the devices, the chosen one in sight: all but the
	// title's, those under them and the last choice's, with blank ones.
	devRoom := h - len(lines) - len(below)
	if len(below) > 0 {
		devRoom--
	}
	if m.keepable() {
		devRoom -= 2
	}
	devRoom = max(1, devRoom)
	first := window(len(devices), m.chosenRow(), devRoom)
	lines[0] = m.titleRow(lines[0], first, devRoom, len(devices), w+1)
	for i, to := range rows {
		if !to.file && (i < first || i >= first+devRoom) {
			continue
		}
		if to.file {
			// A file is another kind of choice, apart from the devices.
			if len(devices) > 0 {
				lines = append(lines, "")
			}
			if len(below) > 0 {
				lines = append(append(lines, below...), "")
				below = nil
			}
			hits = append(hits, hit{y: len(lines), x0: 0, x1: w, kind: "pick", i: i})
			lines = append(lines, fit(m.option(m.wiz.to.file, true, fileLabel, "  "+fg(t.muted).Render(fileNote), nameW), w))
			continue
		}
		d := to.dev
		v := m.goingTo(d)
		word := v.word
		if !long {
			word = v.short
		}
		// What the app gets there in its colour; why it cannot go there
		// quietly, but for what only the person can change.
		ink := t.cat[v.cat]
		if v.cat == catOff {
			ink = t.muted
		}
		android := ""
		if ready(d) {
			android = "Android " + d.Android
		}
		note := "  " + fg(t.muted).Render(fit(android, androidW)) + fg(ink).Render(word)
		if word == readingWord {
			// Before the word, or where the word is when there is no Android yet.
			note = "  "
			if android != "" {
				note += fg(t.muted).Render(fit(android, androidW))
			}
			note += m.spinner() + " " + fg(t.muted).Render(word)
		}
		hits = append(hits, hit{y: len(lines), x0: 0, x1: w, kind: "pick", i: i})
		lines = append(lines, fit(m.option(m.chosenRow() == i, v.going != goesNowhere, m.nameIn(d, nameW), note, nameW), w))
	}
	if len(below) > 0 {
		if len(devices) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, below...)
	}
	return lines, hits
}

// deviceWords say what there is to wait for or to do before a device can be
// chosen; none once one is ready.
func (m model) deviceWords(w int) []string {
	t := m.th
	var below []string
	anyReady := slices.ContainsFunc(m.devices, ready)
	switch {
	case slices.ContainsFunc(m.devices, func(d core.Device) bool { return d.State == core.Asking }):
		// Their rows say so.
	case m.asking:
		below = []string{m.spinner() + " " + fg(t.muted).Render("Reading devices")}
	case m.err != nil:
		for i, l := range wrap(sentence(m.err), w-2) {
			lead := fg(t.cat[catFail]).Render("✗") + " "
			if i > 0 {
				lead = "  "
			}
			below = append(below, lead+fg(t.ink).Render(l))
		}
	case !anyReady:
		say, ink := connectWords, t.muted
		if len(m.devices) > 0 {
			say = waitingFor(m.devices[0])
			if cat, _, verdict := deviceVerdict(m.devices[0]); cat == catWarn {
				below, ink = append(below, bold(t.cat[cat]).Render("! "+verdict)), t.ink
			}
		}
		for _, l := range wrap(say, w) {
			below = append(below, fg(ink).Render(l))
		}
	}
	return below
}

// packTiles are the settings page's tiles.
func (m model) packTiles() []setting { return tilesFor(shownSettings(true, m.wiz.info.Engine)) }

// packGrid is how the settings page lays the settings out: as tiles where
// those fit with its title, what the chosen one does and the button, else as
// a list.
func (m model) packGrid() tileGrid {
	list, w := m.packTiles(), m.wizardPageWidth()
	g := gridFor(len(list), w, false)
	// The title's rows and a blank one, then a blank row over the words and
	// over the button.
	need := 3 + g.height(len(list)) + 1 + aboutRows(list, w) + 2
	return gridFor(len(list), w, need > m.wizardPageHeight())
}

// laterWords say which settings the choice made here is the last for: a
// device reads the others where the app runs.
const laterWords = "All but Target SDK can change later"

// packButton is the settings page's way forward, which says what it does.
func (m model) packButton() string {
	if m.wiz.to.file {
		return "Pack"
	}
	return "Pack and install"
}

// settingsPage is the settings packed into the app and, chosen when the page
// opens, the button that packs it with them.
func (m model) settingsPage(w, h int, panel bool) ([]string, []hit) {
	t, wz := m.th, m.wiz
	list, g, sf := m.packTiles(), m.packGrid(), surface{t: t, on: panel}
	lines := []string{bold(t.ink).Render("Settings"), fg(t.muted).Render(laterWords), ""}
	if g.list {
		lines = []string{lines[0] + "  " + lines[1]}
	}
	hits := g.hits(len(list))
	for i := range hits {
		hits[i].y += len(lines)
	}
	lines = append(lines, t.tiles(g, list, wz.settings, nil, wz.tile, sf)...)
	// On the shortest screens a Unity game's list leaves one row less: the
	// blank one over the words goes, not the words.
	if !g.list || h-len(lines)-2 > aboutRows(list, w) {
		lines = append(lines, "")
	}
	// What the chosen setting does, or what the button packs and for where,
	// in as many rows as the longest takes, so the button stays in place. A
	// list on the shortest screens gives the blank row over the button to the
	// words too.
	below := 2
	if g.list && h-len(lines)-2 < aboutRows(list, w) {
		below = 1
	}
	rows := min(aboutRows(list, w), h-len(lines)-below)
	var say []string
	if wz.tile < len(list) {
		say = cutLines(wrap(list[wz.tile].about, w), rows, w)
	} else if wz.to.file {
		say = []string{fit(wz.info.Label+" into a file", w)}
	} else {
		say = []string{fit(wz.info.Label+" for "+m.nameOf(wz.to.dev), w)}
	}
	for i := range rows {
		l := ""
		if i < len(say) {
			l = fg(t.muted).Render(say[i])
		}
		lines = append(lines, l)
	}
	if below == 2 {
		lines = append(lines, "")
	}
	_, bw := g.col(0)
	if g.list {
		bw = lipgloss.Width(m.packButton()) + 4
	}
	hits = append(hits, hit{y: len(lines), x0: 0, x1: bw, kind: "tile", i: len(list)})
	if wz.tile == len(list) {
		lines = append(lines, highlight(fg(t.brand).Render("▌")+" "+bold(t.brand).Render(m.packButton()), sf.raised(), bw))
	} else {
		lines = append(lines, highlight("  "+fg(t.ink).Render(m.packButton()), sf.raised(), bw))
	}
	return lines, hits
}

// packingPage is the pack under way: a row for each step reported, done
// ones checked, the one running with the spinner, each with its bar.
func (m model) packingPage(w int) []string {
	t := m.th
	r := m.wiz.run
	lines := []string{bold(t.ink).Render(fit(deedWords[m.deed()].doing+" "+m.wiz.info.Label, w)), fg(t.muted).Render(fit(m.whereTo(), w)), ""}
	nameW := 0
	for _, s := range r.steps {
		nameW = max(nameW, lipgloss.Width(s.Name))
	}
	// A copy counted in bytes says how many, and has the longest name: the
	// room for both is kept from the start, so the bars stay where they are
	// when that step comes.
	amountW := 4
	if m.withData() || m.wiz.job == jobRefresh || r.serial != "" && len(m.wiz.info.OBBs) > 0 {
		amountW = len("99.9 of 99.9 GB")
		nameW = max(nameW, len("Comparing expansion files"))
	}
	// The mark and the gaps between the columns, and the least of a bar.
	room := w - 2 - 2 - 2 - amountW
	nameW = min(nameW, room-10)
	barW := min(40, room-nameW)
	if len(r.steps) == 0 {
		lines = append(lines, m.spinner()+" "+fg(t.muted).Render("Starting"))
	}
	for i, s := range r.steps {
		done := s.Total > 0 && s.Done >= s.Total
		// The step that a clearing away came after did not get to its end: it stays where it was, quieter.
		cut := !done && i == len(r.steps)-2 && r.steps[i+1].Name == core.ClearStep
		// A step after it began means this one has ended.
		if i < len(r.steps)-1 && !cut {
			done = true
		}
		mark, name := m.spinner(), bold(t.ink).Render(fit(s.Name, nameW))
		bar := t.bar(barW, s.Done, s.Total, t.brand)
		amount := fitRight(fmt.Sprintf("%d%%", pct(s.Done, s.Total)), 4)
		// Of a step that cannot say how far it is, no number: it would stay at 0%.
		if s.Total <= 0 {
			bar, amount = t.rider(barW, m.spin, t.brand), ""
		}
		if s.Bytes && s.Total > 0 {
			amount = ofSize(s.Done, s.Total)
		}
		asks := s.Asks != "" && !done && m.asked()
		if asks {
			// Nothing moves while it is the person's turn.
			mark, bar = bold(t.cat[catWarn]).Render("!"), t.bar(barW, 0, 0, t.brand)
		}
		if done {
			mark, name, bar = fg(t.cat[catNative]).Render("✓"), fg(t.muted).Render(fit(s.Name, nameW)), t.bar(barW, 1, 1, t.brand)
			amount = "done"
		}
		if cut {
			mark, name, bar = fg(t.muted).Render("·"), fg(t.muted).Render(fit(s.Name, nameW)), t.bar(barW, s.Done, s.Total, t.muted)
		}
		lines = append(lines, mark+" "+name+"  "+bar+"  "+fg(t.muted).Render(fit(amount, amountW)))
		// What the device asks and how to answer, under it.
		if asks {
			lines = append(lines, "  "+bold(t.cat[catWarn]).Render(trunc(m.waits(), w-2)))
			for _, l := range wrap(sentence(errors.New(s.Asks)), w-2) {
				lines = append(lines, "  "+fg(t.ink).Render(l))
			}
		}
	}
	if r.stopping {
		// The work ends at its own next stopping place and deletes its
		// files first, which takes a moment.
		lines = append(lines, "", m.spinner()+" "+fg(t.ink).Render("Stopping"))
		if m.lastStep().Ends {
			say := m.stopWords()
			if m.quitting {
				say += " ctrl+c ends it at once."
			}
			for _, l := range wrap(say, w-2) {
				lines = append(lines, "  "+fg(t.muted).Render(l))
			}
		}
	}
	return lines
}

// ofSize is how much of a size is done, both in the whole's unit: "0.4 of
// 2.1 GB", and of a hundred or more without a decimal, "41 of 175 MB", which
// is as long at most.
func ofSize(done, total int64) string {
	whole := humanSize(total)
	unit := whole[strings.LastIndex(whole, " ")+1:]
	per := map[string]float64{"GB": 1 << 30, "MB": 1 << 20, "KB": 1 << 10, "B": 1}[unit]
	if n := float64(total) / per; n >= 99.95 {
		return fmt.Sprintf("%d of %d %s", int64(float64(done)/per), int64(n), unit)
	}
	if unit == "GB" || unit == "MB" {
		return fmt.Sprintf("%.1f of %s", float64(done)/per, whole)
	}
	return fmt.Sprintf("%d of %s", done/int64(per), whole)
}

// pct is done of total in whole percent, 99 at most until it is done.
func pct(done, total int64) int {
	switch {
	case total <= 0:
		return 0
	case done >= total:
		return 100
	}
	return min(99, int(done*100/total))
}

// doneText is how the pack ended: what changed and where the files are, or
// why it failed, in w cells. Where that is more than h rows, what is said
// this one time comes first and what changed, the longest, last.
func (m model) doneText(w, h int) []string {
	t, wz := m.th, m.wiz
	var head, came, changes, files, newKey []string
	// list is lines with a mark before each one's first.
	list := func(mark string, says []string) (out []string) {
		for _, s := range says {
			for i, l := range wrap(capital(s), w-2) {
				lead := mark + " "
				if i > 0 {
					lead = "  "
				}
				out = append(out, lead+fg(t.ink).Render(l))
			}
		}
		return out
	}
	tick := fg(t.cat[catNative]).Render("✓")
	switch {
	case errors.Is(wz.runErr, context.Canceled):
		head = []string{bold(t.cat[catWarn]).Render("! Stopped")}
		for _, l := range wrap(m.stoppedWords(), w) {
			head = append(head, fg(t.ink).Render(l))
		}
	case wz.runErr != nil:
		head = []string{bold(t.cat[catFail]).Render(fit("✗ "+m.failed(), w))}
		// The heading says that the install failed, so this says only why.
		why := errors.New(strings.TrimPrefix(moveFailure(wz.runErr).Error(), "install failed: "))
		for _, l := range wrap(sentence(why, m.fileName()), w) {
			head = append(head, fg(t.ink).Render(l))
		}
	default:
		word := "Packed"
		switch d := m.deed(); {
		case d == deedMove:
			word = "Moved to " + wz.run.device
		case d == deedSave:
			word = "Backed up"
		case d == deedRestore:
			word = "Restored on " + wz.run.device
		case d == deedRefresh && len(wz.all) > 0:
			word = "Refreshed " + wz.info.Label + " on " + wz.run.device
		case d == deedRefresh:
			word = "Refreshed on " + wz.run.device
		case wz.res.Updated:
			word = "Updated on " + wz.run.device
		case wz.run.serial != "":
			word = "Installed on " + wz.run.device
		}
		head = []string{bold(t.cat[catNative]).Render(fit("✓ "+word, w))}
		// What is not carried is no change, and stands with the files.
		out := wz.res.Pack.Info.LeftOut()
		says := slices.DeleteFunc(slices.Clone(wz.res.Pack.Changes), func(s string) bool { return s == out })
		if m.asIs() {
			// Nothing was: what it is in place of a list.
			say := "The app as it came: it needs no packing"
			if m.packable() {
				say = "The original app, unchanged: the device runs 32-bit code itself"
			}
			for _, l := range wrap(say, w) {
				head = append(head, fg(t.ink).Render(l))
			}
			says = nil
		}
		if wz.res.Storage {
			says = append(says, core.StorageGiven)
		}
		// A value on the device goes over what went into the app: the app's page changes that one.
		for _, sh := range wz.res.Shadowed {
			says = append(says, sh.Words())
		}
		switch {
		case wz.job == jobRefresh:
			say := "Its data and its settings stayed"
			switch n := len(wz.after); {
			case len(wz.all) > 0:
				say = "Their data and their settings stayed"
			case n == 1:
				say += ", and the changed one is applied"
			case n > 1:
				say += fmt.Sprintf(", and the %d changed ones are applied", n)
			}
			for _, l := range wrap(say, w) {
				head = append(head, fg(t.ink).Render(l))
			}
		case wz.job == jobMove:
			for _, l := range wrap("The app on "+m.nameOf(wz.from)+" stays as it was", w) {
				head = append(head, fg(t.ink).Render(l))
			}
		}
		if m.withData() {
			came = m.cameAlong(w)
		}
		if len(says) > 0 {
			changes = append([]string{"", bold(t.ink).Render("What changed")}, list(tick, says)...)
		}
		// The packed file, where one was kept, and the expansion files
		// copied.
		if file := wz.res.Pack.Output; file != "" {
			files = append(files, fg(t.ink).Render(middle(m.tilde(file), w)))
		}
		// The backup written, or the one a second try was made from.
		if b := wz.saved; b.Path != "" {
			files = append(files, fg(t.ink).Render(middle(m.tilde(b.Path), w)), fg(t.muted).Render(fit(humanSize(b.Size)+", with everything above", w)))
		} else if wz.left != "" && wz.job == jobMove {
			files = append(files, fg(t.ink).Render(middle(m.tilde(wz.left), w)), fg(t.muted).Render(fit("The backup, which can go now", w)))
		}
		if n := len(wz.res.OBBs); n > 0 {
			files = append(files, fg(t.muted).Render(fit(plural(n, "expansion file", "expansion files")+" copied to the device", w)))
		}
		if n := len(wz.res.OBBsKept); n > 0 {
			files = append(files, fg(t.muted).Render(fit(plural(n, "expansion file", "expansion files")+" on the device already", w)))
		}
		if out != "" {
			for _, l := range wrap(capital(out), w) {
				files = append(files, fg(t.muted).Render(l))
			}
		}
		if len(files) > 0 {
			files = append([]string{"", bold(t.ink).Render("Files")}, files...)
		}
	}
	if wz.runErr != nil && wz.left != "" {
		// Trying again goes on from it.
		files = []string{"", bold(t.ink).Render("The backup is kept"), fg(t.ink).Render(middle(m.tilde(wz.left), w))}
	}
	// Said the one time it was made, however the pack ended: whoever loses
	// it can no longer update the apps it signed.
	if key := wz.res.Pack.NewKey; key != "" {
		newKey = []string{"", bold(t.ink).Render("New signing key"), fg(t.ink).Render(middle(m.tilde(key), w))}
		for _, l := range wrap("Updates of the apps it signs need the same key.", w) {
			newKey = append(newKey, fg(t.muted).Render(l))
		}
	}
	if len(head)+len(came)+len(changes)+len(files)+len(newKey) > h {
		return slices.Concat(head, newKey, came, files, changes)
	}
	return slices.Concat(head, came, changes, files, newKey)
}

// doneRoom is the rows over the done page's choices, which always stay, and
// a blank one over them.
func (m model) doneRoom(h int) int { return h - 1 - len(m.doneActions()) }

// donePage is how the pack ended, and what to do next.
func (m model) donePage(w, h int) ([]string, []hit) {
	t, wz, room := m.th, m.wiz, m.doneRoom(h)
	lines := append(t.part(m.doneText(w, room), wz.at, room, true), "")
	var hits []hit
	for i, a := range m.doneActions() {
		hits = append(hits, hit{y: len(lines), x0: 0, x1: w, kind: "action", i: i})
		row := m.option(i == wz.action, true, a, "", 0)
		if a == keepKey && wz.kept != "" {
			// Done: ticked, with where the copy is.
			row = "  " + fg(t.cat[catNative]).Render("✓ ") + fg(t.ink).Render(a)
			if i == wz.action {
				row = fg(t.brand).Render("▌ ") + fg(t.cat[catNative]).Render("✓ ") + bold(t.brand).Render(a)
			}
			row += "  " + fg(t.muted).Render(middle(m.tilde(wz.kept), w-lipgloss.Width(row)-2))
		}
		lines = append(lines, row)
	}
	return lines, hits
}

// doing is the work under way, in a word: packing, which an install ends
// with, installing a file as it is, or moving, as the screen's title says.
func (m model) doing() string { return strings.ToLower(deedWords[m.deed()].doing) }

// lastStep is the last step the work reported, or none.
func (m model) lastStep() core.Step {
	if r := m.wiz.run; r != nil && len(r.steps) > 0 {
		return r.steps[len(r.steps)-1]
	}
	return core.Step{}
}

// onDevice reports whether the app itself is on the device already: it goes
// there before its expansion files, and the result names the device then.
func (m model) onDevice() bool {
	return aboutFiles(m.lastStep()) || aboutData(m.lastStep()) || m.wiz.res.Serial != ""
}

// aboutFiles reports whether a step is one of the expansion files'.
func aboutFiles(s core.Step) bool {
	return s.Name == "Comparing expansion files" || s.Name == "Copying expansion files"
}

// keepsFiles reports whether the app was on the device before, and still has
// the expansion files it had.
func (m model) keepsFiles() bool {
	if s := m.lastStep(); aboutFiles(s) {
		return s.Keeps
	}
	return m.wiz.res.Updated
}

// clearWords say what work that did not get there does before it ends.
const clearWords = "What was copied to the device is cleared away first, so that none of it stays there."

// stopWords say what stopping the work now leaves behind.
func (m model) stopWords() string {
	if m.lastStep().Name == core.ClearStep {
		return clearWords
	}
	if say := m.dataStopWords(); say != "" {
		return say
	}
	switch {
	case m.onDevice() && m.keepsFiles():
		return "The app stays, with its old expansion files until it is installed again."
	case m.onDevice():
		return "The app stays, without all its expansion files."
	case m.asIs():
		return "Nothing is installed."
	case m.wiz.run.serial == "":
		return "The files made so far are deleted."
	}
	return "Nothing is installed, and the files made so far are deleted."
}

// stoppedWords say what the work that was stopped left behind.
func (m model) stoppedWords() string {
	if say := m.dataStopWords(); say != "" {
		return say
	}
	switch {
	case m.onDevice() && m.keepsFiles():
		return "Updated, with its old expansion files until it is installed again."
	case m.onDevice():
		return partlyInstalled + "."
	case m.wiz.run.serial == "":
		return "Nothing was packed."
	}
	return "Nothing was installed."
}

// partlyInstalled is what an install cut short while the expansion files
// are copied leaves.
const partlyInstalled = "Installed, without all its expansion files"

// failed says which part of the work failed, by the step it had reached.
func (m model) failed() string {
	switch {
	case m.withData() && m.wiz.back.Data:
		return "Its data is there, but not all the rest"
	case m.withData() && errors.As(m.wiz.runErr, new(*core.UnfinishedError)):
		return "Not all of its data is in place"
	case m.withData() && m.onDevice() && m.keepsData():
		return "Updated, with the data it had"
	case m.withData() && m.onDevice():
		return "Installed, but without its data"
	case m.withData() || m.wiz.job == jobRefresh:
		return deedWords[m.deed()].failed
	case m.onDevice() && m.keepsFiles():
		return "Updated, but not its expansion files"
	case m.onDevice():
		return partlyInstalled
	case m.lastStep().Name == "Installing" || m.asIs():
		return "Installing failed"
	}
	return "Packing failed"
}
