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
	{"Pack an app", [][2]string{{"⏎", "Open, choose, next"}, {"↑↓", "Choose"}, {"←", "Up a folder"}, {"/", "Type a path"},
		{"~", "Home folder"}, {"p", "Pack, on the settings page"}, {"⌫", "Back a page"}, {"esc", "Close, or stop packing"}}},
	{"App settings", [][2]string{{"←→↑↓", "Choose a setting"}, {"⏎", "Change it"}, {"a", "Apply the changes"},
		{"u", "Undo the changes"}, {"r", "Save a report"}, {"s", "Start the app"}, {"esc", "Back"}}},
	{"Signing key", [][2]string{{"e", "Export the key"}, {"i", "Import a key"}, {"esc", "Back"}}},
	{"Boxes and sheets", [][2]string{{"⏎", "Do it, or set"}, {"tab", "Next field"}, {"ctrl+u", "Clear the field"}, {"esc", "Cancel"}}},
}

// helpView lists every key, a section a screen, in two columns where
// they fit.
func (m model) helpView() string {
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
	section := func(s helpSection) []string {
		out := []string{bold(t.ink).Render(s.title)}
		for _, k := range s.keys {
			// The keys in a column of their own, bold: caps stacked row on
			// row would run into one bar.
			out = append(out, "  "+bold(t.ink).Render(padCells(words(k[0]), keyW))+fg(t.muted).Render(fit(k[1], colW-keyW-2)))
		}
		return out
	}
	// The sections fill the first column, then the second, each whole.
	var columns [][]string
	h := m.bodyHeight()
	cur := []string{}
	for _, s := range helpSections {
		sec := section(s)
		if len(cur) > 0 && len(cur)+1+len(sec) > h-1 && len(columns) < cols-1 {
			columns = append(columns, cur)
			cur = nil
		}
		if len(cur) > 0 {
			cur = append(cur, "")
		}
		cur = append(cur, sec...)
	}
	columns = append(columns, cur)
	body := []string{""}
	for i := 0; i < h-1; i++ {
		line := ""
		for c, col := range columns {
			l := ""
			if i < len(col) {
				l = col[i]
			}
			if c > 0 {
				line += "    "
			}
			line += fit(l, colW)
		}
		body = append(body, "  "+line)
	}
	return m.page(m.header("Help"), body, "", m.keyBar([][2]string{{"esc", "Back"}}))
}
