package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// Version is this build's version, as the header shows it beside the name;
// the command line sets it from its own before Run.
var Version = "dev"

// Run opens the interface on the terminal and returns when it is closed, or
// when ctx ends: the command line ends it on a signal and when the terminal
// is closed. A pack still running then is stopped, and has a few seconds to
// delete its files before Run returns; data that is going in place, and a
// copy on the device that is cleared away, go on to their end.
func Run(ctx context.Context, s core.Service) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The colours start from what the environment says of the background;
	// the terminal's own answer, asked for in Init, then decides. Asking
	// here instead would read the keyboard for up to four seconds on a
	// terminal that does not answer, and lose what is typed meanwhile.
	m := newModel(ctx, s, osFS{}, guessDark(os.Getenv("COLORFGBG")))
	m.open = openFolder
	return m.run()
}

// run shows the interface until it is closed or its context ends.
func (m model) run(opts ...tea.ProgramOption) error {
	// Signals are the command line's to take: they end the context.
	opts = append(opts, tea.WithContext(m.ctx), tea.WithoutSignalHandler(),
		// Drawn no more often than the animation needs: the default rate
		// wakes a still screen far more often.
		tea.WithFPS(frameRate))
	last, err := tea.NewProgram(m, opts...).Run()
	if end, ok := last.(model); ok && end.wiz.run != nil {
		// However the interface ended, the program ending must not cut the
		// pack off in the middle of deleting its files.
		r := end.wiz.run
		r.cancel()
		r.await()
		select {
		case <-r.over:
			if r.halfway != nil && (end.quitting || m.ctx.Err() != nil) {
				// No page is left to say it on.
				return r.halfway
			}
		default:
		}
	}
	if end, ok := last.(model); ok && end.upd != nil {
		// Nor off from an update, whose download it takes away again; the
		// executable itself is only ever the old one or the new.
		end.upd.cancel()
		select {
		case <-end.upd.over:
		case <-time.After(stopWait):
		}
	}
	if errors.Is(err, tea.ErrProgramKilled) && m.ctx.Err() != nil {
		// Ended from outside, which is no failure of the interface.
		return nil
	}
	return err
}

// guessDark reads COLORFGBG, which some terminals set to their foreground
// and background colours' numbers ("15;0"): a background of 7 or 9 to 15
// is light. Without it the background is taken to be dark, as most are.
func guessDark(colorfgbg string) bool {
	parts := strings.Split(colorfgbg, ";")
	bg, err := strconv.Atoi(parts[len(parts)-1])
	if colorfgbg == "" || err != nil {
		return true
	}
	return !(bg == 7 || (bg >= 9 && bg <= 15))
}

// openFolder shows a folder in the system's file manager, where there is a
// desktop to show it on.
func openFolder(dir string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("there is no desktop here to show the folder on")
		}
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}

// snapshotNow is the moment every snapshot is drawn at.
var snapshotNow = time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)

// snapshot is the interface after keys, at a size, with work done at once
// and no animation: the same frame every time, for tests and pictures.
func snapshot(svc core.Service, fs fileSystem, w, h int, dark bool, keys []string) model {
	m := newModel(context.Background(), svc, fs, dark)
	m.width, m.height, m.still, m.now = w, h, true, snapshotNow
	m.open = func(string) error { return nil }
	m = m.settle(m.Init())
	for _, k := range keys {
		next, cmd := m.Update(snapshotKey(k))
		m = next.(model).settle(cmd)
	}
	return m
}

// settle runs what a command asks for, and what that asks for, as the
// program would, until nothing is left to run.
func (m model) settle(cmd tea.Cmd) model {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case nil, tea.QuitMsg:
		return m
	case tea.BatchMsg:
		for _, c := range msg {
			m = m.settle(c)
		}
		return m
	default:
		next, more := m.Update(msg)
		return next.(model).settle(more)
	}
}

// namedKeys are the keys a snapshot names in words.
var namedKeys = map[string]tea.KeyPressMsg{
	"enter":     {Code: tea.KeyEnter},
	"esc":       {Code: tea.KeyEscape},
	"ctrl+c":    {Code: 'c', Mod: tea.ModCtrl},
	"ctrl+u":    {Code: 'u', Mod: tea.ModCtrl},
	"down":      {Code: tea.KeyDown},
	"up":        {Code: tea.KeyUp},
	"left":      {Code: tea.KeyLeft},
	"right":     {Code: tea.KeyRight},
	"tab":       {Code: tea.KeyTab},
	"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
	"backspace": {Code: tea.KeyBackspace},
	"pgdown":    {Code: tea.KeyPgDown},
	"pgup":      {Code: tea.KeyPgUp},
	"space":     {Code: tea.KeySpace, Text: " "},
}

// snapshotKey is the message for a key's name: a named key, one character
// typed, or "type:" and text pasted.
func snapshotKey(k string) tea.Msg {
	if msg, ok := namedKeys[k]; ok {
		return msg
	}
	if text, ok := strings.CutPrefix(k, "type:"); ok {
		return tea.PasteMsg{Content: text}
	}
	if r := []rune(k); len(r) == 1 {
		return tea.KeyPressMsg{Code: r[0], Text: k}
	}
	return tea.KeyPressMsg{Code: tea.KeyExtended, Text: "unknown key " + k}
}
