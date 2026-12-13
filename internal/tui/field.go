package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// field is one line of typed text in a dialog: a path or a password. The
// cursor stays at its end, as in a shell's prompt; that is all a path or
// a password needs.
type field struct {
	label string // the word above it
	value []rune // what is typed
	mask  bool   // a password: drawn as dots
	hint  string // shown, quieter than typed text, while it is empty
	// paths are set for a path: how it is written here.
	paths *pathRules
}

// text is what is typed.
func (f field) text() string { return string(f.value) }

// key takes a key pressed while the field has the cursor, and reports
// whether the field used it.
func (f *field) key(k tea.KeyPressMsg) bool {
	switch k.String() {
	case "backspace", "ctrl+h":
		// One character back.
		if len(f.value) > 0 {
			f.value = f.value[:len(f.value)-1]
		}
		return true
	case "ctrl+u":
		// The whole line, as a shell clears it.
		f.value = nil
		return true
	case "ctrl+w":
		// The last word, and for a path the last part of it.
		v := strings.TrimRight(string(f.value), " /\\")
		cut := strings.LastIndexAny(v, " /\\")
		f.value = []rune(v[:cut+1])
		return true
	}
	// A key types what the terminal says it does, whatever is held with it:
	// Caps Lock, or the AltGr that writes a backslash on many keyboards and
	// comes as Ctrl and Alt. A shortcut, such as Ctrl and a letter, has no
	// text.
	if k.Text != "" {
		f.value = append(f.value, []rune(k.Text)...)
		return true
	}
	return false
}

// paste adds pasted text, its line breaks left out: a path or a password is
// one line. A path that says where it starts takes the place of what the
// field holds, which is the open folder until something is typed.
func (f *field) paste(s string) {
	s = strings.NewReplacer("\r", "", "\n", "").Replace(s)
	if f.paths != nil {
		if s = f.paths.pasted(s); f.paths.whole(s) {
			f.value = nil
		}
	}
	f.value = append(f.value, []rune(s)...)
}

// view draws the field in w cells: its label above, then the sunken line
// it is typed on, with the cursor when it has it.
func (f field) view(t theme, w int, focused bool) []string {
	shown := clean(f.text())
	if f.mask {
		// One dot a character: how many were typed, not what.
		shown = strings.Repeat("•", len(f.value))
	}
	// Room on the line for the text: a cell of padding each side and the
	// cursor's cell.
	room := w - 3
	style := lipgloss.NewStyle().Foreground(t.ink)
	line := ""
	switch {
	case shown == "" && f.hint != "":
		line = fg(t.muted).Render(fit(f.hint, room))
	case lipgloss.Width(shown) > room:
		// The end of a long path stays in sight, where the typing is.
		line = style.Render("…" + ansi.TruncateLeft(shown, lipgloss.Width(shown)-room+1, ""))
	default:
		line = style.Render(shown)
	}
	cursor := " "
	if focused {
		cursor = fg(t.brand).Render("▌")
	}
	if shown == "" && f.hint != "" {
		// The hint stands after the cursor, as a prompt's does.
		line = cursor + fg(t.muted).Render(fit(f.hint, room))
	} else {
		line += cursor
	}
	label := fg(t.muted).Render(f.label)
	if focused {
		label = bold(t.ink).Render(f.label)
	}
	return []string{label, highlight(" "+line, t.key, w)}
}
