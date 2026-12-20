package tui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kanggu12/arm32on64/internal/core"
)

// The least screen the interface lays out on; below it, it says so.
const (
	minWidth  = 60
	minHeight = 18
)

// wide is the width from which the home screen and an app's page are two
// panes side by side.
const wide = 100

// View draws the open screen, and a box over it if one is open.
func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "arm32on64"
	// Clicks and the wheel; the keys do everything they do.
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// render is the screen as text, every line exactly the width, as many
// lines as the height.
func (m model) render() string {
	if m.tooSmall() {
		return marks(m.small())
	}
	var body string
	switch m.screen {
	case scrHelp:
		body = m.helpView()
	case scrWizard:
		body = m.wizardView()
	case scrApp:
		body = m.appView()
	case scrKey:
		body = m.keyView()
	default:
		body = m.homeView()
	}
	if m.dlg != nil {
		// The keys are the box's while it is open.
		rows := strings.Split(body, "\n")
		rows[len(rows)-1] = fit(m.keyBar(m.dialogKeys()), m.width)
		body = m.overlay(strings.Join(rows, "\n"), m.box(*m.dlg), m.errGrowth(*m.dlg))
	}
	// The marks a console's font may lack, swapped once all is laid out.
	return marks(body)
}

// tooSmall reports whether the window has no room for any screen.
func (m model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

// small is what a screen too small to lay out shows: the mark and the
// least size, in the middle.
func (m model) small() string {
	t := m.th
	lines := []string{fg(t.muted).Render("Make the window larger"), fg(t.faint).Render(words("at least 60 × 18"))}
	if m.dlg != nil && m.width >= 24 {
		// Something waits for an answer where nobody sees it.
		lines = append(lines, "", bold(t.ink).Render(trunc(clean(m.dlg.title), m.width-2)))
	}
	if m.height >= 8 && m.width >= 24 {
		lines = append(append(t.logo(), ""), lines...)
	}
	return m.frame(m.centered(m.height, lines...))
}

// frame pads or cuts every line to exactly the screen's width and the block
// to its height, so nothing wraps and nothing is left over.
func (m model) frame(lines []string) string {
	out := make([]string, m.height)
	for i := range out {
		if i < len(lines) {
			out[i] = fit(strings.ReplaceAll(lines[i], "\n", " "), m.width)
		} else {
			out[i] = strings.Repeat(" ", m.width)
		}
	}
	return strings.Join(out, "\n")
}

// page lays out a screen: the header and the rule under it, the body, the
// status line while there is one, and the keys, a blank row over each.
func (m model) page(head string, body []string, keys string) string {
	first := ""
	if len(body) > 0 {
		first = body[0]
	}
	lines := append([]string{head, m.headerRule(first)}, body...)
	for len(lines) < m.height-2 {
		lines = append(lines, "")
	}
	if s := m.status(); s != "" {
		// The body has left these rows.
		lines[m.height-4], lines[m.height-3] = "", s
	}
	return m.frame(append(lines[:m.height-2], "", keys))
}

// bodyHeight is the rows the body has: fewer while there is a status line.
func (m model) bodyHeight() int {
	if m.status() != "" {
		return m.height - 6
	}
	return m.height - 4
}

// paneRule is the rule between two panes, quieter than any text.
func (m model) paneRule() string { return fg(m.th.rule).Render("│") }

// headerRule is the row under the header: a rule from margin to margin.
// Where a pane rule starts in the row under it, first, the two meet in a
// ┬, so the panes hang from the header.
func (m model) headerRule(first string) string {
	w := m.width - 2
	cells := []rune(strings.Repeat("─", w))
	if i := strings.Index(first, m.paneRule()); i >= 0 {
		if col := lipgloss.Width(first[:i]) - 1; col >= 0 && col < w {
			cells[col] = '┬'
		}
	}
	return " " + fg(m.th.rule).Render(string(cells))
}

// headerGap is the least room between the header's two sides: more than the
// five cells between two of its pieces, so the sides read as two.
const headerGap = 6

// turn is how far the logo's tile has moved: it rides along its slab while
// something runs and rests otherwise, so motion always means work.
func (m model) turn() int {
	if m.busy() {
		return m.spin + 1
	}
	return 0
}

// brand is the header's left side: the chip, the name and this build's
// version, what a build between releases adds to it quieter: in
// 0.1.0-dev+5ae44d5, the release it leads to stands out.
func (m model) brand() string {
	release, build := Version, ""
	if i := strings.IndexAny(Version, "-+"); i > 0 {
		release, build = Version[:i], Version[i:]
	}
	return m.th.chip(m.turn()) + " " + m.th.wordmark() + " " + fg(m.th.ink).Render(release) + fg(m.th.muted).Render(build)
}

// separator is the dot between the header's pieces, quieter than they are.
func (m model) separator() string { return fg(m.th.faint).Render("  " + sep() + "  ") }

// header is the top bar: on the left the brand and, in bold, the open
// screen's name; on the right, pieces of state, which leave last to first
// when there is no room. The brand and the screen's name always stay, the
// name cut where it is long: an app's own.
func (m model) header(where string, right ...string) string {
	left := m.brand()
	ctx := ""
	if where != "" {
		ctx = m.separator() + bold(m.th.ink).Render(where)
	}
	// try lays out a left side and right pieces, if they fit.
	try := func(l string, r []string) (string, bool) {
		rs := strings.Join(r, m.separator())
		gap := m.width - lipgloss.Width(l) - lipgloss.Width(rs) - 2
		switch {
		case len(r) == 0 && gap >= 0:
			return " " + l, true
		case len(r) == 0 || gap < headerGap:
			return "", false
		}
		return " " + l + strings.Repeat(" ", gap) + rs + " ", true
	}
	for n := len(right); n >= 0; n-- {
		if line, ok := try(left+ctx, right[:n]); ok {
			return line
		}
	}
	room := m.width - 2 - lipgloss.Width(left+m.separator())
	if where == "" || room < 2 {
		return " " + left
	}
	return " " + left + m.separator() + bold(m.th.ink).Render(trunc(where, room))
}

// dropOrder is which keys leave the bar first when it does not fit; help
// lists them all. The arrows go first: everyone knows them. The keys that
// open a feature say what there is, so they stay as long as they can, and
// help, which names every key that left, goes last. One with its words is
// that key alone: u is another one on another screen.
var dropOrder = []string{"ctrl+u", "↑↓", "←→↑↓", "tab", "~", "/", "⌫", "u Undo changes", "esc", "o", "c", "s", "k", "r", "q", "?"}

// keyBar joins keycaps to fit the width, dropping the least needed first.
func (m model) keyBar(keys [][2]string) string {
	render := func(keys [][2]string) string {
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = m.th.keyCap(k[0], k[1])
		}
		return " " + strings.Join(parts, "  ")
	}
	for _, drop := range dropOrder {
		// A cell is left at the right edge, the page's margin.
		if lipgloss.Width(render(keys)) <= m.width-1 {
			break
		}
		for i, k := range keys {
			if k[0] == drop || k[0]+" "+k[1] == drop {
				keys = append(keys[:i:i], keys[i+1:]...)
				break
			}
		}
	}
	// Still too wide: the last keys go, the first, which matter most, stay.
	for len(keys) > 1 && lipgloss.Width(render(keys)) > m.width-1 {
		keys = keys[:len(keys)-1]
	}
	return render(keys)
}

// status is the line over the keys: what is under way where the screen
// itself does not say it, or what the last key did; "" while there is
// neither.
func (m model) status() string {
	t := m.th
	under := ""
	switch {
	case m.screen == scrApp && m.ap.working:
		under = "Talking to " + m.nameOf(m.ap.dev)
	case m.key.working:
		under = "Working on the key"
	case m.toast != nil:
		mark := map[category]string{catNative: "✓", catFail: "✗", catWarn: "!", catNeeds: block, catOff: block}[m.toast.cat]
		return " " + fg(t.cat[m.toast.cat]).Render(mark+" "+clean(m.toast.text))
	case m.screen == scrHome && m.upd != nil:
		under = m.updateWords()
	case m.screen == scrHome && m.loading && m.loaded && m.read > 0:
		// The first time the rows say themselves what is not known yet.
		under = "Reading devices again"
	}
	if under == "" {
		return ""
	}
	return " " + m.spinner() + " " + fg(t.muted).Render(under)
}

// spinner is a frame of the spinner for work under way, in the brand's
// colour.
func (m model) spinner() string {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return fg(m.th.brand).Render(frames[m.spin%len(frames)])
}

// centered places lines in the middle of h rows and of the width, as one
// block aligned on its left.
func (m model) centered(h int, lines ...string) []string {
	w := 0
	for _, l := range lines {
		w = max(w, lipgloss.Width(l))
	}
	pad := strings.Repeat(" ", max(0, (m.width-w)/2))
	out := make([]string, max(0, (h-len(lines))/2))
	for _, l := range lines {
		out = append(out, pad+l)
	}
	return out
}

// overlay floats a box over the screen, which is dimmed behind it. The rows
// the box stands on, and one above and below, are cleared from edge to
// edge, so nothing behind it touches its border. grown is the rows the box
// grew by while open: it is placed as it was before them, and grows down.
func (m model) overlay(screen, box string, grown int) string {
	rows := strings.Split(screen, "\n")
	bw, bh := lipgloss.Width(box), lipgloss.Height(box)
	x, y := max(0, (m.width-bw)/2), max(2, (m.height-bh+grown)/2)
	// It still ends above the status line, which the box's rows leave free.
	y = max(2, min(y, m.height-2-bh))
	top, end := max(1, y-1), min(len(rows)-1, y+bh+1)
	for i, r := range rows {
		switch {
		// The keys stay as they are: they are the box's own.
		case i == len(rows)-1:
		case i >= top && i < end:
			rows[i] = strings.Repeat(" ", m.width)
		default:
			plain := ansi.Strip(r)
			// The rule's ┬ joins a pane rule under it: where the box's
			// rows clear that, the rule runs on, joining nothing.
			if i == 1 && top == 2 {
				plain = strings.ReplaceAll(plain, "┬", "─")
			}
			rows[i] = m.th.dim().Render(plain)
		}
	}
	out := lipgloss.NewCompositor(lipgloss.NewLayer(strings.Join(rows, "\n")), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render()
	return m.frame(strings.Split(out, "\n"))
}

// docked lays a sheet against the screen's right edge, flush with it, over
// the rows from top down; the screen beside it is dimmed and cut a cell
// short of it, so a cell of plain background parts the two and the
// sheet's own edge is the only one there.
func (m model) docked(screen string, top int, sheet []string) string {
	rows := strings.Split(screen, "\n")
	sw := lipgloss.Width(sheet[0])
	left := m.width - sw
	for i := range rows {
		// The row above the sheet is cut short too, the header's rule with
		// it, so no line runs along the sheet's top half a row away.
		if i < top-1 || i >= top+len(sheet) || i >= len(rows)-1 {
			continue
		}
		// What stands beside the sheet, dimmed and cut a cell short of it,
		// with no mark of the cut, at the end of a word: a word the cut
		// would split goes whole.
		plain := padCells(wordCut(ansi.Strip(rows[i]), left-1), left-1)
		if i == top-1 {
			rows[i] = m.th.dim().Render(plain) + strings.Repeat(" ", sw+1)
			continue
		}
		rows[i] = m.th.dim().Render(plain) + " " + sheet[i-top]
	}
	return strings.Join(rows, "\n")
}

// wordCut is plain text cut to at most w cells, ending where a word ends:
// a word the cut would split is left out whole.
func wordCut(plain string, w int) string {
	cut := ansi.Truncate(plain, w, "")
	next, _ := utf8.DecodeRuneInString(plain[len(cut):])
	last, _ := utf8.DecodeLastRuneInString(cut)
	// Cut between two letters or digits, inside a word: back to the space
	// before it. A rule or a bar is cut anywhere, as it has no words.
	if inWord(last) && inWord(next) {
		cut = strings.TrimRightFunc(cut, func(r rune) bool { return r != ' ' })
		// A dot that parted the word from the one before goes with it.
		cut = strings.TrimRight(strings.TrimRight(cut, " "), sep())
	}
	return cut
}

// inWord reports whether a character is part of a word: a letter, a
// digit, or what joins them, such as a point or a dash.
func inWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(".-_'·•:;,", r) && r != utf8.RuneError
}

// dialog is a box over the screen: a question, an error, a result, or a
// few fields to fill in.
type dialog struct {
	cat   category // its border's and title's colour
	mark  string   // before its title: ✓, ✗, ? or the brand's square
	title string
	text  []string // sentences, each wrapped on its own
	path  string   // a path shown whole on its own lines, wrapped anywhere
	// fields are typed in; focus is the one with the cursor; err says why
	// what was typed is refused, under them.
	fields []field
	focus  int
	err    string
	// yes is the ⏎ key's word; with no ok, ⏎ only closes the box.
	yes string
	ok  func(m model) (model, tea.Cmd)
	// run is the pack a question is about: the question goes with its end.
	run *runState
	// more are other keys the box answers, such as o to open a folder.
	more []dialogKey
}

// dialogKey is a key a box answers besides ⏎ and esc.
type dialogKey struct {
	key, words string
	do         func(m model) (model, tea.Cmd)
}

// boxWidth is a box's width on this screen, its border in.
func (m model) boxWidth() int { return min(64, m.width-4) }

// box draws a dialog: an opaque panel with a border in its colour.
func (m model) box(d dialog) string {
	inner := m.boxWidth() - 6
	// Its rows inside the border, where two rows clear above it, the status
	// line and the keys under it have their room.
	room := m.height - 6
	words, path := boxWords(d, inner-2), []string(nil)
	if d.path != "" {
		// What the title and the border leave it, or a third beside words.
		rows := room - 5
		if len(words) > 0 {
			rows = room / 3
		}
		path = append([]string{""}, shortPath(d.path, inner-2, rows)...)
	}
	airy := true
	over := func() int { return len(m.boxLines(d, words, path, airy)) - room }
	// On a short screen a form gives up its words first, then the blank
	// rows between its fields: the fields and the title always stay.
	if len(d.fields) > 0 && over() > 0 {
		words = nil
		airy = over() <= 0
	}
	// Anything else loses the end of its words: an error says most at its
	// start, and a long one is no reason for none.
	if n := over(); n > 0 {
		words = cutLines(words, len(words)-n, inner-2)
	}
	return lipgloss.NewStyle().BorderForeground(m.th.cat[d.cat]).Border(lipgloss.NormalBorder()).Padding(0, 2).
		Render(strings.Join(m.boxLines(d, words, path, airy), "\n"))
}

// shortPath is a path in at most rows lines of w cells, cut in its middle
// where it is longer: its start says where it is, its end what.
func shortPath(path string, w, rows int) []string {
	lines := pathLines(path, w)
	// A line breaks between two names, so how long a path fits is tried.
	for cells := w * rows; len(lines) > rows && cells > 0; cells -= 4 {
		lines = pathLines(strings.TrimRight(middle(path, cells), " "), w)
	}
	return lines
}

// boxWords are a box's sentences in lines of w cells, a blank one before
// each.
func boxWords(d dialog, w int) []string {
	var out []string
	for _, s := range d.text {
		out = append(append(out, ""), wrap(s, w)...)
	}
	return out
}

// cutLines is the first n lines, the last one ending in "…" for those that
// went; a blank line at their end goes too, and what is left then may be
// nothing.
func cutLines(lines []string, n, w int) []string {
	if n >= len(lines) {
		return lines
	}
	lines = slices.Clone(lines[:max(0, n)])
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if n := len(lines); n > 0 {
		lines[n-1] = ansi.Truncate(lines[n-1], w-1, "") + "…"
	}
	return lines
}

// boxLines are a box's lines inside its border: its title, its words and
// its path as they are laid out, and its fields, with a blank row before
// each or only before the first.
func (m model) boxLines(d dialog, words, path []string, airy bool) []string {
	t := m.th
	inner := m.boxWidth() - 6
	lines := []string{"", bold(t.cat[d.cat]).Render(d.mark+" ") + bold(t.ink).Render(trunc(clean(d.title), inner-2))}
	for _, l := range words {
		lines = append(lines, "  "+fg(t.ink).Render(l))
	}
	for _, l := range path {
		lines = append(lines, "  "+bold(t.ink).Render(l))
	}
	for i, f := range d.fields {
		if airy || i == 0 {
			lines = append(lines, "")
		}
		fl := f.view(t, inner-2, i == d.focus)
		lines = append(lines, "  "+fl[0], "  "+fl[1])
	}
	if d.err != "" {
		lines = append(lines, "")
		for i, l := range errLines(d.err, inner) {
			lead := "  " + fg(t.cat[catFail]).Render("✗ ")
			if i > 0 {
				lead = "    "
			}
			lines = append(lines, lead+fg(t.cat[catFail]).Render(l))
		}
	}
	lines = append(lines, "")
	for i := range lines {
		lines[i] = padCells(lines[i], inner)
	}
	return lines
}

// errLines are a box's error in lines inside a box inner cells wide. Three
// lines say why; a long path in it would push the fields out.
func errLines(err string, inner int) []string {
	return cutLines(wrap(err, inner-4), 3, inner-4)
}

// errGrowth is how many rows a box's error adds to it, the blank row before
// it with them: the box is placed as it is without them, and grows
// downwards, so nothing above moves when the error comes.
func (m model) errGrowth(d dialog) int {
	if d.err == "" {
		return 0
	}
	return 1 + len(errLines(d.err, m.boxWidth()-6))
}

// dialogKeys are the keys of the open box, for the key bar.
func (m model) dialogKeys() [][2]string {
	d := m.dlg
	var keys [][2]string
	switch {
	case d.ok != nil:
		keys = append(keys, [2]string{"⏎", d.yes})
	default:
		keys = append(keys, [2]string{"⏎", "Close"})
	}
	if len(d.fields) > 1 {
		keys = append(keys, [2]string{"tab", "Next field"})
	}
	if len(d.fields) > 0 {
		keys = append(keys, [2]string{"ctrl+u", "Clear"})
	}
	for _, k := range d.more {
		keys = append(keys, [2]string{k.key, k.words})
	}
	if d.ok != nil {
		keys = append(keys, [2]string{"esc", "Cancel"})
	}
	return keys
}

// dialogKey takes a key while a box is open.
func (m model) dialogKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	d := m.dlg
	switch keyName(k) {
	case "esc":
		m.dlg = nil
		return m, nil
	case "enter":
		if d.ok == nil {
			m.dlg = nil
			return m, nil
		}
		return d.ok(m)
	case "tab", "down":
		if len(d.fields) > 0 {
			d.focus = (d.focus + 1) % len(d.fields)
		}
		return m, nil
	case "shift+tab", "up":
		if len(d.fields) > 0 {
			d.focus = (d.focus + len(d.fields) - 1) % len(d.fields)
		}
		return m, nil
	case "ctrl+c":
		m.dlg = nil
		return m.quit()
	}
	if len(d.fields) > 0 {
		if d.fields[d.focus].key(k) {
			d.err = ""
		}
		return m, nil
	}
	for _, mk := range d.more {
		if keyName(k) == mk.key {
			return mk.do(m)
		}
	}
	return m, nil
}

// pathLines breaks a path into lines of w cells at most. A path has no
// spaces: it breaks after a slash, a dash, an underscore or a dot in the
// second half of a line, so whole names stay together, or else anywhere.
func pathLines(path string, w int) []string {
	var out []string
	for p := []rune(clean(path)); len(p) > 0; {
		// As many characters as the cells hold: some names' take two.
		n, cells := 0, 0
		for n < len(p) && cells+lipgloss.Width(string(p[n])) <= w {
			cells += lipgloss.Width(string(p[n]))
			n++
		}
		n = max(n, 1)
		if n < len(p) {
			for i := n; i > n/2; i-- {
				// Either slash: a Windows path parts its names with a backslash.
				if strings.ContainsRune(`/\-_.`, p[i-1]) {
					n = i
					break
				}
			}
		}
		out = append(out, string(p[:n]))
		p = p[n:]
	}
	return out
}

// errorBox is the box for an action that failed: what failed as its
// title, the service's own sentence under it, the names it may start with
// left as they are.
func errorBox(title string, err error, names ...string) *dialog {
	return &dialog{cat: catFail, mark: "✗", title: title, text: []string{sentence(err, names...)}}
}

// lowercaseNames are the words an error may start with that are written
// in small letters at the start of a sentence too: commands' names.
var lowercaseNames = map[string]bool{"adb": true, "aapt": true, "aapt2": true, "apksigner": true, "zipalign": true}

// isName reports whether a word is a name, whose letters stay as they are
// at the start of a sentence too: a command's, a setting's key, or one with
// what only names have in them, as a file, a package and a device do.
func isName(word string) bool {
	// The sentence's own marks after it are no part of it.
	word = strings.TrimRight(word, ",.:;!?")
	_, key := core.Setting(word)
	return key || lowercaseNames[word] || strings.ContainsAny(word, `./\_=:0123456789`)
}

// capital is a phrase with its first letter capital, or as it is when it
// starts with a name.
func capital(s string) string {
	first, _, _ := strings.Cut(s, " ")
	if first == "" || first[0] < 'a' || first[0] > 'z' || isName(first) {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// sentence is an error as one sentence: its first letter capital, a full
// stop at its end. names are what it may start with that no rule knows for
// a name, such as a file's with a space in it.
func sentence(err error, names ...string) string {
	s := strings.TrimSpace(err.Error())
	if s == "" {
		return s
	}
	// adb's own words may come in several lines, with a return before each
	// break: the empty ones go.
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
	s = strings.Join(lines, "\n")
	if !slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.HasPrefix(s, n) }) {
		s = capital(s)
	}
	if !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "?") && !strings.HasSuffix(s, "!") {
		s += "."
	}
	return s
}
