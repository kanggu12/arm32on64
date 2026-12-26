package tui

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/kanggu12/arm32on64/internal/core"
)

// updating is an update of arm32on64 itself under way.
type updating struct {
	cancel      context.CancelFunc
	done, total atomic.Int64  // how much of the download is there
	over        chan struct{} // closed once the work has ended
}

// lookForRelease asks which release of arm32on64 is the newest.
func (m model) lookForRelease() tea.Cmd {
	svc, ctx := m.svc, m.ctx
	return func() tea.Msg {
		// Not finding out is no news: the screen goes on as it is.
		r, _ := svc.LatestRelease(ctx, false)
		return releaseMsg{r}
	}
}

// askUpdate asks whether to put the newest release in place of this one.
func (m model) askUpdate() (tea.Model, tea.Cmd) {
	if !m.newest.Newer || m.upd != nil {
		return m, nil
	}
	if m.newest.Image != "" {
		// In the container image the program cannot take another's place: the newer release comes with the image, whose
		// untagged name the guide's commands run. The command to pull it is shown whole.
		m.dlg = &dialog{cat: catNeeds, mark: block, title: "arm32on64 " + m.newest.Version + " is out",
			text: []string{"This image is " + m.newest.Running + ". Pull the newest, and run it in place of this one.",
				"Beside the compose file: docker compose pull. Otherwise:"},
			path: "docker pull " + m.newest.Image}
		return m, nil
	}
	m.dlg = &dialog{cat: catNeeds, mark: block, title: "Update arm32on64 to " + m.newest.Version + "?",
		text: []string{"This is " + m.newest.Running + ". The signing key and the packed apps stay as they are.", "What is new:"},
		// Without its start, which would break it over two rows.
		path: strings.TrimPrefix(m.newest.Page, "https://"),
		yes:  "Update", ok: func(m model) (model, tea.Cmd) {
			m.dlg = nil
			return m.startUpdate()
		}}
	return m, nil
}

// startUpdate begins the update, which goes on beside whatever else is done.
func (m model) startUpdate() (model, tea.Cmd) {
	ctx, cancel := context.WithCancel(m.ctx)
	u := &updating{cancel: cancel, over: make(chan struct{})}
	m.upd, m.toast = u, nil
	svc := m.svc
	return m, func() tea.Msg {
		defer cancel()
		res, err := svc.UpdateTool(ctx, func(s core.Step) { u.done.Store(s.Done); u.total.Store(s.Total) })
		close(u.over)
		return updatedMsg{res, err}
	}
}

// updateWords is the status line's word on the update under way.
func (m model) updateWords() string {
	say := "Updating arm32on64 to " + m.newest.Version
	if done, total := m.upd.done.Load(), m.upd.total.Load(); total > 0 {
		say += " " + sep() + " " + humanSize(done) + " of " + humanSize(total)
	}
	return say
}

// gotUpdated says what came of the update.
func (m model) gotUpdated(msg updatedMsg) model {
	if errors.Is(msg.err, errStillRunning) {
		return m
	}
	m.upd = nil
	if msg.err != nil {
		return m.tell(errorBox("Could not update arm32on64", msg.err))
	}
	// Nothing more to offer: the one in place is the newest.
	m.newest.Newer = false
	return m.tell(&dialog{cat: catNative, mark: "✓", title: "arm32on64 " + msg.res.To + " is in place",
		text: []string{"It starts the next time you open arm32on64. This window goes on as " + msg.res.From + " until you close it.",
			"After that, f on a packed app renews its runtime too."}})
}
