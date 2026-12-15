package tui

import "charm.land/lipgloss/v2"

// helpSection is one screen's keys, as help lists them.
type helpSection struct {
	title string
	keys  [][2]string
}

// helpSections are every key of every screen.
var helpSections = []helpSection{
	{"Devices", [][2]string{{"↑↓", "Select a device or an app"}, {"tab", "Devices or their apps"}, {"⏎", "Open the app's settings"},
		{"p", "Pack an app"}, {"s", "Start the app"}, {"k", "Signing key"}, {"r", "Read the devices again"}, {"q", "Quit"}}},
	// pgup and pgdown move ten files, as the file page does.
	{"Pack an app", [][2]string{{"⏎", "Open, choose, next"}, {"↑↓", "Choose"}, {"pgup", "Ten files up"}, {"pgdown", "Ten files down"},
		{"← ~", "Up a folder, home folder"}, {"/", "Type a path"},
		{"r", "Read the devices again"}, {"p", "Pack, on the settings page"}, {"⌫", "Back a page"}, {"esc", "Close, or stop packing"}}},
	// Space changes a setting as ⏎ does, as on a list of check boxes.
	{"App settings", [][2]string{{"←→↑↓", "Choose a setting"}, {"⏎", "Change it"}, {"space", "Change it too"}, {"a", "Apply the changes"},
		{"u", "Undo the changes"}, {"r", "Save a report"}, {"s", "Start the app"}, {"esc", "Back"}}},
	{"Signing key", [][2]string{{"e", "Export the key"}, {"i", "Import a key"}, {"esc", "Back"}}},
	// o is the saved report's box's own key, in its words.
	{"Boxes and sheets", [][2]string{{"⏎", "Do it, or set"}, {"tab", "Next field"}, {"ctrl+u", "Clear the field"},
		{"o", "Open the folder"}, {"esc", "Cancel"}}},
	// Help's own keys, ? on every screen that has help.
	{"Help", [][2]string{{"?", "Open or close help"}, {"↑↓", "Scroll"}, {"pgup", "A page up"}, {"pgdown", "A page down"}}},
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

// helpRows are the rows of help the screen has room for.
func (m model) helpRows() int { return m.bodyHeight() - 1 }

// helpMore is how far help scrolls: the rows it has beyond the screen's.
func (m model) helpMore() int {
	n := 0
	for _, c := range m.helpColumns() {
		n = max(n, len(c))
	}
	return max(0, n-m.helpRows())
}

// helpView lists every key, a section a screen. On a short screen it
// scrolls, and a … under it says there is more.
func (m model) helpView() string {
	more := m.helpMore()
	at := min(m.helpAt, more)
	body, columns := []string{""}, m.helpColumns()
	for i := at; i < at+m.helpRows(); i++ {
		line := "  "
		for c, col := range columns {
			if c > 0 {
				line += "    "
			}
			if i < len(col) {
				line += col[i]
			} else if len(col) > 0 {
				line += fit("", lipgloss.Width(col[0]))
			}
		}
		body = append(body, line)
	}
	keys, status := [][2]string{{"esc", "Back"}}, ""
	if more > 0 {
		keys = [][2]string{{"↑↓", "Scroll"}, {"esc", "Back"}}
	}
	if at < more {
		status = "  " + fg(m.th.muted).Render("…")
	}
	return m.page(m.header("Help"), body, status, m.keyBar(keys))
}
