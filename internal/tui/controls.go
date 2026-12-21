package tui

import (
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// controlsMsg is what came of reading, setting or clearing an app's controller mapping, with the page that asked and
// what it asked: "" to read, "import" with the file, or "clear".
type controlsMsg struct {
	from appPage
	what string
	file string
	res  core.ControlsResult
	err  error
}

// controlsWords say what an app's mapping has, for its page: how many places, or that it has none.
func controlsWords(a core.InstalledApp) string {
	switch a.Controls {
	case 0:
		return "None"
	case 1:
		return "1 place"
	}
	return plural(a.Controls, "place", "places")
}

// readControls asks the device for the open app's mapping, which a box then shows.
func (m model) readControls() (tea.Model, tea.Cmd) {
	return m.controlsCall("", "", core.Controls{})
}

// controlsCall reads the open app's mapping, or puts c in its place (what: "import" from file, or "clear").
func (m model) controlsCall(what, file string, c core.Controls) (tea.Model, tea.Cmd) {
	p := &m.ap
	p.working = true
	ctx, svc, from := m.ctx, m.svc, *p
	return m, func() tea.Msg {
		var res core.ControlsResult
		var err error
		if what == "" {
			res, err = svc.Controls(ctx, from.serial, from.app.Package)
		} else {
			res, err = svc.SetControls(ctx, from.serial, from.app.Package, c)
		}
		return controlsMsg{from: from, what: what, file: file, res: res, err: err}
	}
}

// gotControls shows the mapping read in a box, or says what a change did.
func (m model) gotControls(msg controlsMsg) (tea.Model, tea.Cmd) {
	p := &m.ap
	if p.opened == msg.from.opened {
		p.working = false
	}
	// The runtime in the app is from before the mapping: a new one has it.
	if old := (*core.RefreshError)(nil); errors.As(msg.err, &old) && m.screen == scrApp && p.opened == msg.from.opened && m.dlg == nil {
		return m.askRefresh(msg.from.dev, msg.from.app, sentence(errors.New(old.Why)), p.pending())
	}
	label := msg.from.app.Label
	if msg.err != nil {
		title := map[string]string{"": "Could not read the controller of ", "import": "Could not import the controller of ", "clear": "Could not clear the controller of "}[msg.what]
		return m.tell(errorBox(title+label, msg.err)), nil
	}
	if p.same(msg.from) {
		p.app.Controls = msg.res.Controls.Count()
	}
	switch msg.what {
	case "import":
		// How many places it has, the page says beside it.
		m.toast = &toast{cat: catNative, text: "Imported the controller of " + label}
		return m.reload()
	case "clear":
		m.toast = &toast{cat: catNative, text: "Cleared the controller of " + label}
		return m.reload()
	}
	if m.screen != scrApp || !p.same(msg.from) {
		return m, nil
	}
	m.dlg = m.controlsBox(msg.res.Controls)
	return m, nil
}

// controlsBox shows an app's mapping: where each control presses, a layout at a time, and the keys that import, export
// and clear it.
func (m model) controlsBox(c core.Controls) *dialog {
	label := m.ap.app.Label
	d := &dialog{cat: catNeeds, mark: block, title: "Controller of " + label}
	if c.Count() == 0 {
		d.text = []string{label + " has no controller mapping. Its settings screen on the phone places one, or i imports one from a file."}
	} else {
		d.text = []string{"Where the controller presses the window, across and down it:"}
		for _, layout := range []struct {
			name   string
			places []core.Place
		}{{"In landscape", c.Landscape}, {"In portrait", c.Portrait}} {
			if len(layout.places) == 0 {
				continue
			}
			lines := []string{layout.name}
			for _, p := range layout.places {
				lines = append(lines, core.ControlWords[p.Control]+": "+core.PlaceWords(p))
			}
			d.text = append(d.text, strings.Join(lines, "\n"))
		}
	}
	d.more = []dialogKey{{key: "i", words: "Import", do: func(m model) (model, tea.Cmd) {
		m.dlg = m.importControlsBox()
		return m, nil
	}}}
	if c.Count() > 0 {
		d.more = append(d.more, dialogKey{key: "e", words: "Export", do: func(m model) (model, tea.Cmd) {
			m.dlg = m.exportControlsBox(c)
			return m, nil
		}}, dialogKey{key: "x", words: "Clear", do: func(m model) (model, tea.Cmd) {
			m.dlg = &dialog{cat: catWarn, mark: "?", title: "Clear the controller of " + label + "?",
				text: []string{"Its " + c.Words() + " go."}, yes: "Clear",
				ok: func(m model) (model, tea.Cmd) {
					m.dlg = nil
					mm, cmd := m.controlsCall("clear", "", core.Controls{})
					return mm.(model), cmd
				}}
			return m, nil
		}})
	}
	return d
}

// importControlsBox asks for a mapping's file, checks it, and puts it in the place of the app's own.
func (m model) importControlsBox() *dialog {
	home, paths := m.fs.home(), m.fs.paths()
	fields := []field{{label: "Mapping file", hint: "~/" + m.ap.app.Package + "-controls.txt", paths: &paths}}
	return &dialog{cat: catNeeds, mark: block, title: "Import a controller for " + m.ap.app.Label, fields: fields, yes: "Import",
		ok: func(m model) (model, tea.Cmd) {
			path := paths.untilde(bare(m.dlg.fields[0].text()), home)
			if path == "" {
				m.dlg.err = "Type where the file is."
				return m, nil
			}
			// The command line's standard input, which the interface has none of.
			if path == "-" {
				m.dlg.err = "Type a file's name."
				return m, nil
			}
			if e, err := m.fs.stat(path); err != nil || e.dir {
				m.dlg.err = "No file is at " + m.tilde(path) + "."
				return m, nil
			}
			// What is wrong in it, by its line, while the box is still there to type another.
			c, err := m.fs.readControls(path)
			if err != nil {
				m.dlg.err = sentence(err)
				return m, nil
			}
			if c.Count() == 0 {
				m.dlg.err = "It has no places."
				return m, nil
			}
			m.dlg = nil
			mm, cmd := m.controlsCall("import", path, c)
			return mm.(model), cmd
		}}
}

// exportControlsBox asks where to save an app's mapping, and saves it there.
func (m model) exportControlsBox(c core.Controls) *dialog {
	home, paths := m.fs.home(), m.fs.paths()
	start := m.tilde(paths.join(home, m.ap.app.Package+"-controls.txt"))
	fields := []field{{label: "Save to", value: []rune(start), paths: &paths}}
	label := m.ap.app.Label
	return &dialog{cat: catNeeds, mark: block, title: "Export the controller of " + label, fields: fields, yes: "Export",
		ok: func(m model) (model, tea.Cmd) {
			path := paths.untilde(bare(m.dlg.fields[0].text()), home)
			if path == "" {
				m.dlg.err = "Type where to save it."
				return m, nil
			}
			// The command line's standard output, which the interface has none of.
			if path == "-" {
				m.dlg.err = "Type a file's name."
				return m, nil
			}
			if e, err := m.fs.stat(path); err == nil && e.dir {
				m.dlg.err = "That is a folder: add a file name."
				return m, nil
			}
			if err := m.fs.writeControls(path, c); err != nil {
				m.dlg.err = sentence(err)
				return m, nil
			}
			m.dlg = nil
			m.toast = &toast{cat: catNative, text: "Exported the controller of " + label + " to " + m.tilde(path)}
			return m, nil
		}}
}
