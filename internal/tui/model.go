package tui

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// screen is which screen is open.
type screen int

const (
	// scrHome is the devices and the apps packed on them.
	scrHome screen = iota
	// scrWizard packs an app file, step by step.
	scrWizard
	// scrApp is one packed app's settings and report.
	scrApp
	// scrKey is the signing key.
	scrKey
	// scrHelp lists every key.
	scrHelp
)

// model is the whole interface's state. Every screen reads it; Update is
// the only place it changes.
type model struct {
	ctx  context.Context
	svc  core.Service
	fs   fileSystem
	th   theme
	open func(path string) error // shows a folder in the system's file manager

	width, height int
	// now is the time the screen is drawn at: the clock's in the program,
	// a fixed moment in a snapshot.
	now time.Time
	// still is set in a snapshot: no animation, and work runs inside its
	// command, so every frame is the same each time.
	still bool
	// spin counts animation frames while something runs; ticking is set
	// while a tick is on its way.
	spin    int
	ticking bool

	screen   screen
	helpFrom screen // the screen help returns to
	helpAt   int    // how far help is scrolled

	// The devices, as last read.
	loaded  bool
	loading bool
	err     error // the devices could not be read
	devices []core.Device
	apps    map[string][]core.InstalledApp // packed apps, by serial
	appsErr map[string]error               // a device's apps could not be read
	// read numbers the readings of the devices. Two can be under way at once,
	// and the one begun first may answer last: only the latest counts.
	read int

	dev   int // the selected device
	app   int // the selected app on it
	focus int // 0: the devices; 1: their apps
	// was is what was selected before the devices were read, to select it
	// again wherever it stands in the lists then. It outlives a reading that
	// fails. land, when set, is an app just installed, which the reading
	// under way finds and selects.
	was, land place

	// quitting is set while a stopped pack cleans up before the program
	// ends: no key or click starts anything else then.
	quitting bool

	dlg *dialog // a box over the screen, if one is open
	// next are boxes that wait for the open one to close: what late work
	// says never takes the place of a form being filled in or a question.
	next  []*dialog
	toast *toast // the status line's last word

	wiz wizard  // the pack wizard
	ap  appPage // the open app
	key keyPage // the signing key
}

// place is an app on a device, or the device alone.
type place struct{ serial, pkg string }

// selected is the selected device and app.
func (m model) selected() place {
	d, _ := m.device()
	p := place{serial: d.Serial}
	if apps := m.appsOn(); m.app < len(apps) {
		p.pkg = apps[m.app].Package
	}
	return p
}

// sel selects a place where the lists have it, and reports whether they have
// its app. Without the app its device is selected.
func (m model) sel(p place) (model, bool) {
	for i, d := range m.devices {
		if d.Serial != p.serial {
			continue
		}
		m.dev = i
		for j, a := range m.apps[d.Serial] {
			if a.Package == p.pkg {
				m.app = j
				return m, true
			}
		}
	}
	return m, false
}

// toast is a short word on the status line after something is done.
type toast struct {
	cat  category
	text string
}

// errStillRunning is what a snapshot's service answers to stop work part
// way: the frame then shows it under way.
var errStillRunning = errors.New("still running")

// Messages: each piece of work's answer.
type (
	tickMsg    struct{}
	devicesMsg struct {
		read    int // which reading this answers
		devs    []core.Device
		apps    map[string][]core.InstalledApp
		appsErr map[string]error
		err     error
	}
	folderMsg struct {
		dir     string
		entries []fileEntry
		err     error
		// sel is the name to select once read: the folder one came up from.
		sel string
	}
	inspectMsg struct {
		path string
		info core.ApkInfo
		err  error
	}
	// planMsg is what packing would do, for the choices key names.
	planMsg struct {
		key  string
		plan core.PackPlan
		err  error
	}
	// progressMsg is how far a pack has gone; then, when set, is its end.
	progressMsg struct {
		run   *runState
		steps []core.Step
		then  *runDoneMsg
	}
	runDoneMsg struct {
		run *runState
		res core.InstallResult
		err error
	}
	// setMsg and reportMsg carry the page that asked: another app's, or the
	// same app's opened again, may be there by the time they come.
	setMsg struct {
		from appPage
		s    core.Settings
		err  error
	}
	reportMsg struct {
		from appPage
		path string
		err  error
	}
	startMsg struct {
		label string
		err   error
	}
	keyInfoMsg struct {
		info core.KeyInfo
		err  error
	}
	keyDoneMsg struct {
		old    string // where the key an import replaced is kept
		export bool
		path   string
		err    error
	}
	openedMsg struct {
		path string
		err  error
	}
)

// newModel is the interface before anything is read: it reads the devices
// first.
func newModel(ctx context.Context, svc core.Service, fs fileSystem, dark bool) model {
	return model{
		ctx: ctx, svc: svc, fs: fs, th: newTheme(dark, noColor()),
		width: 80, height: 24, now: time.Now(),
		loading: true,
		// The animation's first step is on its way from Init: work begun
		// before it comes must not start a second one beside it.
		ticking: true,
		apps:    map[string][]core.InstalledApp{},
		appsErr: map[string]error{},
	}
}

// Init reads the devices, asks the terminal for its background, and starts
// the animation that runs while they are read.
func (m model) Init() tea.Cmd {
	if m.still {
		return m.loadDevices()
	}
	return tea.Batch(m.loadDevices(), tea.RequestBackgroundColor, m.tickCmd())
}

// busy reports whether something runs, which the logo's tile moves for. An
// install that waits for the person is at rest: nothing goes on until they
// have answered.
func (m model) busy() bool {
	return m.loading || m.wiz.inspecting || m.wiz.planning || (m.wiz.run != nil && !m.wiz.run.ended && !m.asked()) ||
		m.ap.working || m.key.working || m.key.loading
}

// asked reports whether the work waits for the person to answer something
// on the device. Once it is told to stop it waits no more.
func (m model) asked() bool { return m.lastStep().Asks != "" && !m.wiz.run.stopping }

// animationStep is how long each frame of the animation stays: the
// spinner's and the logo's tile's.
const animationStep = 120 * time.Millisecond

// frameRate is how many times a second the screen is drawn at most. The
// renderer wakes that often even on a still screen, so it is the least
// that keeps the animation smooth: three of its frames are one of the
// animation's, so each of these waits as long for the screen.
const frameRate = 25

// tickCmd is the next frame of the animation; none in a snapshot.
func (m model) tickCmd() tea.Cmd {
	if m.still {
		return nil
	}
	return tea.Tick(animationStep, func(time.Time) tea.Msg { return tickMsg{} })
}

// animate starts the animation when something runs and it does not yet.
func (m model) animate() (model, tea.Cmd) {
	if m.ticking || m.still || !m.busy() {
		return m, nil
	}
	m.ticking = true
	return m, m.tickCmd()
}

// loadDevices reads the devices and the packed apps on each that can be
// read.
func (m model) loadDevices() tea.Cmd {
	ctx, svc, n := m.ctx, m.svc, m.read
	return func() tea.Msg {
		devs, err := svc.Devices(ctx, nil)
		if err != nil {
			return devicesMsg{read: n, err: err}
		}
		msg := devicesMsg{read: n, devs: devs, apps: map[string][]core.InstalledApp{}, appsErr: map[string]error{}}
		for _, d := range devs {
			// Only a device adb may talk to has apps to list.
			if d.State != "device" {
				continue
			}
			list, err := svc.List(ctx, d.Serial)
			if err != nil {
				msg.appsErr[d.Serial] = err
				continue
			}
			msg.apps[d.Serial] = list
		}
		return msg
	}
}

// reload reads the devices again.
func (m model) reload() (model, tea.Cmd) {
	m.loading = true
	m.read++
	return m, m.loadDevices()
}

// tell shows a box about work that ended, or keeps it until the box open now
// is closed.
func (m model) tell(d *dialog) model {
	m.next = append(slices.Clone(m.next), d)
	return m
}

// Update takes a message and returns the state after it.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	m = next.(model)
	if m.dlg == nil && len(m.next) > 0 && !m.quitting {
		m.dlg, m.next = m.next[0], m.next[1:]
	}
	// Whatever this began, or lets go on, moves.
	m, tick := m.animate()
	if tick == nil {
		return m, cmd
	}
	return m, tea.Batch(cmd, tick)
}

// update is Update before the boxes that wait are looked at.
func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.BackgroundColorMsg:
		// The terminal said what its background is: colours for it.
		m.th = newTheme(msg.IsDark(), m.th.plain)
		return m, nil
	case tea.ColorProfileMsg:
		// How many colours the terminal has, told at the start and again if
		// it answers that it has more.
		m.th = newTheme(m.th.dark, noColor() || tooFew(msg.Profile))
		return m, nil
	case tickMsg:
		if !m.busy() {
			m.ticking = false
			return m, nil
		}
		m.spin++
		m.now = time.Now()
		return m, m.tickCmd()
	case devicesMsg:
		if msg.read != m.read {
			return m, nil
		}
		return m.gotDevices(msg).retarget()
	case folderMsg:
		return m.gotFolder(msg), nil
	case inspectMsg:
		return m.gotInspect(msg)
	case planMsg:
		return m.gotPlan(msg), nil
	case progressMsg:
		return m.gotProgress(msg)
	case setMsg:
		return m.gotSet(msg)
	case reportMsg:
		return m.gotReport(msg), nil
	case startMsg:
		return m.gotStart(msg), nil
	case keyInfoMsg:
		return m.gotKeyInfo(msg), nil
	case keyDoneMsg:
		return m.gotKeyDone(msg)
	case openedMsg:
		return m.gotOpened(msg), nil
	case tea.PasteMsg:
		if m.tooSmall() || m.quitting {
			return m, nil
		}
		// Pasted text goes to the field that has the cursor. On the file page
		// it is a path, also when a file is dropped on the terminal: the box
		// for one opens with it.
		if m.dlg == nil && m.screen == scrWizard && m.wiz.step == wFile {
			m.dlg = m.pathBox()
		}
		if m.dlg != nil && len(m.dlg.fields) > 0 {
			m.dlg.fields[m.dlg.focus].paste(msg.Content)
			m.dlg.err = ""
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.keyPress(msg)
	case tea.MouseClickMsg:
		return m.click(msg.Mouse())
	case tea.MouseWheelMsg:
		// The wheel moves the selection, as the arrows do.
		switch msg.Mouse().Button {
		case tea.MouseWheelUp:
			return m.keyPress(tea.KeyPressMsg{Code: tea.KeyUp})
		case tea.MouseWheelDown:
			return m.keyPress(tea.KeyPressMsg{Code: tea.KeyDown})
		}
	}
	return m, nil
}

// gotDevices takes the devices read, keeping the one selected where it
// is still there.
func (m model) gotDevices(msg devicesMsg) model {
	m.loading, m.loaded, m.err = false, true, msg.err
	if _, ok := m.device(); ok {
		m.was = m.selected()
	}
	if msg.err != nil {
		// The screens show the error in the devices' place: none of those
		// read before stays for a key to act on unseen.
		m.devices, m.apps, m.appsErr, m.focus = nil, map[string][]core.InstalledApp{}, map[string]error{}, 0
		return m
	}
	m.devices, m.apps, m.appsErr = msg.devs, msg.apps, msg.appsErr
	// What a device and an app say of themselves, their makers' words, is
	// drawn in many places: made plain once, here.
	for i := range m.devices {
		m.devices[i].Android = clean(m.devices[i].Android)
	}
	for _, apps := range m.apps {
		for i := range apps {
			a := &apps[i]
			a.Label, a.VersionName, a.RuntimeVersion, a.Problem = clean(a.Label), clean(a.VersionName), clean(a.RuntimeVersion), clean(a.Problem)
		}
	}
	// An app that is gone leaves the one now in its place selected; a device
	// that is gone, the first device and its first app.
	m.dev = 0
	m, _ = m.sel(m.was)
	if d, _ := m.device(); d.Serial != m.was.serial {
		m.app = 0
	}
	if next, ok := m.sel(m.land); ok {
		m = next
		m.focus = 1
	}
	m.land = place{}
	m.app = min(m.app, max(0, len(m.appsOn())-1))
	if len(m.appsOn()) == 0 {
		m.focus = 0
	}
	if d, ok := m.deviceBySerial(m.ap.serial); ok && ready(d) {
		m.ap.dev = d
	}
	// An open app's page with nothing waiting to be applied shows the
	// device's own values again, and where each comes from: after Apply,
	// a value a property still overrides shows as the property's.
	if m.screen == scrApp && len(m.ap.pending()) == 0 {
		for _, a := range m.apps[m.ap.serial] {
			if a.Package == m.ap.app.Package {
				m.ap.app, m.ap.settings = a, maps.Clone(a.Settings)
				if m.ap.settings == nil {
					m.ap.settings = core.Settings{}
				}
			}
		}
	}
	return m
}

// device is the selected device.
func (m model) device() (core.Device, bool) {
	if m.dev < 0 || m.dev >= len(m.devices) {
		return core.Device{}, false
	}
	return m.devices[m.dev], true
}

// appsOn are the packed apps on the selected device.
func (m model) appsOn() []core.InstalledApp {
	d, ok := m.device()
	if !ok {
		return nil
	}
	return m.apps[d.Serial]
}

// deviceBySerial finds a device by its serial.
func (m model) deviceBySerial(serial string) (core.Device, bool) {
	for _, d := range m.devices {
		if d.Serial == serial {
			return d, true
		}
	}
	return core.Device{}, false
}

// keyName is a key as the screens name it, a letter in lower case: p packs
// with Caps Lock on too.
func keyName(k tea.KeyPressMsg) string { return strings.ToLower(k.String()) }

// keyPress takes a key: a box over the screen first, then the open
// screen's own keys.
func (m model) keyPress(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.quitting {
		return m, nil
	}
	if m.tooSmall() {
		// No screen is drawn for a key to work on, so none does but the ones
		// that quit. What they ask first is named there, and asked once
		// there is room.
		if key := keyName(k); key == "ctrl+c" || (key == "q" && m.dlg == nil) {
			m.dlg = nil
			return m.quit()
		}
		return m, nil
	}
	if m.dlg != nil {
		return m.dialogKey(k)
	}
	// A toast says what the last key did; the next key moves on from it.
	m.toast = nil
	if keyName(k) == "ctrl+c" {
		return m.quit()
	}
	switch m.screen {
	case scrHelp:
		switch keyName(k) {
		case "esc", "?", "q", "enter", "backspace":
			m.screen = m.helpFrom
		case "up":
			m.helpAt = max(0, min(m.helpAt, m.helpMore())-1)
		case "down":
			m.helpAt = min(m.helpAt+1, m.helpMore())
		case "pgup":
			m.helpAt = max(0, min(m.helpAt, m.helpMore())-m.helpRows())
		case "pgdown":
			m.helpAt = min(m.helpAt+m.helpRows(), m.helpMore())
		}
		return m, nil
	case scrWizard:
		return m.wizardKey(k)
	case scrApp:
		return m.appKey(k)
	case scrKey:
		return m.keyScreenKey(k)
	}
	return m.homeKey(k)
}

// help opens the list of keys, to return to this screen.
func (m model) help() (tea.Model, tea.Cmd) {
	m.helpFrom, m.screen, m.helpAt = m.screen, scrHelp, 0
	return m, nil
}

// quit ends the program, asking first when a pack would be cut short or
// changes on an app's page would be lost. A pack that is stopped is waited
// for: it deletes its files before it ends.
func (m model) quit() (tea.Model, tea.Cmd) {
	r := m.wiz.run
	if r == nil || r.ended {
		// Those on their way to the device count too: quitting cuts them off.
		open := m.screen == scrApp || (m.screen == scrHelp && m.helpFrom == scrApp)
		if n := len(m.ap.pending()); open && n > 0 {
			m.dlg = &dialog{
				cat: catWarn, mark: "?", title: "Quit without applying?", text: []string{notApplied(n)}, yes: "Quit",
				ok: func(m model) (model, tea.Cmd) { return m, tea.Quit },
			}
			return m, nil
		}
		return m, tea.Quit
	}
	leave := func(m model) (model, tea.Cmd) {
		r.stop()
		m.dlg, m.quitting = nil, true
		return m, func() tea.Msg {
			r.await()
			return tea.Quit()
		}
	}
	if r.stopping {
		// Stopped already, which was asked about then.
		return leave(m)
	}
	m.dlg = &dialog{
		cat: catWarn, mark: "?", title: "Stop " + m.doing() + " and quit?",
		text: []string{m.stopWords()}, run: r, yes: "Stop and quit", ok: leave,
	}
	return m, nil
}

// runState is a pack under way: how far each of its steps has gone, and
// its end once it comes.
type runState struct {
	cancel context.CancelFunc
	serial string // the device installed on; "" to only pack
	device string // its name, as the screen says it
	going  going  // how the app gets there, as it was when this began
	steps  []core.Step
	// stopping is set once the person stopped it; ended once it has.
	stopping bool
	ended    bool

	// The service reports steps from its own goroutine: the last of each
	// is kept here, and one wake-up waits for the screen, so a service that
	// reports often never waits for the screen to draw.
	mu     sync.Mutex
	latest []core.Step
	wake   chan struct{}
	done   chan runDoneMsg

	// over is closed when the work has ended, its files cleaned up. Whoever
	// leaves waits for it, but no longer than limit allows: the one limit
	// for all who wait, counted from the first.
	over  chan struct{}
	limit func() <-chan struct{}
}

// stopWait is how long a pack told to stop may take to clean up before the
// program ends without it. Deleting a few files takes no time; a device
// that does not answer may never let go.
const stopWait = 5 * time.Second

// newRun is a pack about to start, which cancel stops.
func newRun(cancel context.CancelFunc) *runState {
	return &runState{
		cancel: cancel, wake: make(chan struct{}, 1), done: make(chan runDoneMsg, 1), over: make(chan struct{}),
		limit: sync.OnceValue(func() <-chan struct{} {
			c := make(chan struct{})
			time.AfterFunc(stopWait, func() { close(c) })
			return c
		}),
	}
}

// await returns once the work has ended, or when it takes too long.
func (r *runState) await() {
	select {
	case <-r.over:
	case <-r.limit():
	}
}

// stop tells the work to stop, and the screen that it will.
func (r *runState) stop() {
	r.stopping = true
	r.cancel()
}

// record keeps a step's progress and wakes the screen.
func (r *runState) record(s core.Step) {
	r.mu.Lock()
	found := false
	for i := range r.latest {
		if r.latest[i].Name == s.Name {
			r.latest[i], found = s, true
		}
	}
	if !found {
		r.latest = append(r.latest, s)
	}
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// snapshot is a copy of every step's progress so far.
func (r *runState) snapshot() []core.Step {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]core.Step(nil), r.latest...)
}

// wait is the pack's next word: how far it has gone, and its end with it
// when it has ended.
func (r *runState) wait() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-r.wake:
			return progressMsg{run: r, steps: r.snapshot()}
		case d := <-r.done:
			return progressMsg{run: r, steps: r.snapshot(), then: &d}
		}
	}
}
