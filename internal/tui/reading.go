package tui

import (
	"errors"
	"maps"
	"slices"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// reading is one reading of the devices while it goes on: the newest list
// there is, and a word to the screen whenever there is a newer one.
type reading struct {
	mu   sync.Mutex // the service writes what the screen reads
	devs []core.Device
	err  error
	over bool          // every device has answered, or had its time
	wake chan struct{} // holds one word: two lists in a row are read as the second
}

// tell keeps the newest list and wakes the screen.
func (r *reading) tell(devs []core.Device, err error, over bool) {
	r.mu.Lock()
	r.devs, r.err, r.over = devs, err, over
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
		// The word is there already, and the list it leads to is this one.
	}
}

// wait is the next list, as the answer to the reading numbered n.
func (r *reading) wait(n int) tea.Cmd {
	return func() tea.Msg {
		<-r.wake
		r.mu.Lock()
		defer r.mu.Unlock()
		return devicesMsg{read: n, from: r, devs: r.devs, err: r.err, over: r.over}
	}
}

// loadDevices reads the devices. The list comes at once and grows as each
// device says what it is, so one that says nothing holds up its own row.
func (m model) loadDevices() tea.Cmd {
	ctx, svc := m.ctx, m.svc
	r := &reading{wake: make(chan struct{}, 1)}
	return tea.Batch(func() tea.Msg {
		devs, err := svc.Devices(ctx, func(devs []core.Device) { r.tell(devs, nil, false) })
		// A snapshot's service stops here, for the frame in between.
		if !errors.Is(err, errStillRunning) {
			r.tell(devs, err, true)
		}
		return nil
	}, r.wait(m.read))
}

// loadApps reads the packed apps on one device.
func (m model) loadApps(serial string) tea.Cmd {
	ctx, svc, n := m.ctx, m.svc, m.read
	return func() tea.Msg {
		apps, err := svc.List(ctx, serial)
		if errors.Is(err, errStillRunning) {
			return nil
		}
		return appsMsg{read: n, serial: serial, apps: apps, err: err}
	}
}

// reload reads the devices again. What is known of them stays on the screen
// until there is something newer.
func (m model) reload() (model, tea.Cmd) {
	m.loading, m.asking, m.listing = true, true, nil
	m.read++
	// Whoever asks for the devices again gets a suggestion again.
	m.wiz.to.gone = false
	return m, m.loadDevices()
}

// gotDevices takes the devices as far as they are known, keeps the one
// selected where it is still there, and has the packed apps read on those
// that have answered.
func (m model) gotDevices(msg devicesMsg) (model, tea.Cmd) {
	m = m.remember()
	m.loaded, m.err, m.asking = true, msg.err, !msg.over
	if msg.err != nil {
		// The screens show the error in the devices' place: none of those
		// read before stays for a key to act on unseen.
		m.devices, m.apps, m.appsErr, m.focus = nil, map[string][]core.InstalledApp{}, map[string]error{}, 0
		m.loading, m.listing, m.land = false, nil, place{}
		return m, nil
	}
	known, apps, appsErr := m.devices, m.apps, m.appsErr
	m.devices, m.apps, m.appsErr = slices.Clone(msg.devs), map[string][]core.InstalledApp{}, map[string]error{}
	m.listing = maps.Clone(m.listing)
	if m.listing == nil {
		m.listing = map[string]bool{}
	}
	var read []tea.Cmd
	for i := range m.devices {
		d := &m.devices[i]
		// What a device says of itself, its maker's words, is drawn in many
		// places: made plain once, here.
		d.Android = clean(d.Android)
		if _, asked := m.listing[d.Serial]; ready(*d) && !asked {
			m.listing[d.Serial] = true
			read = append(read, m.loadApps(d.Serial))
		}
		if j := slices.IndexFunc(known, func(k core.Device) bool { return k.Serial == d.Serial }); j >= 0 {
			switch {
			case d.State == core.Asking && ready(known[j]):
				// Asked again: it is what it was until it answers.
				*d = known[j]
			case d.Model == "":
				// It says nothing now, and is still called what it was.
				d.Model = known[j].Model
			}
		}
		// Its apps from before, until they are read anew.
		if list, ok := apps[d.Serial]; ok && ready(*d) {
			m.apps[d.Serial] = list
		}
		if err := appsErr[d.Serial]; err != nil && ready(*d) {
			m.appsErr[d.Serial] = err
		}
	}
	if d, ok := m.deviceBySerial(m.ap.serial); ok && ready(d) {
		m.ap.dev = d
	}
	return m.reselect(), tea.Batch(read...)
}

// gotApps takes the packed apps of one device.
func (m model) gotApps(msg appsMsg) model {
	m = m.remember()
	m.listing = maps.Clone(m.listing)
	m.listing[msg.serial] = false
	if d, ok := m.deviceBySerial(msg.serial); ok && ready(d) {
		m.apps, m.appsErr = maps.Clone(m.apps), maps.Clone(m.appsErr)
		delete(m.apps, msg.serial)
		delete(m.appsErr, msg.serial)
		if msg.err != nil {
			m.appsErr[msg.serial] = msg.err
		} else {
			// What an app says of itself is its maker's too.
			for i := range msg.apps {
				a := &msg.apps[i]
				a.Label, a.VersionName, a.RuntimeVersion, a.Problem = clean(a.Label), clean(a.VersionName), clean(a.RuntimeVersion), clean(a.Problem)
			}
			m.apps[msg.serial] = msg.apps
		}
	}
	// An open app's page with nothing waiting to be applied shows the
	// device's own values again, and where each comes from: after Apply, a
	// value a property still goes over shows as the property's.
	if m.screen == scrApp && m.ap.serial == msg.serial && len(m.ap.pending()) == 0 {
		for _, a := range msg.apps {
			if a.Package == m.ap.app.Package {
				m.ap.app, m.ap.settings = a, maps.Clone(a.Settings)
				if m.ap.settings == nil {
					m.ap.settings = core.Settings{}
				}
			}
		}
	}
	return m.reselect()
}

// remember keeps what is selected, before the lists change.
func (m model) remember() model {
	if _, ok := m.device(); !ok {
		return m
	}
	now := m.selected()
	if now.pkg == "" && now.serial == m.was.serial {
		// Its apps are not read yet, or not any more.
		now.pkg = m.was.pkg
	}
	m.was = now
	return m
}

// reselect selects what was selected before the lists changed, and an app
// just installed once the lists have it. It settles whether anything is
// still being read.
func (m model) reselect() model {
	m.loading = m.asking
	for _, reads := range m.listing {
		m.loading = m.loading || reads
	}
	// An app that is gone leaves the one now in its place selected; a device
	// that is gone, the first device and its first app.
	m.dev = 0
	m, _ = m.sel(m.was)
	if d, _ := m.device(); d.Serial != m.was.serial {
		m.app = 0
	}
	if d, _ := m.device(); !m.picked && !ready(d) {
		m.dev = max(0, slices.IndexFunc(m.devices, ready))
	}
	if next, ok := m.sel(m.land); ok {
		m = next
		m.focus, m.land = 1, place{}
	}
	if !m.loading {
		m.land = place{}
	}
	m.app = min(m.app, max(0, len(m.appsOn())-1))
	if len(m.appsOn()) == 0 {
		m.focus = 0
	}
	return m
}

// appsKnown reports whether a device's packed apps were read, or could not
// be: until then nothing is said of them.
func (m model) appsKnown(serial string) bool {
	_, read := m.apps[serial]
	return read || m.appsErr[serial] != nil
}
