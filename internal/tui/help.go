package tui

import "charm.land/lipgloss/v2"

// helpSection is one screen's keys, as help lists them.
type helpSection struct {
	title string
	keys  [][2]string
}

// helpSections are every key of every screen.
var helpSections = []helpSection{
	{"Devices", [][2]string{{"↑↓", "Select a device or app"}, {"tab", "Devices or their apps"},
		{"pgup pgdn", "Scroll the details"}, {"⏎", "Open the app's settings"},
		{"p", "Pack an app"}, {"m", "Move an app"}, {"s", "Start the app"}, {"f", "Refresh the app, or all"}, {"k", "Signing key"}, {"u", "Update arm32on64"}, {"r", "Read the devices again"}, {"q", "Quit"}}},
	{"Move an app", [][2]string{{"⏎", "Choose, next"}, {"↑↓", "Choose"}, {"pgup pgdn", "Ten apps"}, {"r", "Read the phone again"}, {"⌫", "Back a page"}, {"esc", "Close, or stop"}}},
	{"Pack an app", [][2]string{{"⏎", "Open, choose, next"}, {"↑↓", "Choose"}, {"pgup pgdn", "Ten files, or scroll"},
		{"← ~", "Up a folder, home"}, {"/", "Type a path"},
		{"r", "Read the devices again"}, {"p", "Pack, from Settings"}, {"⌫", "Back a page"}, {"esc", "Close, or stop packing"}}},
	// Space changes a setting as ⏎ does, as on a list of check boxes.
	{"App settings", [][2]string{{"←→↑↓", "Choose a setting"}, {"⏎", "Change it"}, {"space", "Change it too"}, {"a", "Apply the changes"}, {"pgup pgdn", "Scroll"},
		{"u", "Undo the changes"}, {"r", "Save a report"}, {"s", "Start the app"}, {"c", "Its controller"}, {"f", "Refresh its runtime"}, {"esc", "Back"}}},
	{"Controller", [][2]string{{"i", "Import from a file"}, {"e", "Export to a file"}, {"x", "Clear"}}},
	{"Signing key", [][2]string{{"e", "Export the key"}, {"i", "Import a key"}, {"esc", "Back"}}},
	// o is the saved report's box's own key, in its words.
	{"Boxes and sheets", [][2]string{{"⏎", "Do it, or set"}, {"tab", "Next field"}, {"ctrl+u", "Clear the field"},
		{"o", "Open the folder"}, {"esc", "Cancel"}}},
	// Help's own keys, ? on every screen that has help.
	{"Help", [][2]string{{"?", "Open or close help"}, {"↑↓", "Scroll"}, {"pgup pgdn", "A page up or down"}}},
}

// helpColumns are the sections laid out, each whole: in one column, or in two
// where they fit side by side, as even as they go.
func (m model) helpColumns() [][]string {
	t := m.th
	cols := 1
	if m.width >= 76 {
		cols = 2
	}
	colW := (m.width - 4 - 4*(cols-1)) / cols
	keyW := 0
	for _, s := range helpSections {
		for _, k := range s.keys {
			keyW = max(keyW, lipgloss.Width(words(k[0]))+2)
		}
	}
	// column is some of the sections, a blank row between them, every row
	// the column's width.
	column := func(secs []helpSection) []string {
		var out []string
		for i, s := range secs {
			if i > 0 {
				out = append(out, fit("", colW))
			}
			out = append(out, fit(bold(t.ink).Render(s.title), colW))
			for _, k := range s.keys {
				// The keys in a column of their own, bold: caps stacked row on
				// row would run into one bar.
				out = append(out, fit("  "+bold(t.ink).Render(padCells(words(k[0]), keyW))+fg(t.muted).Render(fit(k[1], colW-keyW-2)), colW))
			}
		}
		return out
	}
	all := column(helpSections)
	if cols == 1 {
		return [][]string{all}
	}
	best := [][]string{all, nil}
	for i := range helpSections {
		if l, r := column(helpSections[:i]), column(helpSections[i:]); max(len(l), len(r)) < max(len(best[0]), len(best[1])) {
			best = [][]string{l, r}
		}
	}
	return best
}

// helpLines is help laid out, its columns side by side.
func (m model) helpLines() []string {
	columns := m.helpColumns()
	n := 0
	for _, c := range columns {
		n = max(n, len(c))
	}
	out := make([]string, n)
	for i := range out {
		for c, col := range columns {
			if c > 0 {
				out[i] += "    "
			}
			if i < len(col) {
				out[i] += col[i]
			} else if len(col) > 0 {
				out[i] += fit("", lipgloss.Width(col[0]))
			}
		}
	}
	return out
}

// helpRows are the rows of help the screen has room for, under a blank one.
func (m model) helpRows() int { return m.bodyHeight() - 1 }

// helpView lists every key, a section a screen. On a short screen it
// scrolls.
func (m model) helpView() string {
	lines, h := m.helpLines(), m.helpRows()
	keys := [][2]string{{"esc", "Back"}}
	if len(lines) > h {
		keys = [][2]string{{"↑↓", "Scroll"}, {"esc", "Back"}}
	}
	body := []string{""}
	for _, l := range m.th.part(lines, m.helpAt, h, false) {
		body = append(body, "  "+l)
	}
	return m.page(m.header("Help"), body, m.keyBar(keys))
}
