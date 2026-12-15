package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kanggu12/arm32on64/internal/core"
)

// TestASilentDeviceHoldsUpNothing holds the interface while one phone has
// not answered: the other is listed with its apps and can be used, and the
// silent one's row says that it is being read.
func TestASilentDeviceHoldsUpNothing(t *testing.T) {
	for _, w := range []int{80, 120} {
		s := newTestService()
		oneUnheard(s)
		m := start(s, w, 40)
		page := ansi.Strip(m.render())
		for _, say := range []string{"192.0.2.10:41235", "reading", "Example Phone X9", "needs arm32on64", "1 device ready", "Pack an app"} {
			if !strings.Contains(page, say) {
				t.Errorf("%d cells: with one phone silent the devices do not say %q:\n%s", w, say, page)
			}
		}
		if strings.Contains(page, "None to read") || strings.Contains(page, "Then press r") {
			t.Errorf("%d cells: the silent phone is judged before its time is over:\n%s", w, page)
		}
		// The one that answered is selected, its apps listed.
		if !strings.Contains(page, "Field Notes") {
			t.Errorf("%d cells: no apps of the phone that answered:\n%s", w, page)
		}
		// And it is where an app goes.
		if press(m, "p", "enter", "enter", "enter", "enter"); s.installedOn != "R5CX10ABCDE" {
			t.Errorf("%d cells: installed on %q", w, s.installedOn)
		}
	}
}

// TestADeviceReadAgainKeepsItsRow holds a reload while a phone has not
// answered yet: its row, its apps and what is selected stay, and once it has
// had its time the row says that, under the name it had.
func TestADeviceReadAgainKeepsItsRow(t *testing.T) {
	s := newTestService()
	s.devices = twins[:1]
	m := press(start(s, 80, 24), "tab", "down")
	before := m.selected()
	s.unheard = twins[0].Serial
	m = press(m, "r")
	page := ansi.Strip(m.render())
	for _, say := range []string{"Example Phone X9 Ultra", "needs arm32on64", "Marble Run", "Reading devices again"} {
		if !strings.Contains(page, say) {
			t.Errorf("while it is asked again the page does not say %q:\n%s", say, page)
		}
	}
	if m.selected() != before || m.focus != 1 {
		t.Errorf("selected %+v, the keys on table %d; before %+v", m.selected(), m.focus, before)
	}
	s.unheard, s.devices = "", []core.Device{{Serial: twins[0].Serial, State: core.NotAnswering}}
	if page = ansi.Strip(press(m, "r").render()); !strings.Contains(page, "Example Phone X9 Ultra") || !strings.Contains(page, "not answering") || strings.Contains(page, "Marble Run") {
		t.Errorf("once it has had its time:\n%s", page)
	}
}

// TestASuggestionWaitsForTheRightDevice holds the device page while phones
// answer one after another: one that runs 32-bit code itself is not
// suggested while another may need the packed app, and what is suggested
// does not change under the person's hands.
func TestASuggestionWaitsForTheRightDevice(t *testing.T) {
	asking := func(d core.Device) core.Device { return core.Device{Serial: d.Serial, State: core.Asking} }
	needs, native, second := mixed[0], mixed[1], twins[1]
	tell := func(m model, over bool, devs ...core.Device) model {
		next, cmd := m.Update(devicesMsg{read: m.read, devs: devs, over: over})
		return next.(model).settle(cmd)
	}
	m := newModel(context.Background(), newTestService(), newMemFS(), true)
	m.width, m.height, m.still, m.now = 80, 24, true, snapshotNow
	m = press(tell(m, false, asking(second), asking(native), asking(needs)), "p", "enter", "enter")
	if m = tell(m, false, asking(second), native, asking(needs)); !m.wiz.to.none() {
		t.Errorf("suggested %+v while others are asked", m.wiz.to)
	}
	if m = tell(m, false, asking(second), native, needs); m.wiz.to.dev.Serial != needs.Serial {
		t.Errorf("suggested %+v, not the phone that needs the packed app", m.wiz.to)
	}
	if m = tell(m, true, second, native, needs); m.wiz.to.dev.Serial != needs.Serial {
		t.Errorf("the suggestion changed to %+v on the open page", m.wiz.to)
	}
}

// TestTheFirstReadyDeviceIsSelected holds what is selected when the
// interface opens: a phone that can be used, wherever it stands in the list,
// and not another one once that was selected or the person chose a row.
func TestTheFirstReadyDeviceIsSelected(t *testing.T) {
	s := newTestService()
	s.devices = []core.Device{waiting[0], twins[0], twins[1]}
	m := start(s, 80, 24)
	if d, _ := m.device(); d.Serial != twins[0].Serial {
		t.Errorf("selected at the start: %+v", d)
	}
	// The person goes to the first row, and stays there.
	if d, _ := press(m, "up", "r").device(); d.Serial != waiting[0].Serial {
		t.Errorf("after up and r: %+v", d)
	}
	// The phone before it gets ready: the selection does not jump there.
	s.devices = []core.Device{phone(waiting[0].Serial, "Example One", "13", 33, "arm64-v8a"), twins[0], twins[1]}
	if d, _ := press(m, "r").device(); d.Serial != twins[0].Serial {
		t.Errorf("after the first phone got ready: %+v", d)
	}
}

// growingService lists its first device only once it is let go on.
type growingService struct {
	*testService
	first, rest chan struct{}
}

// Devices gives the list at once, and the devices when they may answer.
func (s growingService) Devices(ctx context.Context, got func([]core.Device)) ([]core.Device, error) {
	got([]core.Device{{Serial: twins[1].Serial, State: core.Asking}, {Serial: twins[0].Serial, State: core.Asking}})
	<-s.first
	got([]core.Device{{Serial: twins[1].Serial, State: core.Asking}, twins[0]})
	<-s.rest
	return []core.Device{twins[1], twins[0]}, nil
}

// TestTheListGrowsWhileDevicesAnswer holds the real order of things, the
// reading beside the screen: what each answer adds is on the screen before
// the next one comes.
func TestTheListGrowsWhileDevicesAnswer(t *testing.T) {
	s := growingService{newTestService(), make(chan struct{}), make(chan struct{})}
	m := newModel(context.Background(), s, newMemFS(), true)
	m.width, m.height, m.now = 80, 24, snapshotNow
	msgs := make(chan tea.Msg)
	run := func(cmd tea.Cmd) {}
	run = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		go func() {
			msg := cmd()
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, c := range batch {
					run(c)
				}
				return
			}
			// The clock is left out: it has no end.
			if _, tick := msg.(tickMsg); msg != nil && !tick {
				msgs <- msg
			}
		}()
	}
	// until takes what comes until something holds.
	until := func(what string, holds func(page string) bool) {
		t.Helper()
		for page := ansi.Strip(m.render()); !holds(page); page = ansi.Strip(m.render()) {
			select {
			case msg := <-msgs:
				next, cmd := m.Update(msg)
				m = next.(model)
				run(cmd)
			case <-time.After(10 * time.Second):
				t.Fatalf("nothing comes any more, before %s:\n%s", what, page)
			}
		}
	}
	says := func(say string) func(string) bool {
		return func(page string) bool { return strings.Contains(page, say) }
	}
	run(m.loadDevices())
	until("adb's list", says(twins[0].Serial))
	if page := ansi.Strip(m.render()); strings.Contains(page, "device ready") {
		t.Errorf("a device is ready before any answered:\n%s", page)
	}
	close(s.first)
	until("the first answer", says("1 device ready"))
	if page := ansi.Strip(m.render()); !strings.Contains(page, "reading") {
		t.Errorf("the other phone's row does not say it is read:\n%s", page)
	}
	close(s.rest)
	until("the second answer", says("2 devices ready"))
	until("the packed apps", says("Field Notes"))
	until("the end", func(string) bool { return !m.loading })
	if page := ansi.Strip(m.render()); strings.Contains(strings.ToLower(page), "reading") {
		t.Errorf("all has been read, and the page says otherwise:\n%s", page)
	}
}
