package tui

import (
	"crypto/sha256"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// keyPage is the signing key's page.
type keyPage struct {
	loading bool
	working bool
	info    core.KeyInfo
	err     error
}

// openKey opens the signing key's page and reads the key.
func (m model) openKey() (tea.Model, tea.Cmd) {
	m.screen, m.key = scrKey, keyPage{loading: true}
	return m.readKey()
}

// readKey reads what the key is.
func (m model) readKey() (model, tea.Cmd) {
	kk, ctx := m.svc, m.ctx
	m.key.loading = true
	return m, func() tea.Msg {
		info, err := kk.KeyInfo(ctx)
		return keyInfoMsg{info: info, err: err}
	}
}

// gotKeyInfo shows the key read.
func (m model) gotKeyInfo(msg keyInfoMsg) model {
	m.key.loading, m.key.info, m.key.err = false, msg.info, msg.err
	return m
}

// minPassword is the shortest password a key is exported with.
const minPassword = 8

// exportBox asks where to save the key and the password to lock it with.
func (m model) exportBox() *dialog {
	home, paths := m.fs.home(), m.fs.paths()
	start := m.tilde(paths.join(home, "arm32on64-signing-key.json"))
	fields := []field{
		{label: "Save to", value: []rune(start), paths: &paths},
		{label: "Password", mask: true, hint: "8 characters or more"},
		{label: "Password again", mask: true},
	}
	kk := m.svc
	return &dialog{cat: catNeeds, mark: block, title: "Export the signing key", fields: fields, yes: "Export",
		text: []string{"The file holds the key, locked with the password."},
		ok: func(m model) (model, tea.Cmd) {
			f := m.dlg.fields
			path := paths.untilde(bare(f[0].text()), home)
			switch {
			case path == "":
				m.dlg.err, m.dlg.focus = "Type where to save it.", 0
				return m, nil
			case len(f[1].value) < minPassword:
				m.dlg.err, m.dlg.focus = "The password needs 8 characters or more.", 1
				return m, nil
			case f[1].text() != f[2].text():
				m.dlg.err, m.dlg.focus = "The two passwords differ.", 2
				return m, nil
			}
			if e, err := m.fs.stat(path); err == nil {
				m.dlg.err, m.dlg.focus = "A file is there already: choose another name.", 0
				if e.dir {
					m.dlg.err = "That is a folder: add a file name."
				}
				return m, nil
			}
			pass, ctx := f[1].text(), m.ctx
			m.dlg = nil
			m.key.working = true
			return m, func() tea.Msg {
				return keyDoneMsg{export: true, path: path, err: kk.ExportKey(ctx, path, pass)}
			}
		}}
}

// importBox asks for the key's file and its password, then whether to
// replace the key.
func (m model) importBox() *dialog {
	home, paths := m.fs.home(), m.fs.paths()
	fields := []field{
		{label: "Key file", hint: "~/arm32on64-signing-key.json", paths: &paths},
		{label: "Password", mask: true},
	}
	kk := m.svc
	return &dialog{cat: catNeeds, mark: block, title: "Import a signing key", fields: fields, yes: "Next",
		ok: func(m model) (model, tea.Cmd) {
			f := m.dlg.fields
			path := paths.untilde(bare(f[0].text()), home)
			if path == "" {
				m.dlg.err, m.dlg.focus = "Type where the key file is.", 0
				return m, nil
			}
			if e, err := m.fs.stat(path); err != nil || e.dir {
				m.dlg.err, m.dlg.focus = "No file is at "+m.tilde(path)+".", 0
				return m, nil
			}
			pass := f[1].text()
			if pass == "" {
				m.dlg.err, m.dlg.focus = "Type the password the key was exported with.", 1
				return m, nil
			}
			doImport := func(m model) (model, tea.Cmd) {
				ctx := m.ctx
				m.dlg = nil
				m.key.working = true
				return m, func() tea.Msg {
					old, err := kk.ImportKey(ctx, path, pass)
					return keyDoneMsg{path: path, old: old, err: err}
				}
			}
			old := "The key " + shortPrint(m.key.info.Fingerprint)
			switch {
			case m.key.err != nil:
				// Something is there, if only a damaged file: no less to ask
				// about, and it may be possible to mend.
				old = "The key there is now, which cannot be read,"
			case !m.key.info.Exists:
				return doImport(m)
			}
			// A key is there: say which is replaced by which, and ask.
			m.dlg = &dialog{cat: catWarn, mark: "?", title: "Replace the signing key?",
				text: []string{old + " is replaced by the one in " + paths.base(path) + " and kept beside it."},
				yes:  "Replace", ok: doImport}
			return m, nil
		}}
}

// gotKeyDone says how the export or the import went.
func (m model) gotKeyDone(msg keyDoneMsg) (tea.Model, tea.Cmd) {
	m.key.working = false
	where := m.tilde(msg.path)
	switch {
	case msg.err != nil && msg.export:
		return m.tell(errorBox("Could not export the key", msg.err)), nil
	case msg.err != nil:
		return m.tell(errorBox("Could not import the key", msg.err)), nil
	case msg.export && m.screen == scrWizard && m.wiz.step == wDone:
		// Kept from the last page: its line says so, and the next thing to do
		// is chosen.
		m.wiz.kept, m.wiz.action = msg.path, 0
		return m, nil
	case msg.export:
		m.toast = &toast{cat: catNative, text: "Exported the key to " + where}
		return m, nil
	}
	m.toast = &toast{cat: catNative, text: "Imported the key from " + where}
	if msg.old != "" {
		// Where the key before it went, as the question before said it would.
		m.toast.text = "Imported the key; the old one is " + m.fs.paths().base(msg.old)
	}
	return m.readKey()
}

// keyScreenKey takes a key on the signing key's page.
func (m model) keyScreenKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch keyName(k) {
	case "q":
		return m.quit()
	case "?":
		return m.help()
	case "esc", "backspace":
		m.screen = scrHome
	case "e":
		if m.key.info.Exists && !m.key.working {
			m.dlg = m.exportBox()
		}
	case "i":
		if !m.key.working && !m.key.loading {
			m.dlg = m.importBox()
		}
	}
	return m, nil
}

// shortPrint is a fingerprint as its first and last four characters, as
// people compare keys at a glance.
func shortPrint(fp string) string {
	fp = strings.ToLower(strings.ReplaceAll(fp, ":", ""))
	if len(fp) < 8 {
		return fp
	}
	return fp[:4] + " … " + fp[len(fp)-4:]
}

// groups writes a fingerprint in groups of four, n groups a line, in
// lower case as `arm32on64 key show` and apksigner print it.
func groups(fp string, n int) []string {
	fp = strings.ToLower(strings.ReplaceAll(fp, ":", ""))
	var gs []string
	for len(fp) > 0 {
		k := min(4, len(fp))
		gs = append(gs, fp[:k])
		fp = fp[k:]
	}
	var out []string
	for len(gs) > 0 {
		k := min(n, len(gs))
		out = append(out, strings.Join(gs[:k], " "))
		gs = gs[k:]
	}
	return out
}

// keyArt draws a fingerprint as a small picture, the same key always the
// same picture: two computers' keys are told apart at a glance. A grid of
// 8×8 pixels mirrored to 16×8, two to a cell, in the muted ink: it is
// there to compare, not to read.
func (t theme) keyArt(fp string) []string {
	sum := sha256.Sum256([]byte(strings.ToUpper(strings.ReplaceAll(fp, ":", ""))))
	// on is whether pixel x, y of the left half is set: a bit of the sum.
	on := func(x, y int) bool { return sum[y]>>uint(x)&1 == 1 }
	if markSet == MarksASCII {
		var out []string
		for y := 0; y < 8; y += 2 {
			var b strings.Builder
			for x := 0; x < 16; x++ {
				hx := x
				if x >= 8 {
					hx = 15 - x
				}
				if on(hx, y) || on(hx, y+1) {
					b.WriteByte('#')
				} else {
					b.WriteByte(' ')
				}
			}
			out = append(out, fg(t.muted).Render(b.String()))
		}
		return out
	}
	var out []string
	for y := 0; y < 8; y += 2 {
		var b strings.Builder
		for x := 0; x < 16; x++ {
			hx := x
			if x >= 8 {
				hx = 15 - x
			}
			hi, lo := on(hx, y), on(hx, y+1)
			switch {
			case hi && lo:
				b.WriteString("█")
			case hi:
				b.WriteString("▀")
			case lo:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		out = append(out, fg(t.muted).Render(b.String()))
	}
	return out
}

// keyView is the signing key's page: what signs the packed apps, its
// fingerprint and picture, where it is kept.
func (m model) keyView() string {
	t := m.th
	k := m.key
	head := m.header("Signing key")
	w := m.width - 4
	var body []string
	switch {
	case k.loading:
		body = []string{"  " + m.spinner() + " " + fg(t.muted).Render("Reading the key")}
	case k.err != nil:
		body = []string{"  " + bold(t.cat[catFail]).Render("✗ Could not read the key")}
		for _, l := range wrap(sentence(k.err), w) {
			body = append(body, "  "+fg(t.ink).Render(l))
		}
	case !k.info.Exists:
		body = []string{"  " + bold(t.ink).Render("No key yet"), "  " + fg(t.muted).Render(fit("The first pack makes one; or import one from another computer.", w))}
	default:
		info := k.info
		text := []string{bold(t.cat[catNative]).Render("Packed apps are signed with this key"), "",
			bold(t.ink).Render("Fingerprint")}
		// Eight groups a line where they fit beside the picture, else four.
		per := 8
		if w-16-4 < 8*5-1 {
			per = 4
		}
		for _, l := range groups(info.Fingerprint, per) {
			text = append(text, fg(t.ink).Render(l))
		}
		art := t.keyArt(info.Fingerprint)
		body = append(body, "")
		// The picture beside the fingerprint, as a face beside a name.
		for i := 0; i < max(len(art), len(text)); i++ {
			a, tx := strings.Repeat(" ", 16), ""
			if i < len(art) {
				a = art[i]
			}
			if i < len(text) {
				tx = text[i]
			}
			body = append(body, "  "+a+"    "+tx)
		}
		body = append(body, "")
		created := ""
		if !info.Created.IsZero() {
			created = info.Created.Format("Jan 2, 2006")
		}
		for _, l := range m.facts(w, [2]string{"Algorithm", info.Algorithm}, [2]string{"Created", created},
			[2]string{"Kept at", middle(m.tilde(info.Path), w-12)}) {
			body = append(body, "  "+l)
		}
	}
	keys := [][2]string{}
	if k.info.Exists {
		keys = append(keys, [2]string{"e", "Export"})
	}
	keys = append(keys, [2]string{"i", "Import"}, [2]string{"esc", "Back"}, [2]string{"?", "Help"})
	status := m.status("")
	if k.working {
		status = " " + m.spinner() + " " + fg(t.muted).Render("Working on the key")
	}
	return m.page(head, body, status, m.keyBar(keys))
}
