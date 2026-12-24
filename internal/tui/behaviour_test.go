package tui

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kanggu12/arm32on64/internal/core"
)

// press runs keys on a snapshot model, as a person would type them.
func press(m model, keys ...string) model {
	for _, k := range keys {
		next, cmd := m.Update(snapshotKey(k))
		m = next.(model).settle(cmd)
	}
	return m
}

// start is the interface on a service, the devices read.
func start(s core.Service, w, h int) model {
	return snapshot(s, newMemFS(), w, h, true, nil)
}

// TestApplySetsOnlyWhatChanged holds that Apply sends the settings changed
// on the page and nothing else, and that the device then has them.
func TestApplySetsOnlyWhatChanged(t *testing.T) {
	s := newTestService()
	// Field Notes, its frame rate to 60 fps and its HUD on, then apply.
	m := press(start(s, 120, 40), strings.Fields("tab enter enter down down enter down down enter up enter a")...)
	apps, _ := s.List(context.Background(), "R5CX10ABCDE")
	var got core.Settings
	for _, a := range apps {
		if a.Package == "com.example.fieldnotes" {
			got = a.Settings
		}
	}
	want := core.Settings{core.KeyFrameRate: "60", core.KeyHUD: "on", core.KeyAccuracy: "exact"}
	if len(got) != len(want) {
		t.Fatalf("settings on the device: %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q on the device, want %q", k, got[k], v)
		}
	}
	if len(m.ap.pending()) != 0 {
		t.Errorf("after Apply the page still has changes: %v", m.ap.pending())
	}
	// An app that runs now goes on as it is: its next start has them.
	if m.toast == nil || m.toast.text != "Applied 2 settings, from the next start of Field Notes" {
		t.Errorf("the status line after Apply: %+v", m.toast)
	}
}

// TestOneAnimationRuns holds the animation's steps to one chain: work begun
// while one is on its way starts no second one, at the start too, and the
// next work after a rest starts it again.
func TestOneAnimationRuns(t *testing.T) {
	m := newModel(context.Background(), newTestService(), newMemFS(), true)
	if _, tick := m.animate(); tick != nil {
		t.Error("a second animation starts beside the first")
	}
	next, tick := m.Update(tickMsg{})
	if tick == nil {
		t.Error("the animation stops while the devices are read")
	}
	next, _ = next.Update(devicesMsg{over: true})
	if next, tick = next.Update(tickMsg{}); tick != nil {
		t.Error("the animation goes on with nothing under way")
	}
	if next, _ = next.Update(tea.KeyPressMsg{Code: 'r', Text: "r"}); !next.(model).ticking {
		t.Error("the animation does not start again")
	}
}

// TestAnAppsPageNamesADeviceThatWentAway holds an open app's page when its
// device is gone from the list, and when the list cannot be read: the page
// still names the device and says it is not connected.
func TestAnAppsPageNamesADeviceThatWentAway(t *testing.T) {
	for _, w := range []int{80, 120} {
		for _, gone := range []func(*testService){
			func(s *testService) { s.devices = phones("Beta") },
			func(s *testService) { s.Fail["Devices"] = "adb stopped" },
		} {
			s := newTestService()
			m := press(start(s, w, 40), "tab", "enter")
			gone(s)
			m = readAgain(m)
			page := ansi.Strip(m.render())
			if !strings.Contains(page, "Example Phone X9") || !strings.Contains(page, "Not connected") || !strings.Contains(page, "R5CX10ABCDE") {
				t.Errorf("%d columns:\n%s", w, page)
			}
		}
	}
}

// TestExportNeedsAFileName holds what the export box says of a path where
// something is already: a folder is not called a file.
func TestExportNeedsAFileName(t *testing.T) {
	for path, want := range map[string]string{
		"~/Documents":                  "That is a folder: add a file name.",
		"~/arm32on64-signing-key.json": "A file is there already: choose another name.",
	} {
		m := press(start(newTestService(), 80, 24), "k", "e", "ctrl+u", "type:"+path, "tab", "type:password1", "tab", "type:password1", "enter")
		if m.dlg == nil || m.dlg.err != want || m.dlg.focus != 0 {
			t.Errorf("%s: box %+v", path, m.dlg)
		}
	}
}

// TestNoKeyWorksOnAScreenNotDrawn holds a window too small to draw anything
// in: keys, clicks and pasted text change nothing, only q and ctrl+c quit,
// and what they ask about first is named.
func TestNoKeyWorksOnAScreenNotDrawn(t *testing.T) {
	m := press(start(newTestService(), 80, 24), "p")
	m.width, m.height = 50, 12
	for _, k := range []string{"enter", "down", "/", "esc", "type:/home/user", "?"} {
		if n := press(m, k); n.screen != scrWizard || n.wiz.step != wFile || n.wiz.sel != m.wiz.sel || n.dlg != nil {
			t.Errorf("%s works on a screen that is not drawn: step %d, row %d, box %+v", k, n.wiz.step, n.wiz.sel, n.dlg)
		}
	}
	if next, _ := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 10, Y: 9}); next.(model).wiz.sel != m.wiz.sel {
		t.Error("a click works on a screen that is not drawn")
	}
	if !quits(m, "q") || !quits(m, "ctrl+c") {
		t.Error("q or ctrl+c does not quit")
	}
	// Over a pack, quitting waits for its question.
	s := newTestService()
	s.holdAfter = 25
	m = press(start(s, 80, 24), strings.Fields(toPacked)...)
	m.width, m.height = 50, 12
	m = press(m, "q", "enter")
	if page := ansi.Strip(m.render()); m.dlg == nil || m.quitting || !strings.Contains(page, "Stop packing and quit?") {
		t.Errorf("q over a pack: box %+v, quitting %v:\n%s", m.dlg, m.quitting, page)
	}
}

// TestThePlanIsNotYetDone holds the app page's list of changes to the
// present: nothing is packed yet. The done page says the same changes as
// made.
func TestThePlanIsNotYetDone(t *testing.T) {
	s := newTestService()
	withEmulator(s)
	m := press(start(s, 120, 40), "p", "enter")
	plan := ansi.Strip(m.render())
	for _, l := range strings.Split(plan[strings.Index(plan, "What packing changes"):], "\n") {
		for _, made := range []string{"Added", "Signed", "Left", "Marked", "raised to"} {
			if strings.Contains(l, made) {
				t.Errorf("before packing the page says %q", strings.TrimSpace(l))
			}
		}
	}
	if page := ansi.Strip(press(m, "enter", "enter", "p").render()); !strings.Contains(page, "✓ Added the runtime") || !strings.Contains(page, "✓ Signed with") {
		t.Errorf("after packing:\n%s", page)
	}
}

// TestWhatCanChangeLaterIsTrue holds the settings page's word on what can be
// changed once the app is installed to the settings an installed app has.
func TestWhatCanChangeLaterIsTrue(t *testing.T) {
	later := map[string]bool{}
	for _, c := range shownSettings(false, "unity-il2cpp") {
		later[c.name] = true
	}
	page := ansi.Strip(press(start(newTestService(), 60, 18), strings.Fields(toSettings)...).render())
	for _, c := range shownSettings(true, "unity-il2cpp") {
		if said := strings.Contains(strings.ToLower(page), strings.ToLower("all but "+c.name+" can change later")); said == later[c.name] {
			t.Errorf("%s: changes later %v, the page says not %v:\n%s", c.name, later[c.name], said, page)
		}
	}
}

// TestLeavingWhileApplyingAsksNothing holds esc while Apply is on its way to
// the device: it asks about the changes made since, not about those on
// their way.
func TestLeavingWhileApplyingAsksNothing(t *testing.T) {
	m := press(start(newTestService(), 80, 24), strings.Fields("tab enter enter down down enter")...)
	m, set := later(m, "a")
	if left := press(m, "esc"); left.dlg != nil || left.screen != scrHome {
		t.Errorf("esc while applying: screen %d, box %+v", left.screen, left.dlg)
	}
	// The frame pacing changed after Apply, in the list behind its tile.
	m = press(m, "right", "enter", "enter", "down", "enter", "esc", "esc")
	if m.dlg == nil || !strings.Contains(m.dlg.text[0], "1 setting is") {
		t.Errorf("esc with one more change: box %+v", m.dlg)
	}
	// Applied, that one is still the only change; and esc asks about it.
	m = press(m, "esc").settle(set)
	if n := len(m.ap.pending()); n != 1 {
		t.Errorf("%d changes after Apply, want 1: %v", n, m.ap.pending())
	}
}

// quits reports whether a key ends the program.
func quits(m model, k string) bool {
	_, cmd := m.Update(snapshotKey(k))
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// TestQuittingAsksAboutChanges holds both keys that quit on an app's page
// with a change not applied: they ask first, also from the help over it, and
// quit at once where there is nothing to lose.
func TestQuittingAsksAboutChanges(t *testing.T) {
	m := press(start(newTestService(), 80, 24), "tab", "enter")
	if !quits(m, "q") || !quits(m, "ctrl+c") {
		t.Error("without a change q or ctrl+c does not quit")
	}
	m = press(m, "enter", "down", "down", "enter")
	for _, ks := range [][]string{{"q"}, {"ctrl+c"}, {"?", "ctrl+c"}} {
		asked := press(m, ks...)
		if asked.dlg == nil || asked.dlg.title != "Quit without applying?" {
			t.Fatalf("%v with a change: box %+v", ks, asked.dlg)
		}
		if !quits(asked, "enter") {
			t.Errorf("%v: ⏎ does not quit", ks)
		}
		if back := press(asked, "esc"); len(back.ap.pending()) != 1 {
			t.Errorf("%v: esc lost the change", ks)
		}
	}
	// Left without applying, the page's changes hold nothing up any more.
	if m = press(m, "esc", "enter"); !quits(m, "q") {
		t.Error("q on the home screen asks about a page that was left")
	}
}

// later presses a key and holds back what it starts: the model after the
// key, and that work, to be settled when its answer is to come.
func later(m model, k string) (model, tea.Cmd) {
	next, cmd := m.Update(snapshotKey(k))
	return next.(model), cmd
}

// TestLateAnswersGoToTheirOwnApp holds Apply and Report to the app they were
// asked for, when another app's page is open by the time they end: the words
// name it, and the open page keeps its settings, its report and its own work
// under way.
func TestLateAnswersGoToTheirOwnApp(t *testing.T) {
	// Field Notes, its frame rate to 60 fps, and Marble Run beside it.
	change := strings.Fields("tab enter enter down down enter")
	s := newTestService()
	m := press(start(s, 120, 40), change...)
	m, set := later(m, "a")
	m.screen, m.app = scrHome, 1
	m = press(m, "enter", "enter", "down", "enter")
	before := m.ap
	m, _ = later(m, "a")
	m = m.settle(set)
	if m.toast == nil || !strings.Contains(m.toast.text, "Field Notes") {
		t.Errorf("the status line after Field Notes' Apply: %+v", m.toast)
	}
	if !m.ap.working || len(m.ap.pending()) != len(before.pending()) || m.ap.app.Settings[core.KeyFrameRate] == "60" {
		t.Errorf("Marble Run's page took Field Notes' answer: %+v", m.ap)
	}
	// The report of the one, saved on the other's page.
	m = press(start(newTestService(), 120, 40), "tab", "enter")
	m, report := later(m, "r")
	m = press(m, "esc", "down", "enter").settle(report)
	if m.ap.app.Label != "Marble Run" || m.ap.report != "" {
		t.Errorf("%s's page shows the report %q", m.ap.app.Label, m.ap.report)
	}
	if m.dlg == nil || !strings.Contains(m.dlg.title, "Field Notes") {
		t.Errorf("the box names no app: %+v", m.dlg)
	}
	// The same app's page opened again before the answer shows the value
	// applied, not a change back to the one before.
	m = press(start(newTestService(), 120, 40), change...)
	m, set = later(m, "a")
	m.screen = scrHome
	m = press(m, "enter").settle(set)
	if v := m.ap.settings[core.KeyFrameRate]; v != "60" || len(m.ap.pending()) != 0 {
		t.Errorf("the page opened again shows %q, changes %v", v, m.ap.pending())
	}
}

// TestALateErrorWaitsForTheOpenBox holds what an app that does not start
// says while a form is being filled in: nothing until the form is closed, so
// what was typed stays.
func TestALateErrorWaitsForTheOpenBox(t *testing.T) {
	s := newTestService()
	s.Fail["Start"] = "the app has no screen to open"
	m, starting := later(press(start(s, 80, 24), "tab"), "s")
	m = press(m, "p", "/", "x").settle(starting)
	if m.dlg == nil || len(m.dlg.fields) != 1 || !strings.HasSuffix(m.dlg.fields[0].text(), "x") {
		t.Fatalf("the form gave way to %+v", m.dlg)
	}
	if m = press(m, "esc"); m.dlg == nil || !strings.HasPrefix(m.dlg.title, "Could not start") {
		t.Errorf("after the form the box is %+v", m.dlg)
	}
	if m = press(m, "enter"); m.dlg != nil {
		t.Errorf("the error comes again: %+v", m.dlg)
	}
}

// TestATypedFileShowsItsFolderToo holds going back from an app file whose
// path was typed: the file page is in the file's folder, with that folder's
// files and the file selected.
func TestATypedFileShowsItsFolderToo(t *testing.T) {
	m := press(start(newTestService(), 80, 24), "p", "/")
	m.dlg.fields[0].value = nil
	m = press(m, "type:~/Downloads/old-builds/marble-run-1.7.apk", "enter", "backspace")
	if m.wiz.dir != "/home/user/Downloads/old-builds" || len(m.wiz.entries) != 2 || m.wiz.entries[m.wiz.sel].name != "marble-run-1.7.apk" {
		t.Errorf("back in %s with %+v, row %d", m.wiz.dir, m.wiz.entries, m.wiz.sel)
	}
	if m = press(m, "enter"); m.wiz.path != "/home/user/Downloads/old-builds/marble-run-1.7.apk" {
		t.Errorf("⏎ then reads %s", m.wiz.path)
	}
}

// TestLateFoldersAndFilesAreLeftOut holds answers that come after the person
// went elsewhere: a folder left again does not come back, and neither a
// folder nor a file that cannot be read says so on another page.
func TestLateFoldersAndFilesAreLeftOut(t *testing.T) {
	m := press(start(newTestService(), 80, 24), "p")
	// Up a folder, slowly, and home meanwhile.
	m, up := later(m, "left")
	m = press(m, "~").settle(up)
	if m.wiz.dir != "/home/user" {
		t.Errorf("the folder left comes back: %s", m.wiz.dir)
	}
	m, up = later(m, "left")
	m = press(m, "esc")
	fs := m.fs.(*memFS)
	delete(fs.entries, "/home")
	if m = m.settle(up); m.dlg != nil || m.screen != scrHome {
		t.Errorf("a folder asked for before the wizard was closed: %+v", m.dlg)
	}
	// A file that is no app, its page left before the answer.
	for _, leave := range []string{"esc", "backspace"} {
		s := newTestService()
		s.Fail["Inspect"] = "this is not an app"
		m, reading := later(press(start(s, 80, 24), "p"), "enter")
		if m = press(m, leave).settle(reading); m.dlg != nil {
			t.Errorf("after %s: %+v", leave, m.dlg)
		}
	}
}

// TestThePackGetsTheSettingsShown holds that the wizard packs with the
// settings its tiles showed, a changed one too, and installs on the device
// chosen.
func TestThePackGetsTheSettingsShown(t *testing.T) {
	s := newTestService()
	// The frame rate to 60 fps on the settings page, then pack.
	press(start(s, 120, 40), strings.Fields(toSettings+toFirst+" enter down down enter p")...)
	if s.packed.Settings[core.KeyFrameRate] != "60" || s.packed.Settings[core.KeyRaiseTarget] != "on" {
		t.Errorf("the pack's settings: %v", s.packed.Settings)
	}
	if s.packed.Input != "/home/user/Downloads/marble-run.apk" || s.installedOn != "R5CX10ABCDE" {
		t.Errorf("packed %q on %q", s.packed.Input, s.installedOn)
	}
}

// TestAnotherPublishersAppAsksFirst holds that an app that would go over one
// made from another publisher's app is installed only once the person says
// so, after a question that says who made which, for that one time.
func TestAnotherPublishersAppAsksFirst(t *testing.T) {
	s := newTestService()
	s.otherPublisher = true
	m := press(start(s, 120, 40), strings.Fields(toSettings+toFirst+" p")...)
	if m.dlg == nil || m.dlg.yes != "Install anyway" || s.installedOn != "" {
		t.Fatalf("no question, installed on %q:\n%s", s.installedOn, ansi.Strip(m.render()))
	}
	said := m.dlg.title + " " + strings.Join(m.dlg.text, " ")
	if want := "Install it over another publisher's app? Marble Run on Example Phone X9 was packed from an app signed by " +
		"certificate 3f2a19c0d1e2f3a4. marble-run.apk is not signed. Installed over it, the new one gets all of its data."; said != want {
		t.Errorf("the question says\n%s\nwant\n%s", said, want)
	}
	// No: nothing is installed, and the next try asks again.
	no := press(m, "esc")
	if no.dlg != nil || s.installedOn != "" || no.wiz.other || no.wiz.step != wDevice {
		t.Fatalf("after no: installed on %q, step %d", s.installedOn, no.wiz.step)
	}
	if no = press(no, "enter", "enter"); no.dlg == nil {
		t.Fatal("the second try did not ask")
	}
	yes := press(no, "enter")
	if s.installedOn != "R5CX10ABCDE" || !s.packed.OtherPublisher || yes.wiz.other || yes.wiz.runErr != nil || yes.wiz.step != wDone {
		t.Errorf("after yes: on %q, %+v, %v", s.installedOn, s.packed, yes.wiz.runErr)
	}
	asked(t, s, "install refused", "install refused")
	// A file that cannot say whose app it was packed from may be the same publisher's, and the question says so.
	unsure := m.askOtherPublisher(&core.PublisherError{There: "was packed from an app signed by certificate 3f2a19c0d1e2f3a4",
		File: "old.apk", Says: "was packed with your key by arm32on64 0.4.0 or earlier, which kept no word of whose app it was packed from", Unsure: true})
	if got := unsure.next[len(unsure.next)-1].text[2]; got != "It may be another publisher's, and installed over it, it gets all of the app's data." {
		t.Errorf("unsure: %q", got)
	}
}

// TestTheDonePageSaysWhatTheDeviceGoesOverWith holds that a setting that
// went into the app, and that a value on the device goes over, is named.
func TestTheDonePageSaysWhatTheDeviceGoesOverWith(t *testing.T) {
	s := newTestService()
	s.shadowed = []core.Shadowed{{Key: core.KeyFrameRate, Packed: "60", Runs: "30", Source: core.SourceDevice}}
	m := press(start(s, 120, 40), strings.Fields(toSettings+toFirst+" enter down down enter p")...)
	if page := strings.Join(strings.Fields(ansi.Strip(m.render())), " "); !strings.Contains(page, "framerate=60 went into the app, and 30, set on this device, goes over it") {
		t.Errorf("the done page:\n%s", ansi.Strip(m.render()))
	}
}

// TestOnlyPackingInstallsNothing holds that "Only pack it" packs without a
// device.
func TestOnlyPackingInstallsNothing(t *testing.T) {
	s := newTestService()
	m := press(start(s, 120, 40), strings.Fields("p enter enter down down enter p")...)
	if s.installedOn != "" || m.wiz.step != wDone || m.wiz.runErr != nil {
		t.Fatalf("installed on %q, step %d, error %v", s.installedOn, m.wiz.step, m.wiz.runErr)
	}
	if !strings.Contains(ansi.Strip(m.render()), "✓ Packed") {
		t.Errorf("the done page does not say it is packed:\n%s", ansi.Strip(m.render()))
	}
}

// phones are ready phones that need arm32on64, by the names given.
func phones(names ...string) []core.Device {
	var out []core.Device
	for _, n := range names {
		out = append(out, core.Device{Serial: strings.ToUpper(n), State: "device", Model: n, Android: "17", SDK: 37,
			ABIs: []string{"arm64-v8a"}, PackABI: "arm64-v8a"})
	}
	return out
}

// readsLater is a wizard taken as far as keys on the devices before, the
// answer of a reading that began earlier coming only then, with the
// devices after.
func readsLater(s *testService, before, after []core.Device, keys ...string) model {
	s.devices = before
	m := start(s, 80, 24)
	next, answer := m.Update(snapshotKey("r"))
	m = press(next.(model), keys...)
	s.devices = after
	return m.settle(answer)
}

// readAgain is the interface once the devices were read again, whatever
// screen is open.
func readAgain(m model) model {
	m, cmd := m.reload()
	return m.settle(cmd)
}

// TestTheAppGoesWhereItWasSentTo holds the wizard to the device chosen while
// the devices are read again under it: to that device wherever it stands in
// the list, to a file when that was chosen, and nowhere else when the device
// is gone, which the device page says.
func TestTheAppGoesWhereItWasSentTo(t *testing.T) {
	toSettings := []string{"p", "enter", "enter", "enter"}
	// The second phone, then another is plugged in before it.
	s := newTestService()
	m := readsLater(s, phones("Alpha", "Beta"), phones("Aardvark", "Alpha", "Beta"), "p", "enter", "enter", "down", "enter")
	if m = press(m, "p"); s.installedOn != "BETA" {
		t.Errorf("Beta chosen, installed on %q", s.installedOn)
	}
	// Only a file, with more devices than before.
	s = newTestService()
	m = readsLater(s, phones("Alpha"), phones("Alpha", "Beta"), "p", "enter", "enter", "down", "enter")
	if m = press(m, "p"); s.installedOn != "" || m.wiz.step != wDone || m.wiz.res.Pack.Output == "" {
		t.Errorf("only a file chosen: installed on %q, step %d, file %q", s.installedOn, m.wiz.step, m.wiz.res.Pack.Output)
	}
	// The chosen phone is unplugged, or waits for debugging to be allowed
	// again: back on the device page, nothing chosen until the person does.
	locked := phones("Alpha", "Beta")
	locked[0].State = "unauthorized"
	for _, c := range []struct {
		after []core.Device
		say   string
	}{{phones("Beta"), "Alpha is not connected any more"}, {locked, "Alpha is not ready any more"}} {
		s = newTestService()
		m = readsLater(s, phones("Alpha", "Beta"), c.after, toSettings...)
		if page := ansi.Strip(m.render()); m.wiz.step != wDevice || !m.wiz.to.none() || !strings.Contains(page, c.say) || strings.Contains(page, "●") {
			t.Errorf("%s: step %d, going to %+v:\n%s", c.say, m.wiz.step, m.wiz.to, page)
		}
		if m = press(m, "enter", "p"); s.installedOn != "" || m.wiz.step != wDevice {
			t.Errorf("%s: then installed on %q, step %d", c.say, s.installedOn, m.wiz.step)
		}
		if m = press(m, "down", "enter", "p"); s.installedOn != "BETA" {
			t.Errorf("%s: Beta chosen, installed on %q", c.say, s.installedOn)
		}
	}
}

// TestTryingAgainNeedsTheDevice holds trying again after the phone went away
// in the middle of the install: the device page says so, and the pack starts
// when the phone is back.
func TestTryingAgainNeedsTheDevice(t *testing.T) {
	for _, act := range [][]string{{"enter"}, {"down", "enter"}} {
		s := newTestService()
		s.devices = phones("Alpha", "Beta")
		m := press(start(s, 80, 24), strings.Fields(toSettings)...)
		s.Fail["Install"] = "Alpha went away"
		s.devices = phones("Beta")
		m = press(m, "p")
		s.installedOn = ""
		m = press(m, act...)
		if page := ansi.Strip(m.render()); s.installedOn != "" || m.wiz.step != wDevice || !strings.Contains(page, "Alpha is not connected any more") {
			t.Errorf("%v: installed on %q, step %d:\n%s", act, s.installedOn, m.wiz.step, page)
		}
		delete(s.Fail, "Install")
		s.devices = phones("Alpha", "Beta")
		if m = press(m, "r", "up", "up", "enter", "p"); s.installedOn != "ALPHA" || m.wiz.runErr != nil {
			t.Errorf("%v: with Alpha back, installed on %q, error %v", act, s.installedOn, m.wiz.runErr)
		}
	}
}

// TestTheLatestReadingOfTheDevicesCounts holds two readings under way at
// once: what the one begun first answers is left out, whichever answers
// last.
func TestTheLatestReadingOfTheDevicesCounts(t *testing.T) {
	s := newTestService()
	s.devices = phones("Alpha")
	m := start(s, 80, 24)
	// answer reads the devices and keeps what that says for later.
	answer := func() tea.Msg {
		next, cmd := m.Update(snapshotKey("r"))
		m = next.(model)
		var last tea.Msg
		for _, c := range cmd().(tea.BatchMsg) {
			if msg := c(); msg != nil {
				last = msg
			}
		}
		return last
	}
	first := answer()
	s.devices = phones("Alpha", "Beta")
	second := answer()
	for _, msg := range []tea.Msg{first, second, first} {
		next, cmd := m.Update(msg)
		m = next.(model).settle(cmd)
	}
	if len(m.devices) != 2 || m.loading {
		t.Errorf("after both answered: devices %+v, reading %v", m.devices, m.loading)
	}
}

// TestTheWizardWaitsForTheDevices holds a wizard opened before the devices
// are read: nothing is suggested until they are, then the phone that needs
// the app packed, and the plan is for that phone.
func TestTheWizardWaitsForTheDevices(t *testing.T) {
	s := newTestService()
	withEmulator(s)
	m := newModel(context.Background(), s, newMemFS(), true)
	m.width, m.height, m.still, m.now = 80, 24, true, snapshotNow
	m = press(m, "p", "enter")
	if early := press(m, "enter", "enter", "p"); early.wiz.step != wDevice || s.packed.Input != "" {
		t.Fatalf("before the devices are read ⏎ went to step %d, packed %q", early.wiz.step, s.packed.Input)
	}
	m = m.settle(m.loadDevices())
	if m.wiz.to.dev.Serial != "emulator-5590" || !strings.Contains(ansi.Strip(m.render()), "a test build for x86_64") {
		t.Errorf("after the devices are read, going to %+v:\n%s", m.wiz.to, ansi.Strip(m.render()))
	}
}

// TestTheDevicePageReadsTheDevices holds the device page's reload: it says
// what makes a phone show up, reads the devices on r, and suggests the phone
// plugged in since; while they are read, and when that fails, it says so.
func TestTheDevicePageReadsTheDevices(t *testing.T) {
	s := newTestService()
	s.none = true
	m := press(start(s, 80, 24), "p", "enter", "enter")
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Turn on USB debugging") || !m.wiz.to.file {
		t.Fatalf("with no device, going to %+v:\n%s", m.wiz.to, page)
	}
	s.none = false
	next, cmd := m.Update(snapshotKey("r"))
	m = next.(model)
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Reading devices") {
		t.Errorf("the page does not say the devices are being read:\n%s", page)
	}
	m = m.settle(cmd)
	if page := ansi.Strip(m.render()); m.wiz.to.dev.Serial != "R5CX10ABCDE" || strings.Contains(page, "Reading devices") || strings.Contains(page, "Turn on USB") {
		t.Errorf("after the phone was plugged in, going to %+v:\n%s", m.wiz.to, page)
	}
	// Reading fails: no phone is left to choose, only a file.
	s.Fail["Devices"] = "adb was not found"
	m = press(m, "down", "up", "r")
	if page := ansi.Strip(m.render()); !strings.Contains(page, "✗ Adb was not found") && !strings.Contains(page, "✗ adb was not found") || strings.Contains(page, "Example Phone X9") || !m.wiz.to.file {
		t.Errorf("after the reading failed, going to %+v:\n%s", m.wiz.to, page)
	}
}

// TestNoKeyActsOnWhatIsNotShown holds the home screen after a reading that
// failed: it shows the error alone, no key works on the devices and apps
// read before, and the next reading selects the same device again.
func TestNoKeyActsOnWhatIsNotShown(t *testing.T) {
	s := newTestService()
	m := press(start(s, 80, 24), "down", "up", "tab")
	s.Fail["Devices"] = "adb was not found"
	m = press(m, "r")
	for _, k := range []string{"tab", "enter", "s", "down"} {
		if m = press(m, k); m.screen != scrHome || m.toast != nil || m.focus != 0 {
			t.Errorf("%s: screen %d, status %+v, table %d", k, m.screen, m.toast, m.focus)
		}
	}
	if bar := ansi.Strip(m.keyBar(m.homeKeys())); strings.Contains(bar, "Select") || strings.Contains(bar, "Apps") {
		t.Errorf("the keys under the error: %s", bar)
	}
	delete(s.Fail, "Devices")
	m = press(m, "r", "down", "r")
	s.Fail["Devices"] = "adb was not found"
	m = press(m, "r")
	delete(s.Fail, "Devices")
	if m = press(m, "r"); m.dev != 1 {
		t.Errorf("device %d is selected after the error, want the one before it", m.dev)
	}
}

// TestAnInstallCutShortLeavesTheApp holds what is said of an install stopped
// or failed while its expansion files are copied: the app is installed, the
// home screen has read the device again, and going back lands on the app.
func TestAnInstallCutShortLeavesTheApp(t *testing.T) {
	// Pixel Farm, a bundle with an expansion file.
	bundle := []string{"p", "down", "enter", "enter", "enter", "p"}
	for _, err := range []error{context.Canceled, errors.New("the device's storage is full")} {
		s := newTestService()
		s.cut = err
		m := press(start(s, 80, 24), bundle...)
		page := ansi.Strip(m.render())
		if !strings.Contains(page, "Installed, without all its expansion files") || strings.Contains(page, "Nothing") {
			t.Errorf("%v:\n%s", err, page)
		}
		m = press(m, "esc")
		if apps := m.appsOn(); m.focus != 1 || m.app >= len(apps) || apps[m.app].Package != m.wiz.info.Package {
			t.Errorf("%v: back home on table %d, app %d of %+v", err, m.focus, m.app, apps)
		}
	}
	// An update of it: the app has the files it had.
	for err, want := range map[error]string{
		context.Canceled:                      "Updated, with its old expansion files until it is installed again.",
		errors.New("the connection was lost"): "Updated, but not its expansion files",
	} {
		s := newTestService()
		farmInstalled(s)
		s.cut = err
		m := press(start(s, 100, 30), bundle...)
		if page := ansi.Strip(m.render()); !strings.Contains(page, want) || strings.Contains(page, "without") {
			t.Errorf("an update, %v:\n%s", err, page)
		}
		// But for one that had to go to make room for its new one.
		m.wiz.run.steps[len(m.wiz.run.steps)-1].Keeps = false
		if page := ansi.Strip(m.render()); !strings.Contains(page, "Installed, without all its expansion files") {
			t.Errorf("an update that removed a file, %v:\n%s", err, page)
		}
	}
	// A pack into a file that is stopped has nothing to do with a device.
	s := newTestService()
	s.devices = []core.Device{}
	s.Fail["Pack"] = "stopped"
	m := press(start(s, 80, 24), strings.Fields(toSettings)...)
	m = press(m, "p")
	m.wiz.runErr = context.Canceled
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Nothing was packed.") {
		t.Errorf("a pack into a file, stopped:\n%s", page)
	}
}

// TestTheStopBoxSaysWhatStays holds the questions before a stop and before
// quitting to the work and the step it is at: nothing installed before the
// install, the app and not all its files after it.
func TestTheStopBoxSaysWhatStays(t *testing.T) {
	for _, c := range []struct {
		keys string
		hold int
		want []string
	}{
		{"p down enter enter enter p", 25, []string{"Stop packing", "Nothing is installed, and the files made so far"}},
		{"p down enter enter enter p", 50, []string{"Stop packing", "The app stays, without all its expansion files."}},
		{"p enter enter down down enter p", 25, []string{"Stop packing", "The files made so far are deleted."}},
		// Star Atlas has 64-bit code: installed as it is.
		{"p down down enter enter enter", 5, []string{"Stop installing", "Nothing is installed."}},
	} {
		for _, leave := range []string{"esc", "q"} {
			s := newTestService()
			s.holdAfter = c.hold
			m := press(start(s, 80, 24), append(strings.Fields(c.keys), leave)...)
			page := ansi.Strip(m.render())
			for _, want := range c.want {
				if m.dlg == nil || !strings.Contains(page, want) {
					t.Errorf("%s after %d reports, then %s: no %q:\n%s", c.keys, c.hold, leave, want, page)
				}
			}
		}
	}
	// An update keeps the files it had.
	s := newTestService()
	farmInstalled(s)
	s.holdAfter = 50
	m := press(start(s, 100, 30), strings.Fields("p down enter enter enter p esc")...)
	const keeps = "The app stays, with its old expansion files until it is installed again."
	if m.dlg == nil || strings.Join(m.dlg.text, " ") != keeps {
		t.Errorf("a stop of an update:\n%s", ansi.Strip(m.render()))
	}
}

// TestTheStopBoxGoesWithThePack holds the questions before a stop to a pack
// that goes on under them: their words follow its steps, and they are gone
// once it has ended by itself.
func TestTheStopBoxGoesWithThePack(t *testing.T) {
	for _, leave := range []string{"esc", "q"} {
		s := newTestService()
		s.holdAfter = 25
		m := press(start(s, 80, 24), "p", "down", "enter", "enter", "enter", "p", leave)
		r := m.wiz.run
		next, _ := m.Update(progressMsg{run: r, steps: []core.Step{{Name: "Copying expansion files", Done: 1, Total: 2}}})
		m = next.(model)
		if page := ansi.Strip(m.render()); m.dlg == nil || !strings.Contains(page, "The app stays") {
			t.Errorf("%s: the box does not follow the steps:\n%s", leave, page)
		}
		next, _ = m.Update(progressMsg{run: r, steps: r.steps, then: &runDoneMsg{run: r}})
		if m = next.(model); m.dlg != nil || m.wiz.step != wDone {
			t.Errorf("%s: after the pack ended the box is %+v, step %d", leave, m.dlg, m.wiz.step)
		}
	}
}

// slowToStop is a service whose install, told to stop, deletes its files only
// once somebody waits for it.
type slowToStop struct {
	*testService
	awaited chan struct{}
	deleted atomic.Bool
	// onDevices, when set, is called with each reading of the devices.
	onDevices func()
}

// Devices lists the devices.
func (s *slowToStop) Devices(ctx context.Context, got func([]core.Device)) ([]core.Device, error) {
	if s.onDevices != nil {
		s.onDevices()
	}
	return s.testService.Devices(ctx, got)
}

// Install waits for the stop, then for somebody to wait, and deletes.
func (s *slowToStop) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	<-ctx.Done()
	<-s.awaited
	s.deleted.Store(true)
	return core.InstallResult{}, ctx.Err()
}

// underWay is an interface with a pack of that service running, and no limit
// to waiting for it.
func underWay(t *testing.T, ctx context.Context, s *slowToStop) model {
	s.awaited = make(chan struct{})
	m := newModel(ctx, s, newMemFS(), true)
	m.width, m.height, m.now, m.still = 80, 24, snapshotNow, true
	m = press(m.settle(m.Init()), strings.Fields(toSettings)...)
	m.still = false
	next, _ := m.Update(snapshotKey("p"))
	m = next.(model)
	if m.wiz.run == nil {
		t.Fatalf("p started no pack: step %d, box %+v", m.wiz.step, m.dlg)
	}
	m.wiz.run.limit = func() <-chan struct{} { close(s.awaited); return nil }
	return m
}

// breakingService is a service with a fault in it.
type breakingService struct{ *testService }

// Install runs into the fault.
func (b breakingService) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	progress(core.Step{Name: "Reading", Done: 3, Total: 10})
	panic("index out of range [3]")
}

// TestAFaultInThePackEndsThePackAlone holds that a fault in the work beside
// the screen's loop ends as any failure does, on the page.
func TestAFaultInThePackEndsThePackAlone(t *testing.T) {
	m := press(start(breakingService{newTestService()}, 80, 24), strings.Fields(toSettings)...)
	m.still = false
	next, _ := m.Update(snapshotKey("p"))
	m = next.(model)
	// Its step, or its end at once; then its end.
	for i := 0; i < 2 && m.wiz.step == wPacking; i++ {
		next, _ = m.Update(m.wiz.run.wait()())
		m = next.(model)
	}
	page := ansi.Strip(m.render())
	if m.wiz.step != wDone || !strings.Contains(page, "Packing failed") || !strings.Contains(page, "index out of range [3]") {
		t.Errorf("step %d:\n%s", m.wiz.step, page)
	}
}

// TestQuittingWaitsForTheCleanUp holds quitting while a pack runs: the
// screen says it is stopping, nothing can be started, and the program ends
// only once the pack has deleted its files, or when that takes too long.
func TestQuittingWaitsForTheCleanUp(t *testing.T) {
	s := &slowToStop{testService: newTestService()}
	m := underWay(t, context.Background(), s)
	next, _ := m.Update(snapshotKey("q"))
	next, cmd := next.(model).Update(snapshotKey("enter"))
	m = next.(model)
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Stopping") {
		t.Errorf("the page does not say it is stopping:\n%s", page)
	}
	if next, more := m.Update(snapshotKey("esc")); more != nil || next.(model).screen != scrWizard || next.(model).dlg != nil {
		t.Error("a key still does something while the program ends")
	}
	if _, quits := cmd().(tea.QuitMsg); !quits || !s.deleted.Load() {
		t.Errorf("quits: %v; the pack had deleted its files: %v", quits, s.deleted.Load())
	}
	// One that never ends is left behind.
	r := newRun(func() {})
	late := make(chan struct{})
	close(late)
	r.limit = func() <-chan struct{} { return late }
	r.await()
}

// lastPart is a service whose work is in the part that goes on to its end
// when it is told to stop, until end is closed.
type lastPart struct {
	*testService
	end chan struct{}
	err error
}

// Install says that it is in its last part, and stays there.
func (s lastPart) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	progress(core.Step{Name: "Putting it in place", Ends: true})
	<-s.end
	return core.InstallResult{}, s.err
}

// TestTheLastPartIsWaitedFor holds that nothing stays halfway: quitting in
// the part of the work that goes on to its end waits for that however long
// it takes, and says so; ctrl+c once more ends it at once.
func TestTheLastPartIsWaitedFor(t *testing.T) {
	half := &core.UnfinishedError{Err: errors.New("not all folders are in place")}
	leaving := func(s lastPart) (model, tea.Cmd) {
		m := newModel(context.Background(), s, newMemFS(), true)
		m.width, m.height, m.now, m.still = 80, 24, snapshotNow, true
		m = press(m.settle(m.Init()), strings.Fields(toSettings)...)
		m.still = false
		next, _ := m.Update(snapshotKey("p"))
		m = next.(model)
		next, _ = m.Update(m.wiz.run.wait()())
		// The time for cleaning up is over at once.
		late := make(chan struct{})
		close(late)
		m = next.(model)
		m.wiz.run.limit = func() <-chan struct{} { return late }
		next, _ = m.Update(snapshotKey("q"))
		if page := ansi.Strip(next.(model).render()); !strings.Contains(page, "The rest goes in place first") {
			t.Errorf("the question does not say what is waited for:\n%s", page)
		}
		next, cmd := next.(model).Update(snapshotKey("enter"))
		m = next.(model)
		if page := ansi.Strip(m.render()); !strings.Contains(page, "Stopping") || !strings.Contains(page, "ctrl+c") {
			t.Errorf("the page does not say what is waited for:\n%s", page)
		}
		return m, cmd
	}
	s := lastPart{newTestService(), make(chan struct{}), half}
	m, cmd := leaving(s)
	quit := make(chan tea.Msg, 1)
	go func() { quit <- cmd() }()
	select {
	case <-quit:
		t.Error("the program ends before the last part has")
	case <-time.After(50 * time.Millisecond):
	}
	close(s.end)
	if _, quits := (<-quit).(tea.QuitMsg); !quits || m.wiz.run.halfway != half {
		t.Errorf("quits: %v, halfway: %v", quits, m.wiz.run.halfway)
	}
	// Not waited for when the person says so.
	s = lastPart{newTestService(), make(chan struct{}), nil}
	defer close(s.end)
	m, cmd = leaving(s)
	_, now := m.Update(snapshotKey("ctrl+c"))
	if now == nil {
		t.Fatal("ctrl+c does nothing")
	}
	if _, quits := now().(tea.QuitMsg); !quits {
		t.Error("ctrl+c does not end the program")
	}
	// Whoever waits is let go.
	cmd()
}

// clearingAway is a service whose work, told to stop, clears away what it
// copied to the device until end is closed.
type clearingAway struct {
	*testService
	end chan struct{}
}

// Install stops when it is told to, and clears away until end.
func (s clearingAway) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	progress(core.Step{Name: "Copying folders", Keeps: true})
	<-ctx.Done()
	progress(core.Step{Name: core.ClearStep, Keeps: true, Ends: true})
	<-s.end
	return core.InstallResult{}, ctx.Err()
}

// TestClearingAwayIsWaitedFor holds that quitting while work clears away
// what it copied to the device waits for that past the time a pack's own
// files get, and says so: nothing of the copy stays there.
func TestClearingAwayIsWaitedFor(t *testing.T) {
	s := clearingAway{newTestService(), make(chan struct{})}
	m := newModel(context.Background(), s, newMemFS(), true)
	m.width, m.height, m.now, m.still = 80, 24, snapshotNow, true
	m = press(m.settle(m.Init()), strings.Fields(toSettings)...)
	m.still = false
	next, _ := m.Update(snapshotKey("p"))
	m = next.(model)
	next, _ = m.Update(m.wiz.run.wait()())
	m = next.(model)
	// The time for a pack's own files is over as soon as the clearing has begun.
	r := m.wiz.run
	r.limit = func() <-chan struct{} {
		over := make(chan struct{})
		go func() {
			for !r.ending() {
				time.Sleep(time.Millisecond)
			}
			close(over)
		}()
		return over
	}
	next, _ = m.Update(snapshotKey("q"))
	next, cmd := next.(model).Update(snapshotKey("enter"))
	m = next.(model)
	next, _ = m.Update(r.wait()())
	m = next.(model)
	page := ansi.Strip(m.render())
	if !strings.Contains(page, "Stopping") || !strings.Contains(strings.Join(strings.Fields(page), " "), "cleared away first") || !strings.Contains(page, "ctrl+c") {
		t.Errorf("the page does not say what is waited for:\n%s", page)
	}
	// The copy that was stopped is not done.
	for _, l := range strings.Split(page, "\n") {
		if strings.Contains(l, "Copying folders") && (strings.Contains(l, "done") || strings.Contains(l, "✓")) {
			t.Errorf("the copy that was stopped is done: %s", l)
		}
	}
	quit := make(chan tea.Msg, 1)
	go func() { quit <- cmd() }()
	select {
	case <-quit:
		t.Error("the program ends before the copy is cleared away")
	case <-time.After(50 * time.Millisecond):
	}
	close(s.end)
	if _, quits := (<-quit).(tea.QuitMsg); !quits {
		t.Error("the program does not end once the copy is cleared away")
	}
}

// TestWhatStayedHalfwayIsSaid holds that the program says what stayed
// halfway when its screen is gone.
func TestWhatStayedHalfwayIsSaid(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	half := &core.UnfinishedError{Err: errors.New("not all folders are in place")}
	s := lastPart{newTestService(), make(chan struct{}), half}
	m := newModel(ctx, s, newMemFS(), true)
	m.width, m.height, m.now, m.still = 80, 24, snapshotNow, true
	m = press(m.settle(m.Init()), strings.Fields(toSettings)...)
	m.still = false
	next, _ := m.Update(snapshotKey("p"))
	m = next.(model)
	time.AfterFunc(50*time.Millisecond, func() { cancel(); close(s.end) })
	if err := m.run(tea.WithInput(nil), tea.WithOutput(io.Discard)); !errors.Is(err, half) {
		t.Errorf("the interface ended with %v, want %v", err, half)
	}
}

// TestTheInterfaceEndsWithItsContext holds what a signal or a closed
// terminal does: the interface ends without an error, and a pack running
// then has deleted its files first.
func TestTheInterfaceEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &slowToStop{testService: newTestService()}
	m := underWay(t, ctx, s)
	// The interface is up once it reads the devices.
	s.onDevices = cancel
	if err := m.run(tea.WithInput(nil), tea.WithOutput(io.Discard)); err != nil {
		t.Errorf("the interface ended with %v", err)
	}
	if !s.deleted.Load() {
		t.Error("the interface ended before the pack had deleted its files")
	}
}

// TestAnInstallShowsOnTheHomeScreen holds that after an install the home
// screen lists the new app on its device.
func TestAnInstallShowsOnTheHomeScreen(t *testing.T) {
	m := press(start(newTestService(), 120, 40), strings.Fields("p down down down enter enter enter p")...)
	// Back to devices: the last of the done page's actions.
	m = press(m, "down", "down", "down", "enter")
	if m.screen != scrHome {
		t.Fatalf("screen %d, want home", m.screen)
	}
	found := false
	for _, a := range m.apps["R5CX10ABCDE"] {
		found = found || a.Label == "Survey Kit"
	}
	if !found {
		t.Errorf("Survey Kit is not listed after its install: %+v", m.apps["R5CX10ABCDE"])
	}
}

// TestAnAppWith64BitCodeIsInstalledAsItIs holds that an app that needs no
// packing skips the settings, goes on the device unchanged, and makes no
// signing key; with no device ready there is nothing to go on to.
func TestAnAppWith64BitCodeIsInstalledAsItIs(t *testing.T) {
	s := newTestService()
	s.noKey = true
	m := press(start(s, 80, 24), "p", "down", "down", "enter")
	if !strings.Contains(ansi.Strip(m.render()), "It has 64-bit code") {
		t.Fatalf("the app page does not say it has 64-bit code:\n%s", ansi.Strip(m.render()))
	}
	if m = press(m, "enter"); m.wiz.step != wDevice || strings.Contains(ansi.Strip(m.render()), "Only pack it") {
		t.Fatalf("⏎ went to step %d:\n%s", m.wiz.step, ansi.Strip(m.render()))
	}
	m = press(m, "enter")
	if m.wiz.step != wDone || m.wiz.runErr != nil || !s.packed.AsIs || len(s.packed.Settings) != 0 || s.installedOn != "R5CX10ABCDE" {
		t.Fatalf("step %d, error %v, options %+v on %q", m.wiz.step, m.wiz.runErr, s.packed, s.installedOn)
	}
	if m.wiz.res.Pack.NewKey != "" || !s.noKey {
		t.Errorf("a key was made though nothing was signed")
	}
	// The same file with no device to go to: ⏎ does nothing there.
	s = newTestService()
	s.devices = waiting
	m = press(start(s, 80, 24), "p", "down", "down", "enter", "enter", "enter")
	if m.wiz.step != wDevice || s.installedOn != "" {
		t.Errorf("with no device ready: step %d, installed on %q", m.wiz.step, s.installedOn)
	}
}

// TestAFailedInstallTellsOfTheNewKey holds that an install that fails after
// its pack made the signing key says where the key is and offers a copy: no
// later pack says it again.
func TestAFailedInstallTellsOfTheNewKey(t *testing.T) {
	s := newTestService()
	s.noKey = true
	s.Fail["Install"] = "the device is out of storage"
	m := press(start(s, 80, 24), strings.Fields(toPacked)...)
	if page := ansi.Strip(m.render()); !strings.Contains(page, "New signing key") || !strings.Contains(page, "out of storage") {
		t.Errorf("the page does not tell of the key made:\n%s", page)
	}
	if m = press(m, "down", "down", "enter"); m.screen != scrWizard || m.dlg == nil || !strings.Contains(m.dlg.title, "Export") {
		t.Errorf("a copy of the key leads to screen %d, box %+v", m.screen, m.dlg)
	}
}

// TestTheNewKeyIsOfferedOnce holds that the pack that made the signing key
// says where it is and opens the box that keeps a copy, and the next pack
// says nothing of it.
func TestTheNewKeyIsOfferedOnce(t *testing.T) {
	s := newTestService()
	s.noKey = true
	m := press(start(s, 120, 40), strings.Fields(toPacked)...)
	if page := ansi.Strip(m.render()); !strings.Contains(page, "New signing key") || !strings.Contains(page, "signing-key.pem") {
		t.Fatalf("the done page does not name the new key:\n%s", page)
	}
	m = press(m, "down", "enter")
	if m.screen != scrWizard || m.dlg == nil || m.dlg.title != "Export the signing key" {
		t.Fatalf("keeping a copy opened screen %d, box %+v", m.screen, m.dlg)
	}
	m = press(start(s, 120, 40), strings.Fields(toPacked)...)
	if page := ansi.Strip(m.render()); strings.Contains(page, "New signing key") {
		t.Errorf("the second pack names the key again:\n%s", page)
	}
}

// TestHomeSelectsTheInstalledApp holds that going back to the home screen
// after an install lands on the app installed, on its device.
func TestHomeSelectsTheInstalledApp(t *testing.T) {
	for _, back := range []string{"down down enter", "esc"} {
		m := press(start(newTestService(), 120, 40), strings.Fields(toPacked+" "+back)...)
		apps := m.appsOn()
		if m.screen != scrHome || m.focus != 1 || m.app >= len(apps) || apps[m.app].Package != m.wiz.res.Pack.Info.Package {
			t.Errorf("%s: screen %d, table %d, app %d of %+v", back, m.screen, m.focus, m.app, apps)
		}
	}
}

// TestReadingAgainKeepsTheSelection holds the selected app by what it is when
// the devices are read again, not by its row: another app installed before
// it in the list, and the app just installed whose reading ends only once
// the home screen is back.
func TestReadingAgainKeepsTheSelection(t *testing.T) {
	s := newTestService()
	m := press(start(s, 80, 24), "tab", "down")
	if a := m.appsOn()[m.app]; a.Label != "Marble Run" {
		t.Fatalf("selected %s", a.Label)
	}
	// Another computer, or the command line, installs an app meanwhile.
	if _, err := s.Service.Install(context.Background(), "R5CX10ABCDE", core.PackOptions{Input: "aurora.apk"}, func(core.Step) {}); err != nil {
		t.Fatal(err)
	}
	m = press(m, "r")
	if apps := m.appsOn(); len(apps) != 4 || apps[m.app].Label != "Marble Run" || m.focus != 1 {
		t.Errorf("after another app came: row %d of %+v", m.app, apps)
	}
	// Survey Kit, installed and left before the device is read again.
	m = press(start(newTestService(), 80, 24), "p", "down", "down", "down", "enter", "enter", "enter")
	m, packing := later(m, "p")
	next, reading := m.Update(firstMsg(packing))
	m = press(next.(model), "esc").settle(reading)
	if apps := m.appsOn(); m.screen != scrHome || m.focus != 1 || apps[m.app].Package != m.wiz.info.Package {
		t.Errorf("left before the reading: table %d, row %d of %+v", m.focus, m.app, apps)
	}
	// Whoever moved on meanwhile stays where they went.
	m = press(start(newTestService(), 80, 24), "p", "down", "down", "down", "enter", "enter", "enter")
	m, packing = later(m, "p")
	next, reading = m.Update(firstMsg(packing))
	m = press(next.(model), "esc", "tab").settle(reading)
	if m = press(m, "r"); m.appsOn()[m.app].Package == m.wiz.info.Package {
		t.Errorf("moved on, then back on the app installed, row %d", m.app)
	}
}

// firstMsg is the answer of one piece of work, or of the first in a batch.
func firstMsg(cmd tea.Cmd) tea.Msg {
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		return firstMsg(b[0])
	}
	return msg
}

// TestImportAsksOverAKeyThatCannotBeRead holds that a key file that is there
// but cannot be read is not replaced without a question, as a good one is
// not.
func TestImportAsksOverAKeyThatCannotBeRead(t *testing.T) {
	s := newTestService()
	s.Fail["KeyInfo"] = "the key's file is damaged"
	m := press(start(s, 80, 24), "k", "i", "type:~/arm32on64-signing-key.json", "tab", "type:secret-words", "enter")
	if s.imported || m.dlg == nil || m.dlg.title != "Replace the signing key?" || !strings.Contains(m.dlg.text[0], "cannot be read") {
		t.Fatalf("imported: %v, box %+v", s.imported, m.dlg)
	}
	if press(m, "enter"); !s.imported {
		t.Error("Replace did not import the key")
	}
}

// TestAPastedPathIsTakenWhole holds what people paste for a path: with the
// quotes or the backslashes a terminal or Windows puts in it, or a link; one
// that says where it starts takes the place of what the box held, any other
// goes on from there.
func TestAPastedPathIsTakenWhole(t *testing.T) {
	windows := pathRules{sep: `\`, clean: func(p string) string { return strings.ReplaceAll(p, "/", `\`) },
		isAbs: func(p string) bool { return len(p) > 2 && p[1] == ':' }}
	for _, c := range []struct {
		paths              pathRules
		held, pasted, want string
	}{
		{slashPaths, "~/Downloads/", "/srv/apps/a.apk\n", "/srv/apps/a.apk"},
		{slashPaths, "~/Downloads/", "~/Documents/a.apk", "~/Documents/a.apk"},
		{slashPaths, "~/Downloads/", "'/srv/my apps/it'\\''s.apk' ", "/srv/my apps/it's.apk"},
		{slashPaths, "~/Downloads/", `/srv/my\ apps/a\(1\).apk `, "/srv/my apps/a(1).apk"},
		{slashPaths, "~/Downloads/", "file:///srv/my%20apps/a.apk", "/srv/my apps/a.apk"},
		{slashPaths, "~/Downloads/", "old-builds", "~/Downloads/old-builds"},
		{windows, `~\Downloads\`, `"D:\My apps\a.apk"`, `D:\My apps\a.apk`},
		{windows, `~\Downloads\`, "file:///D:/My%20apps/a.apk", `D:\My apps\a.apk`},
	} {
		f := field{value: []rune(c.held), paths: &c.paths}
		if f.paste(c.pasted); f.text() != c.want {
			t.Errorf("%q pasted after %q: %q, want %q", c.pasted, c.held, f.text(), c.want)
		}
	}
	// A password is taken as it is.
	f := field{}
	if f.paste(`"a\ b"`); f.text() != `"a\ b"` {
		t.Errorf("a pasted password became %q", f.text())
	}
	// On the file page the box opens with it, and ⏎ goes there.
	m := press(start(newTestService(), 80, 24), "p", "type:'/home/user/Downloads/old-builds/marble-run-1.7.apk'")
	if m.dlg == nil || m.dlg.fields[0].text() != "/home/user/Downloads/old-builds/marble-run-1.7.apk" {
		t.Fatalf("a path pasted on the file page: box %+v", m.dlg)
	}
	if m = press(m, "enter"); m.wiz.path != "/home/user/Downloads/old-builds/marble-run-1.7.apk" || m.wiz.step != wApp {
		t.Errorf("⏎ reads %q, step %d", m.wiz.path, m.wiz.step)
	}
	// Quotes typed by hand count as little, and ctrl+u clears the line.
	m = press(start(newTestService(), 80, 24), "p", "/", "ctrl+u")
	for _, r := range `"~/Downloads/old-builds"` {
		m = press(m, string(r))
	}
	if m = press(m, "enter"); m.wiz.dir != "/home/user/Downloads/old-builds" {
		t.Errorf("a quoted path typed leads to %s, box %+v", m.wiz.dir, m.dlg)
	}
}

// TestFailuresNameTheirPart holds that the done page says which part of the
// work failed: the pack, the install, or the expansion files after it.
func TestFailuresNameTheirPart(t *testing.T) {
	for _, c := range []struct{ step, want string }{
		{"Signing", "Packing failed"},
		{"Installing", "Installing failed"},
		{"Copying expansion files", "Installed, without all its expansion files"},
	} {
		m := model{wiz: wizard{step: wDone, info: core.ApkInfo{ABIs: []string{"armeabi-v7a"}}, run: &runState{steps: []core.Step{{Name: c.step}}}}}
		if got := m.failed(); got != c.want {
			t.Errorf("failed while %s: %q, want %q", c.step, got, c.want)
		}
	}
}

// TestAnAmountIsShownWhole holds that how much of a copy is done fits its column, unit and all, whatever the size.
func TestAnAmountIsShownWhole(t *testing.T) {
	const mb = 1 << 20
	for total, want := range map[int64]string{
		80 * mb:              "40.0 of 80.0 MB",
		99*mb + 99*mb/100:    "49 of 99 MB",
		175 * mb:             "87 of 175 MB",
		1024*mb - 1:          "511 of 1023 MB",
		2253 * mb:            "1.1 of 2.2 GB",
		120 * 1024 * mb:      "60 of 120 GB",
		1024 * 1024 * mb / 2: "256 of 512 GB",
	} {
		if got := ofSize(total/2, total); got != want {
			t.Errorf("half of %d is %q, want %q", total, got, want)
		}
		m := model{width: 100, height: 27, wiz: wizard{step: wPacking, info: core.ApkInfo{OBBs: []string{"main.1.org.example.obb"}},
			run: &runState{serial: "R5CX10ABCDE", steps: []core.Step{{Name: "Copying expansion files", Done: total / 2, Total: total, Bytes: true}}}}}
		if page := ansi.Strip(strings.Join(m.packingPage(80), "\n")); !strings.Contains(page, want) {
			t.Errorf("the page does not say %q:\n%s", want, page)
		}
	}
}

// TestTypedPathsOpenFoldersAndRefuseOtherFiles holds the path box: a folder
// opens, a file that is not an app is refused in the box.
func TestTypedPathsOpenFoldersAndRefuseOtherFiles(t *testing.T) {
	m := press(start(newTestService(), 80, 24), "p", "/", "type:old-builds", "enter")
	if m.dlg != nil || m.wiz.dir != "/home/user/Downloads/old-builds" {
		t.Fatalf("after a folder's path: box %v, folder %q", m.dlg != nil, m.wiz.dir)
	}
	if m = press(m, "/", "ctrl+u"); m.dlg == nil {
		t.Fatal("/ opened no path box")
	}
	m.dlg.fields[0].value = []rune("~/Downloads/notes.pdf")
	m = press(m, "enter")
	if m.dlg == nil || !strings.Contains(m.dlg.err, "not an app file") {
		t.Errorf("a PDF's path: box %+v", m.dlg)
	}
}

// TestLeavingWithChangesAsksFirst holds that leaving an app's page with
// changes not applied asks, and leaves on ⏎.
func TestLeavingWithChangesAsksFirst(t *testing.T) {
	m := press(start(newTestService(), 80, 24), strings.Fields("tab enter enter down down enter esc")...)
	if m.dlg == nil || m.screen != scrApp {
		t.Fatalf("esc with changes: box %v, screen %d", m.dlg != nil, m.screen)
	}
	if m = press(m, "enter"); m.screen != scrHome || m.dlg != nil {
		t.Errorf("⏎ in the box: screen %d, box %v", m.screen, m.dlg != nil)
	}
}

// TestExportRefusesAShortPassword holds the export box's checks.
func TestExportRefusesAShortPassword(t *testing.T) {
	m := press(start(newTestService(), 80, 24), "k", "e", "tab", "type:short", "tab", "type:short", "enter")
	if m.dlg == nil || !strings.Contains(m.dlg.err, "8 characters") || m.dlg.focus != 1 {
		t.Fatalf("a short password: %+v", m.dlg)
	}
	m.dlg.fields[1].value, m.dlg.fields[2].value = []rune("long enough"), []rune("long enough")
	// The name offered is taken in the made-up home: a file is there.
	if m = press(m, "enter"); m.dlg == nil || !strings.Contains(m.dlg.err, "already") || m.dlg.focus != 0 {
		t.Fatalf("a taken name: %+v", m.dlg)
	}
	m.dlg.fields[0].value = []rune("~/backup-key.json")
	if m = press(m, "enter"); m.dlg != nil || m.toast == nil || !strings.Contains(m.toast.text, "Exported") {
		t.Errorf("a good password: box %+v, toast %+v", m.dlg, m.toast)
	}
}

// TestImportReplacesTheKeyAfterAsking holds that importing over a key asks
// first and then shows the new key.
func TestImportReplacesTheKeyAfterAsking(t *testing.T) {
	m := press(start(newTestService(), 80, 24), "k", "i", "type:~/arm32on64-signing-key.json", "tab", "type:secret-words", "enter")
	if m.dlg == nil || m.dlg.title != "Replace the signing key?" {
		t.Fatalf("importing over a key does not ask: %+v", m.dlg)
	}
	m = press(m, "enter")
	if !strings.HasPrefix(m.key.info.Fingerprint, "a7c0") {
		t.Errorf("the page shows the key %s after the import", m.key.info.Fingerprint)
	}
}

// TestCapsLockAndAltGrType holds the keys as a Windows console sends them:
// with Caps Lock on a letter comes in upper case, AltGr as Ctrl and Alt. A
// field takes both, and a screen's letter does what it does in lower case.
func TestCapsLockAndAltGrType(t *testing.T) {
	caps := func(r rune) tea.KeyPressMsg {
		return tea.KeyPressMsg{Code: r, Text: strings.ToUpper(string(r)), Mod: tea.ModCapsLock}
	}
	f := field{}
	for _, k := range []tea.KeyPressMsg{caps('a'), {Code: '\\', Text: `\`, Mod: tea.ModCtrl | tea.ModAlt}, {Code: 'u', Mod: tea.ModAlt}} {
		f.key(k)
	}
	if f.text() != `A\` {
		t.Errorf("the field holds %q, want %q", f.text(), `A\`)
	}
	next, _ := start(newTestService(), 80, 24).Update(caps('p'))
	if m := next.(model); m.screen != scrWizard {
		t.Errorf("p with Caps Lock on opened screen %d, want the wizard", m.screen)
	}
}

// TestClicksSelectAndOpen holds the mouse: a click selects a row, a click
// on the selected row opens it.
func TestClicksSelectAndOpen(t *testing.T) {
	m := start(newTestService(), 120, 40)
	click := func(m model, x, y int) model {
		next, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		return next.(model).settle(cmd)
	}
	// The emulator's row: the second device, the body's second row.
	if m = click(m, 10, 4); m.dev != 1 {
		t.Fatalf("a click on the emulator selected device %d", m.dev)
	}
	m = click(m, 10, 3)
	// Pixel Farm, the third app, under the apps table's header.
	m = click(m, 10, 10)
	if m.focus != 1 || m.app != 2 {
		t.Fatalf("a click on Pixel Farm: focus %d, app %d", m.focus, m.app)
	}
	if m = click(m, 10, 10); m.screen != scrApp || m.ap.app.Label != "Pixel Farm" {
		t.Errorf("a second click: screen %d, app %q", m.screen, m.ap.app.Label)
	}
}

// TestTooSmallSaysSo holds the screen below the least size.
func TestTooSmallSaysSo(t *testing.T) {
	m := start(newTestService(), 50, 14)
	f := m.render()
	if !strings.Contains(ansi.Strip(f), "Make the window larger") {
		t.Errorf("a small screen:\n%s", ansi.Strip(f))
	}
	for i, l := range strings.Split(f, "\n") {
		if w := ansi.StringWidth(l); w != 50 {
			t.Errorf("line %d is %d cells", i, w)
		}
	}
}

// blockingService installs until it is stopped.
type blockingService struct{ *testService }

// Install reports a step and waits for the stop.
func (b blockingService) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	progress(core.Step{Name: "Reading", Done: 3, Total: 10})
	<-ctx.Done()
	return core.InstallResult{}, ctx.Err()
}

// TestStoppingAPackCancelsIt holds that esc, then ⏎ in the box, stops the
// service's work, and the wizard says it stopped: run as the program runs
// it, the work in its own goroutine.
func TestStoppingAPackCancelsIt(t *testing.T) {
	m := start(blockingService{newTestService()}, 120, 40)
	m = press(m, strings.Fields(toSettings)...)
	m.still = false
	// p starts the pack; its first message is the step it reports.
	next, cmd := m.Update(snapshotKey("p"))
	m = next.(model)
	// A pack that never started has no run to wait on: say so, not crash.
	r := m.wiz.run
	if r == nil {
		t.Fatalf("p started no pack: step %d, box %+v", m.wiz.step, m.dlg)
	}
	msg := r.wait()()
	next, _ = m.Update(msg)
	m = next.(model)
	if len(m.wiz.run.steps) != 1 {
		t.Fatalf("steps under way: %+v", m.wiz.run.steps)
	}
	_ = cmd
	// esc asks; ⏎ stops.
	next, _ = m.Update(snapshotKey("esc"))
	m = next.(model)
	next, _ = m.Update(snapshotKey("enter"))
	m = next.(model)
	// Until the work has ended the page says it is stopping, and esc asks
	// nothing more.
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Stopping") || strings.Contains(page, "esc") {
		t.Errorf("the page does not say it is stopping:\n%s", page)
	}
	next, _ = m.Update(snapshotKey("esc"))
	if m = next.(model); m.dlg != nil {
		t.Errorf("esc asks again while it stops: %+v", m.dlg)
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- r.wait()() }()
	select {
	case msg = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the pack did not stop")
	}
	next, _ = m.Update(msg)
	m = next.(model)
	if m.wiz.step != wDone || !errors.Is(m.wiz.runErr, context.Canceled) {
		t.Fatalf("after the stop: step %d, error %v", m.wiz.step, m.wiz.runErr)
	}
	if !strings.Contains(ansi.Strip(m.render()), "Stopped") {
		t.Errorf("the page does not say it stopped:\n%s", ansi.Strip(m.render()))
	}
}

// TestBackgroundGuess holds what COLORFGBG says of the background.
func TestBackgroundGuess(t *testing.T) {
	for v, dark := range map[string]bool{"": true, "15;0": true, "0;15": false, "0;7": false, "15;default;0": true, "junk": true} {
		if got := guessDark(v); got != dark {
			t.Errorf("COLORFGBG=%q: dark %v, want %v", v, got, dark)
		}
	}
}

// TestTheTilesAreCoresSettings holds the tiles to core's settings: one tile
// for every key, each offered value one core takes, and the default among
// the values offered.
func TestTheTilesAreCoresSettings(t *testing.T) {
	keys := map[string]bool{}
	for _, c := range catalogue {
		keys[c.key] = true
		if _, ok := core.Setting(c.key); !ok {
			t.Errorf("a tile for %q, which is not a setting", c.key)
		}
		offered := false
		for _, ch := range c.choices {
			if _, err := (core.Settings{c.key: ch.value}).Validate(); err != nil {
				t.Errorf("%s offers %q: %v", c.key, ch.value, err)
			}
			offered = offered || ch.value == core.Defaults()[c.key]
		}
		if !offered {
			t.Errorf("%s does not offer its default %q", c.key, core.Defaults()[c.key])
		}
		for from, to := range c.same {
			if _, err := (core.Settings{c.key: from}).Validate(); err != nil || c.index(from) != c.index(to) {
				t.Errorf("%s: %q stands for %q, which core or the choices do not have", c.key, from, to)
			}
		}
	}
	for _, k := range core.SettingKeys {
		if !keys[k] {
			t.Errorf("no tile for %q", k)
		}
	}
}

// TestMarksFollowTheConsole holds which marks each kind of terminal gets.
func TestMarksFollowTheConsole(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	for _, c := range []struct {
		goos string
		env  func(string) string
		cp   uint32
		want MarkSet
	}{
		{"linux", env(), 0, MarksUnicode},
		{"darwin", env(), 0, MarksUnicode},
		{"windows", env("WT_SESSION", "1a2b"), 949, MarksUnicode},
		{"windows", env("TERM_PROGRAM", "vscode"), 437, MarksUnicode},
		{"windows", env(), 437, MarksPlain},
		{"windows", env(), 65001, MarksPlain},
		{"windows", env(), 932, MarksASCII},
		{"windows", env(), 949, MarksASCII},
	} {
		if got := MarksFor(c.goos, c.env, c.cp); got != c.want {
			t.Errorf("%s on code page %d: marks %d, want %d", c.goos, c.cp, got, c.want)
		}
	}
}

// TestPathsBreakBetweenNames holds a long path in a box broken after a
// separator, not in the middle of a name.
func TestPathsBreakBetweenNames(t *testing.T) {
	got := pathLines("~/Downloads/arm32on64-report-org.arm32on64.test.jni-20261209-130351.zip", 60)
	want := []string{"~/Downloads/arm32on64-report-org.arm32on64.test.jni-", "20261209-130351.zip"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines %q, want %q", got, want)
	}
	if got := pathLines(strings.Repeat("x", 25), 10); len(got) != 3 || got[0] != strings.Repeat("x", 10) {
		t.Errorf("a path with nothing to break at: %q", got)
	}
	if got := pathLines(`C:\Users\someone\Downloads\app.apk`, 24); got[0] != `C:\Users\someone\` {
		t.Errorf("a Windows path: %q", got)
	}
}

// TestHomeIsATildeOnThisComputer holds the computer's own path rules: the
// home folder written as "~" with this computer's slash, and a typed "~/"
// or, on Windows, "~\" read back to the same folder.
func TestHomeIsATildeOnThisComputer(t *testing.T) {
	home := filepath.Join(t.TempDir(), "someone")
	app := filepath.Join(home, "Downloads", "app.apk")
	if got, want := osPaths.tilde(app, home), "~"+string(filepath.Separator)+filepath.Join("Downloads", "app.apk"); got != want {
		t.Errorf("tilde: %q, want %q", got, want)
	}
	typed := []string{"~/Downloads/app.apk"}
	if filepath.Separator == '\\' {
		typed = append(typed, `~\Downloads\app.apk`)
	}
	for _, in := range typed {
		if got := osPaths.untilde(in, home); got != app {
			t.Errorf("untilde(%q): %q, want %q", in, got, app)
		}
	}
	// A folder that only starts like the home folder is not under it.
	if got := osPaths.tilde(home+"-old", home); got != home+"-old" {
		t.Errorf("a neighbour of the home folder: %q", got)
	}
}

// TestThePlanFollowsTheDevice holds the app page's plan: it is the
// service's, for the device chosen, and asked again when the device changes.
func TestThePlanFollowsTheDevice(t *testing.T) {
	s := newTestService()
	withEmulator(s)
	m := press(start(s, 120, 40), "p", "enter")
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Leaves the 32-bit library folders out (a test build for x86_64)") {
		t.Fatalf("the emulator's plan is not shown:\n%s", page)
	}
	// Only packing makes the phones' build: back on the app page, the plan says so.
	m = press(m, "enter", "down", "backspace")
	page := ansi.Strip(m.render())
	if m.wiz.step != wApp || strings.Contains(page, "test build") || !strings.Contains(page, "runtime 0.1.0 for arm64-v8a") {
		t.Errorf("after choosing only to pack, step %d:\n%s", m.wiz.step, page)
	}
	// The emulator again, packed for it.
	press(m, "enter", "up", "enter", "p")
	if s.packed.HostABI != "x86_64" || s.installedOn != "emulator-5590" {
		t.Errorf("packed for %q on %q", s.packed.HostABI, s.installedOn)
	}
}

// TestNoPercentOfUnknown shows a step that cannot say how far it is with a moving bar and
// no number, which would stay at 0%.
func TestNoPercentOfUnknown(t *testing.T) {
	m := start(newTestService(), 80, 24)
	m.wiz.run = &runState{steps: []core.Step{{Name: "Reading", Done: 1, Total: 1}, {Name: "Installing"}}}
	page := ansi.Strip(strings.Join(m.packingPage(76), "\n"))
	if strings.Contains(page, "%") || !strings.Contains(page, "Installing") {
		t.Errorf("the packing page:\n%s", page)
	}
}

// TestDeviceQuestionUnderItsStep shows what the device asks under the step that waits for the answer, whole on a narrow
// screen, and no longer once the step is done.
func TestDeviceQuestionUnderItsStep(t *testing.T) {
	m := start(newTestService(), 60, 24)
	asks := "Google Play Protect asks about the app on the device: choose More details, then Install anyway"
	m.wiz.run = &runState{steps: []core.Step{{Name: "Reading", Done: 1, Total: 1}, {Name: "Installing", Asks: asks}}}
	page := ansi.Strip(strings.Join(m.packingPage(56), "\n"))
	// Every word of it, in order, over the lines it takes.
	if !strings.Contains(strings.Join(strings.Fields(page), " "), asks+".") || strings.Index(page, "Installing") > strings.Index(page, "Google Play") {
		t.Errorf("the packing page:\n%s", page)
	}
	m.wiz.run.steps[1].Done, m.wiz.run.steps[1].Total = 1, 1
	if page := ansi.Strip(strings.Join(m.packingPage(56), "\n")); strings.Contains(page, "Google Play") {
		t.Errorf("still asked once done:\n%s", page)
	}
}

// TestNamesKeepTheirLetters holds the start of a sentence: a word gets its
// capital, a name does not, be it a file's, a package's, a device's, a
// setting's key or a command's.
func TestNamesKeepTheirLetters(t *testing.T) {
	for say, want := range map[string]string{
		"the device is locked":                        "The device is locked.",
		"x86-only.apk has no 32-bit ARM code":         "x86-only.apk has no 32-bit ARM code.",
		"com.example.game is not installed on X1":     "com.example.game is not installed on X1.",
		"framerate is set, but a property is over it": "framerate is set, but a property is over it.",
		"emulator-5554 is offline: plug it in again":  "emulator-5554 is offline: plug it in again.",
		"adb was not found":                           "adb was not found.",
		"my game.apk is empty":                        "my game.apk is empty.",
		"my phone is empty":                           "My phone is empty.",
	} {
		if got := sentence(errors.New(say), "my game.apk"); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	// On the screens: the file is called one thing in its box.
	s := newTestService()
	s.Fail["Inspect"] = "marble-run.apk is cut short or damaged: download it again"
	if page := ansi.Strip(press(start(s, 80, 24), "p", "enter").render()); !strings.Contains(page, "marble-run.apk is cut short") {
		t.Errorf("the box gives the file another name:\n%s", page)
	}
}

// TestALongPathKeepsWholeNames holds a path longer than its room: it is cut
// between names, its start and its end kept, and only a name that is too
// long by itself is cut within.
func TestALongPathKeepsWholeNames(t *testing.T) {
	long := "~/projects/phones/tools/settings/arm32on64/signing-key.pem"
	for _, c := range []struct {
		path string
		w    int
		want string
	}{
		{long, 60, long},
		{long, 50, "~/projects/…/settings/arm32on64/signing-key.pem"},
		{long, 40, "~/projects/…/arm32on64/signing-key.pem"},
		{long, 30, "~/…/arm32on64/signing-key.pem"},
		{long, 24, "~/…/signing-key.pem"},
		{long, 14, "…/sig…-key.pem"},
		{"/srv/apps/one/two/game.apk", 20, "/srv/…/two/game.apk"},
		{`C:\Users\someone\Downloads\games\app.apk`, 30, `C:\Users\…\games\app.apk`},
		{"~/내려받은 파일/게임 모음/퍼즐.apk", 24, "~/…/게임 모음/퍼즐.apk"},
	} {
		got := middle(c.path, c.w)
		if strings.TrimRight(got, " ") != c.want || lipgloss.Width(got) != c.w {
			t.Errorf("%d cells: %q, want %q", c.w, got, c.want)
		}
	}
}

// TestDevicesOfOneNameAreToldApart holds devices that have one name: every
// place that names one says which it is, by how it is connected when that
// is enough, else by its serial.
func TestDevicesOfOneNameAreToldApart(t *testing.T) {
	const name = "Example Phone X9"
	for _, c := range []struct {
		serials []string
		want    []string
	}{
		{[]string{"R5CX10ABCDE"}, []string{name}},
		{[]string{"R5CX10ABCDE", "R5CX10ABCFG"}, []string{name + " · R5CX10ABCDE", name + " · R5CX10ABCFG"}},
		{[]string{"R5CX10ABCDE", "192.0.2.10:41235"}, []string{name + " · USB", name + " · Wi-Fi"}},
		{[]string{"R5CX10ABCDE", "adb-R5CX10ABCDE-a1B2c3._adb-tls-connect._tcp"}, []string{name + " · USB", name + " · Wi-Fi"}},
		{[]string{"192.0.2.10:41235", "192.0.2.11:41235"}, []string{name + " · 192.0.2.10", name + " · 192.0.2.11"}},
		{[]string{"192.0.2.10:5555", "192.0.2.10:5556"}, []string{name + " · 192.0.2.10:5555", name + " · 192.0.2.10:5556"}},
		{[]string{"emulator-5554", "emulator-5556"}, []string{name + " · emulator-5554", name + " · emulator-5556"}},
		{[]string{"0123456789ABCDEF0123456789", "0123456789ABCDEF0123456777"}, []string{name + " · 0123…23456789", name + " · 0123…23456777"}},
		{[]string{"A23456789ABCDEF0123456789", "A23477789ABCDEF0123456789"},
			[]string{name + " · A23456789ABCDEF0123456789", name + " · A23477789ABCDEF0123456789"}},
	} {
		m := model{}
		for _, s := range c.serials {
			m.devices = append(m.devices, phone(s, name, "17", 37, "arm64-v8a"))
		}
		for i, d := range m.devices {
			if got := m.nameOf(d); got != c.want[i] {
				t.Errorf("%s is %q, want %q", d.Serial, got, c.want[i])
			}
		}
	}

	// On the screens, at every size: the table, the wizard's page and the
	// last page, which says where the app went.
	for _, sz := range measureSizes {
		s := newTestService()
		s.devices = bothWays
		m := start(s, sz[0], sz[1])
		for step, page := range map[string]string{
			"home": ansi.Strip(m.render()), "the device page": ansi.Strip(press(m, "p", "enter", "enter").render()),
		} {
			if !strings.Contains(page, "· USB") || !strings.Contains(page, "· Wi-Fi") {
				t.Errorf("%dx%d: %s does not tell one way from the other:\n%s", sz[0], sz[1], step, page)
			}
		}
		end := ansi.Strip(press(m, strings.Fields("p enter enter down enter p")...).render())
		if !strings.Contains(end, "Installed on Example Phone X9 Ultra · Wi-Fi") {
			t.Errorf("%dx%d: the last page does not say which:\n%s", sz[0], sz[1], end)
		}
	}
}

// TestWhereTheAppGoesDecidesHow holds the wizard to the device chosen: one
// that runs 32-bit code itself gets the original and is asked no settings,
// one the app cannot go to cannot be chosen, and its row says why.
func TestWhereTheAppGoesDecidesHow(t *testing.T) {
	arm32 := []string{"arm64-v8a", "armeabi-v7a", "armeabi"}
	// A name that starts with OBB stands for an app with an expansion file.
	for _, c := range []struct {
		dev  core.Device
		says string
		pack string // how the app got there: "as it is", "packed", or "" for not at all
		abi  string
		path string // the steps between the device's and the end
	}{
		{phone("NEEDS", "Phone", "17", 37, "arm64-v8a"), "needs arm32on64", "packed", "arm64-v8a", "Settings"},
		{phone("NATIVE", "Phone", "12", 31, arm32...), "runs natively: installs the original", "as it is", "", ""},
		{phone("ONLY32", "Phone", "9", 28, "armeabi-v7a", "armeabi"), "runs natively: installs the original", "as it is", "", ""},
		// Android refuses the original for the old Android it was made for.
		{phone("NEWER", "Phone", "15", 35, arm32...), "runs natively: packed for Android 15", "packed", "arm64-v8a", ""},
		{phone("NEW32", "Phone", "15", 35, "armeabi-v7a", "armeabi"), "runs natively: packed for Android 15", "packed", "arm64-v8a", ""},
		// The packed app is there, under this computer's key.
		{phone("R5CX10ABCDE", "Phone", "12", 31, arm32...), "runs natively: updates the packed app", "packed", "arm64-v8a", ""},
		// From Android 11 on only a packed app takes its expansion files in.
		{phone("OBB12", "Phone", "12", 31, arm32...), "runs natively: packed for its expansion files", "packed", "arm64-v8a", ""},
		{phone("OBB11", "Phone", "11", 30, arm32...), "runs natively: packed for its expansion files", "packed", "arm64-v8a", ""},
		{phone("OBB10", "Phone", "10", 29, arm32...), "runs natively: installs the original", "as it is", "", ""},
		{phone("emulator-5556", "Emulator", "13", 33, append([]string{"x86_64"}, arm32...)...), "x86_64 test build", "packed", "x86_64", "Settings"},
		// Too old, and without any code the app has.
		{phone("OLD", "Tab", "4.0", 14, "armeabi-v7a", "armeabi"), "needs Android 4.0.3", "", "", ""},
		{phone("X86", "Box", "9", 28, "x86"), "runs no armeabi-v7a code", "", "", ""},
	} {
		s := newTestService()
		s.devices = []core.Device{c.dev}
		if strings.HasPrefix(c.dev.Serial, "OBB") {
			s.file = withObb
		}
		m := press(start(s, 100, 30), "p", "enter", "enter")
		page := ansi.Strip(m.render())
		if !strings.Contains(page, c.says) {
			t.Errorf("%s: the row does not say %q:\n%s", c.dev.Serial, c.says, page)
		}
		if c.pack == "" {
			// Not chosen, by itself or by the arrows or a click.
			for _, k := range []string{"", "up", "down"} {
				if k != "" {
					m = press(m, k)
				}
				if m.wiz.to.dev.Serial != "" {
					t.Errorf("%s is chosen after %q", c.dev.Serial, k)
				}
			}
			continue
		}
		if c.path != "" {
			m = press(m, "enter", "p")
		} else if strings.Contains(strings.Join(wizardSteps(m), " "), "Settings") {
			t.Errorf("%s: the steps still have the settings", c.dev.Serial)
		} else {
			m = press(m, "enter")
		}
		if m.wiz.step != wDone || m.wiz.runErr != nil || s.installedOn != c.dev.Serial {
			t.Fatalf("%s: not installed: step %d, %v", c.dev.Serial, m.wiz.step, m.wiz.runErr)
		}
		if got := map[bool]string{true: "as it is", false: "packed"}[s.packed.AsIs]; got != c.pack || s.packed.HostABI != c.abi {
			t.Errorf("%s: went %s for %q, want %s for %q", c.dev.Serial, got, s.packed.HostABI, c.pack, c.abi)
		}
		end := ansi.Strip(m.render())
		if says := strings.Contains(end, "The original app, unchanged"); says != (c.pack == "as it is") {
			t.Errorf("%s: the last page does not say what happened:\n%s", c.dev.Serial, end)
		}
	}
	// A choice made is kept while another file is looked at, unless that
	// one cannot go there.
	s := newTestService()
	s.devices = mixed
	if m := press(start(s, 80, 24), "p", "enter", "enter", "down"); m.wiz.to.dev.Serial != mixed[1].Serial {
		t.Errorf("the second device is not chosen: %q", m.wiz.to.dev.Serial)
	} else if m = press(m, "down"); !m.wiz.to.file {
		t.Errorf("the arrows stop at a device the app cannot go to: %q", m.wiz.to.dev.Serial)
	}
}

// wizardSteps are the names of the steps the wizard shows.
func wizardSteps(m model) []string {
	var out []string
	for _, s := range m.route() {
		out = append(out, m.stepName(s))
	}
	return out
}

// TestNothingMovesWhileItWaitsForThePerson holds an install that the device
// asks the person about: the page says whose turn it is, in the colour for
// what needs them, and the bar, the spinner and the logo rest until the
// answer, and move again after it.
func TestNothingMovesWhileItWaitsForThePerson(t *testing.T) {
	s := newTestService()
	s.asks = "the phone asks about the app: choose Install"
	m := press(start(s, 80, 24), strings.Fields(toPacked)...)
	// As in the program, where time passes.
	m.still = false
	page := m.render()
	if say := bold(m.th.cat[catWarn]).Render(waitsForYou); !strings.Contains(page, say) {
		t.Errorf("the page does not say whose turn it is:\n%s", ansi.Strip(page))
	}
	if !strings.Contains(ansi.Strip(page), "The phone asks about the app: choose Install.") {
		t.Errorf("the page does not say what to do:\n%s", ansi.Strip(page))
	}
	if m.busy() {
		t.Error("the program is busy while it waits")
	}
	if m.spin++; m.render() != page {
		t.Errorf("something moves:\n%s", ansi.Strip(m.render()))
	}
	// Answered: the next the service says sets it going again.
	next, _ := m.Update(progressMsg{run: m.wiz.run, steps: []core.Step{{Name: "Installing"}}})
	if m = next.(model); !m.busy() || !m.ticking || strings.Contains(ansi.Strip(m.render()), waitsForYou) {
		t.Errorf("it still waits after the answer:\n%s", ansi.Strip(m.render()))
	}

	// The same words where a device waits to be allowed.
	s = newTestService()
	s.devices = waiting
	m = start(s, 80, 24)
	for _, page := range []model{m, press(m, "p", "enter", "enter")} {
		if out := ansi.Strip(page.render()); !strings.Contains(out, waitsForYou) {
			t.Errorf("the page does not say that the phone waits:\n%s", out)
		}
	}
}

// TestKeepingTheKeyStaysOnThePage holds the copy of a key kept from the
// last page: the person is still there, with that line ticked and the app
// to start chosen, also when they close the box or the export fails.
func TestKeepingTheKeyStaysOnThePage(t *testing.T) {
	s := newTestService()
	s.noKey = true
	done := press(start(s, 80, 24), strings.Fields(toPacked)...)
	box := press(done, "down", "enter")
	if box.dlg == nil || box.screen != scrWizard {
		t.Fatal("the box is not over the last page")
	}
	if m := press(box, "esc"); m.screen != scrWizard || m.wiz.step != wDone || m.wiz.action != 1 {
		t.Errorf("closing the box leaves the page: screen %d, action %d", m.screen, m.wiz.action)
	}
	copyTo := filepath.Join(t.TempDir(), "key-copy.json")
	fill := []string{"ctrl+u", "type:" + copyTo, "tab", "type:password1", "tab", "type:password1", "enter"}
	m := press(box, fill...)
	page := ansi.Strip(m.render())
	if m.screen != scrWizard || m.wiz.action != 0 || !strings.Contains(page, "✓ Keep a copy of the key") || !strings.Contains(page, "key-copy.json") {
		t.Errorf("the line is not ticked, or the next is not chosen:\n%s", page)
	}
	s.Fail["ExportKey"] = "the disk is full"
	m = press(box, fill...)
	if m.dlg == nil || m.wiz.kept != "" {
		t.Error("a copy that was not written is ticked")
	}
	if m = press(m, "enter"); m.screen != scrWizard || m.wiz.step != wDone {
		t.Error("the page is gone after the export failed")
	}
}

// TestTheStatusLineStandsApart holds what the last key did to its own row
// on every screen that says it: a blank row over it and one under it, over
// the keys, also where the list over it fills the screen.
func TestTheStatusLineStandsApart(t *testing.T) {
	for _, sz := range measureSizes {
		for name, m := range map[string]model{
			"home":          press(start(newTestService(), sz[0], sz[1]), "tab", "s"),
			"an app's page": press(start(newTestService(), sz[0], sz[1]), "tab", "enter", "s"),
			"the last page": press(start(newTestService(), sz[0], sz[1]), strings.Fields(toPacked+" enter")...),
			"a full home": func() model {
				m := start(manyRows(40, 40), sz[0], sz[1])
				m.toast = &toast{cat: catNative, text: "Started one of many"}
				return m
			}(),
		} {
			rows := strings.Split(ansi.Strip(m.render()), "\n")
			at := slices.IndexFunc(rows, func(r string) bool { return strings.Contains(r, "✓ Started") })
			if at != sz[1]-3 && !(m.screen == scrWizard && m.wizardWide() && at == sz[1]-4) {
				t.Errorf("%s at %dx%d: the status line is on row %d:\n%s", name, sz[0], sz[1], at, strings.Join(rows, "\n"))
				continue
			}
			for _, y := range []int{at - 1, at + 1, sz[1] - 2} {
				if strings.Trim(rows[y], " │▪") != "" {
					t.Errorf("%s at %dx%d: row %d beside the status line is not blank:\n%s", name, sz[0], sz[1], y, strings.Join(rows, "\n"))
				}
			}
		}
	}
}

// TestWhereAValueComesFromReadsAsWords holds the pages to say where a
// setting's value comes from only when it is not the default, in words that
// need no explaining, and not in the tiles.
func TestWhereAValueComesFromReadsAsWords(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {120, 40}} {
		s := newTestService()
		// Field Notes was packed with exact CPU accuracy; Pixel Farm runs at
		// 60 fps set on the device, its HUD on by a property.
		field, pixel := press(start(s, sz[0], sz[1]), "tab", "enter"), press(start(s, sz[0], sz[1]), "tab", "down", "down", "enter")
		// The accuracy shares a tile: its choices, behind the tile's list, say where its value comes from.
		hud, exact := moveTo(pixel, core.KeyHUD), press(moveTo(field, core.KeyAccuracy), "enter", "enter")
		for _, c := range []struct {
			what string
			m    model
			want string
		}{
			{"a default", field, ""},
			{"a packed value", exact, "Exact, from packing"},
			{"a value set on the device", pixel, "60 fps, set on this phone"},
			{"a property's value", hud, "On, from a system property, until the device restarts or"},
		} {
			page := ansi.Strip(c.m.render())
			if c.want != "" && !strings.Contains(strings.Join(strings.Fields(page), " "), c.want) {
				t.Errorf("%s at %dx%d: no %q:\n%s", c.what, sz[0], sz[1], c.want, page)
			}
			for _, word := range []string{"• packed", "• applied", "• property"} {
				if strings.Contains(page, word) {
					t.Errorf("%s at %dx%d: a tile says %q:\n%s", c.what, sz[0], sz[1], word, page)
				}
			}
			if c.want == "" && (strings.Contains(page, "from packing") || strings.Contains(page, "set on this phone")) {
				t.Errorf("%s at %dx%d: the page says where the default comes from:\n%s", c.what, sz[0], sz[1], page)
			}
		}
	}
	// On the home screen the changed settings come first.
	m := press(start(newTestService(), 120, 40), "tab", "down", "down")
	page := ansi.Strip(m.render())
	at := func(s string) int { return strings.Index(page, s) }
	if at("60 fps • set on this phone") < 0 || at("On • from a system property") < 0 || at("Performance HUD") > at("Frame pacing") {
		t.Errorf("the changed settings are not first, with where they come from:\n%s", page)
	}
}

// moveTo moves an app's page to a setting's tile.
func moveTo(m model, key string) model {
	for i, c := range tilesFor(appSettings(m.ap.app)) {
		// The setting's own tile, or the one it shares with others.
		if c.key == key || slices.ContainsFunc(c.parts, func(p setting) bool { return p.key == key }) {
			m.ap.tile = i
		}
	}
	return m
}

// TestEnterIsTheWayThroughTheWizard holds ⏎ to go forward from the file to
// the installed app without any other key, and the settings page to open
// with its button chosen, which the arrows reach the settings from and
// come back to.
func TestEnterIsTheWayThroughTheWizard(t *testing.T) {
	for _, sz := range measureSizes {
		s := newTestService()
		m := press(start(s, sz[0], sz[1]), "p", "enter", "enter", "enter")
		list := m.packTiles()
		if m.wiz.step != wSettings || m.wiz.tile != len(list) {
			t.Fatalf("%dx%d: step %d, on %d of %d", sz[0], sz[1], m.wiz.step, m.wiz.tile, len(list))
		}
		if done := press(m, "enter"); done.wiz.step != wDone || done.wiz.runErr != nil {
			t.Errorf("%dx%d: ⏎ on the button leads to step %d, %v", sz[0], sz[1], done.wiz.step, done.wiz.runErr)
		}
		// Every setting is reached with the arrows, and says what it does.
		seen := map[int]bool{}
		for at := press(m, "left"); !seen[at.wiz.tile]; at = press(at, "left") {
			seen[at.wiz.tile] = true
			page := strings.Join(strings.Fields(ansi.Strip(at.render())), " ")
			if !strings.Contains(page, list[at.wiz.tile].about) {
				t.Errorf("%dx%d: the page does not say what %s does:\n%s", sz[0], sz[1], list[at.wiz.tile].name, ansi.Strip(at.render()))
			}
		}
		if len(seen) != len(list) {
			t.Errorf("%dx%d: the arrows reach %d of %d settings", sz[0], sz[1], len(seen), len(list))
		}
		if up := press(m, "up"); up.wiz.tile == len(list) || press(up, "down").wiz.tile != len(list) {
			t.Errorf("%dx%d: up and down do not lead from the button and back", sz[0], sz[1])
		}
		// ⏎ on a setting opens it.
		if sh := press(m, "up", "enter"); sh.wiz.sheet == nil {
			t.Errorf("%dx%d: ⏎ does not open a setting", sz[0], sz[1])
		}
		// Nothing is lost at the page's foot, and the button stays in place.
		row := func(m model) int {
			rows := strings.Split(ansi.Strip(m.render()), "\n")
			at := -1
			for i, r := range rows[:len(rows)-1] {
				if strings.Contains(r, "Pack and install") {
					at = i
				}
			}
			return at
		}
		if at := row(m); at < 0 || at != row(press(m, "up")) || at != row(press(m, strings.Fields(toFirst)...)) {
			t.Errorf("%dx%d: the button moves or is not there:\n%s", sz[0], sz[1], ansi.Strip(m.render()))
		}
	}
}

// TestTheAppPageSaysWhatTheCommandSays holds the app page to the verdict of
// the service, word for word, whatever the app is.
func TestTheAppPageSaysWhatTheCommandSays(t *testing.T) {
	for _, file := range []func(*core.ApkInfo){
		func(*core.ApkInfo) {},
		func(i *core.ApkInfo) { i.Has64 = true },
		func(i *core.ApkInfo) { i.Packed = true },
		func(i *core.ApkInfo) { i.ABIs = nil },
		func(i *core.ApkInfo) { i.ABIs, i.Partial = nil, true },
		x86Only,
	} {
		s := newTestService()
		s.file = file
		info, _ := s.Inspect(context.Background(), "/home/user/Downloads/marble-run.apk")
		_, why := info.Verdict()
		page := ansi.Strip(press(start(s, 160, 40), "p", "enter").render())
		if !strings.Contains(page, capital(why)) {
			t.Errorf("the page does not say %q:\n%s", capital(why), page)
		}
	}
}

// TestAnAppThatCannotBePackedEndsThere holds an app without ARM code, and
// one the packer refuses, on their page: it says why, promises nothing, and
// ⏎ leads to another file, not through the pages to a failure.
func TestAnAppThatCannotBePackedEndsThere(t *testing.T) {
	for what, c := range map[string]struct {
		setup func(*testService)
		says  string
	}{
		"x86 code only":   {func(s *testService) { s.file = x86Only }, "It has no ARM code (only x86)"},
		"the packer's no": {func(s *testService) { s.Fail["Plan"] = "the app has a library under a name the runtime uses" }, "library under a name the runtime uses"},
	} {
		s := newTestService()
		c.setup(s)
		m := press(start(s, 80, 24), "p", "enter")
		page := strings.Join(strings.Fields(ansi.Strip(m.render())), " ")
		if !strings.Contains(page, c.says) || !strings.Contains(page, "Choose another file") || strings.Contains(page, "Next") ||
			!strings.Contains(page, "Pack an app") || strings.Contains(page, "What packing changes") {
			t.Errorf("%s: the page says\n%s", what, ansi.Strip(m.render()))
		}
		if m = press(m, "enter"); m.wiz.step != wFile || m.screen != scrWizard {
			t.Errorf("%s: ⏎ went to step %d", what, m.wiz.step)
		}
		// Another file goes its way.
		s.file = nil
		delete(s.Fail, "Plan")
		if m = press(m, "down", "enter", "enter"); m.wiz.step != wDevice {
			t.Errorf("%s: the next file went to step %d", what, m.wiz.step)
		}
	}
}

// TestFilesLeftBehindAreNoChange holds the last page for a bundle with files
// that are not carried: they stand with the files, without a tick.
func TestFilesLeftBehindAreNoChange(t *testing.T) {
	for _, keys := range []string{"p down enter enter enter enter", "p down down enter enter enter"} {
		s := newTestService()
		s.file = leavesFiles
		page := ansi.Strip(press(start(s, 120, 40), strings.Fields(keys)...).render())
		if strings.Contains(page, "✓ Not carried") || !strings.Contains(page, "Not carried: Android/data/") || strings.Count(page, "Not carried") != 1 {
			t.Errorf("%s:\n%s", keys, page)
		}
	}
}

// TestASettingOverAPropertyIsApplied holds Apply for a value that a system
// property went over: it is applied, a box says so and which property went,
// and no change is left to apply or to ask about on the way out.
func TestASettingOverAPropertyIsApplied(t *testing.T) {
	s := newTestService()
	// Pixel Farm, its performance HUD, which a property turned on, off.
	m := press(start(s, 80, 24), strings.Fields("tab down down enter right right right right enter down enter a")...)
	page := strings.Join(strings.Fields(ansi.Strip(m.render())), " ")
	for _, w := range []string{"✓ Applied 1 setting to Pixel Farm", "From the app's next start.", "debug.arm32on64.hud=on", "in every packed app"} {
		if !strings.Contains(page, w) {
			t.Errorf("the box does not say %q:\n%s", w, ansi.Strip(m.render()))
		}
	}
	m = press(m, "enter")
	if page = ansi.Strip(m.render()); strings.Contains(page, "to apply") || strings.Contains(page, "system property") || m.ap.app.Settings[core.KeyHUD] == "on" {
		t.Errorf("the page after the box, HUD %q:\n%s", m.ap.app.Settings[core.KeyHUD], page)
	}
	if m = press(m, "esc"); m.screen != scrHome || m.dlg != nil {
		t.Errorf("leaving asks about a change: %+v", m.dlg)
	}
}

// TestNamesAreTheSameEverywhere holds the words for one thing to one: what
// packed an app as `arm32on64 list` heads it, and in a setting's sheet the
// key that `arm32on64 set` takes.
func TestNamesAreTheSameEverywhere(t *testing.T) {
	for _, w := range []int{60, 80, 120} {
		m := press(start(newTestService(), w, 30), "tab")
		page := ansi.Strip(m.render())
		if !strings.Contains(page, "PACKED BY") || strings.Contains(page, "RUNTIME") || strings.Contains(page, "Packed with") {
			t.Errorf("%d cells: what packed the apps:\n%s", w, page)
		}
		m = press(m, "enter")
		for i, tile := range tilesFor(appSettings(m.ap.app)) {
			for k, c := range tile.each() {
				keys := strings.Repeat("right ", i) + "enter"
				if tile.parts != nil {
					keys += strings.Repeat(" down", k) + " enter"
				}
				if sheet := ansi.Strip(press(start(newTestService(), w, 30), strings.Fields("tab enter "+keys)...).render()); !strings.Contains(sheet, c.name+"  "+c.key) {
					t.Errorf("%d cells: the sheet of %s does not name its key:\n%s", w, c.name, sheet)
				}
			}
		}
	}
}

// TestThePictureTileLeadsToItsSettings holds the tile that the picture's
// settings share: ⏎ lists them, ⏎ on one opens its choices, setting one leads
// back to the list, and the tile says what is not the default. The wizard
// packs the app with them, and an installed app gets only those changed.
func TestThePictureTileLeadsToItsSettings(t *testing.T) {
	for _, sz := range measureSizes {
		s := newTestService()
		m := press(start(s, sz[0], sz[1]), strings.Fields("tab enter right right enter")...)
		page := ansi.Strip(m.render())
		for _, c := range catalogue {
			if c.group == groupPicture && !strings.Contains(page, c.name) {
				t.Errorf("%dx%d: %s is not in the list:\n%s", sz[0], sz[1], c.name, page)
			}
		}
		// The render scale to 50 %, and back in the list SMAA.
		m = press(m, strings.Fields("enter up up up up enter down down down enter down down enter")...)
		if m.ap.sheet == nil || m.ap.sheet.set.parts == nil || m.ap.sheet.cur != 3 {
			t.Fatalf("%dx%d: setting one does not lead back to the list: %+v", sz[0], sz[1], m.ap.sheet)
		}
		if page = ansi.Strip(m.render()); !strings.Contains(page, "50 % •") || !strings.Contains(page, "SMAA •") {
			t.Errorf("%dx%d: the list does not show what was set:\n%s", sz[0], sz[1], page)
		}
		// Out of one's choices with nothing set, then out of the list.
		if m = press(m, "enter", "down", "esc"); m.ap.sheet == nil || m.ap.sheet.over != nil {
			t.Errorf("%dx%d: esc in the choices does not lead back to the list", sz[0], sz[1])
		}
		if m = press(m, "esc"); m.ap.sheet != nil || !strings.Contains(ansi.Strip(m.render()), "50 %, SMAA") {
			t.Errorf("%dx%d: the tile does not say what was set:\n%s", sz[0], sz[1], ansi.Strip(m.render()))
		}
		press(m, "a")
		apps, _ := s.List(context.Background(), "R5CX10ABCDE")
		for _, a := range apps {
			if a.Package == "com.example.fieldnotes" && (a.Settings[core.KeyScale] != "50" || a.Settings[core.KeyAntialias] != "smaa" || a.Settings[core.KeyUpscale] != "") {
				t.Errorf("%dx%d: settings on the device: %v", sz[0], sz[1], a.Settings)
			}
		}
	}
	// What the wizard packs with: each of them, though one tile shows them.
	m := press(start(newTestService(), 80, 24), strings.Fields(toSettings)...)
	m.wiz.settings[core.KeySaturation] = "150"
	if got := m.packOptions().Settings; got[core.KeySaturation] != "150" || got[core.KeyScale] != "100" || got[""] != "" {
		t.Errorf("packed with %v", got)
	}
}

// TestTheCodeCacheIsBehindTheCPUTile holds the code cache in the list of
// the tile it shares with the CPU accuracy: the tile says the accuracy and,
// when it is off, the cache, and Apply sends it alone.
func TestTheCodeCacheIsBehindTheCPUTile(t *testing.T) {
	for _, sz := range measureSizes {
		s := newTestService()
		// Field Notes, its CPU tile, the second of its list, Off.
		m := press(start(s, sz[0], sz[1]), strings.Fields("tab enter right right right enter")...)
		if page := ansi.Strip(m.render()); !strings.Contains(page, "CPU accuracy") || !strings.Contains(page, "Code cache") {
			t.Fatalf("%dx%d: the list does not have both:\n%s", sz[0], sz[1], page)
		}
		m = press(m, "down", "enter", "down", "enter", "esc")
		if page := ansi.Strip(m.render()); !strings.Contains(page, "Exact, no cache") {
			t.Errorf("%dx%d: the tile does not say both:\n%s", sz[0], sz[1], page)
		}
		press(m, "a")
		apps, _ := s.List(context.Background(), "R5CX10ABCDE")
		for _, a := range apps {
			if a.Package == "com.example.fieldnotes" && (a.Settings[core.KeyCodeCache] != "off" || a.Settings[core.KeyAccuracy] != "exact") {
				t.Errorf("%dx%d: settings on the device: %v", sz[0], sz[1], a.Settings)
			}
		}
	}
}

// TestThePacingTileSaysBothOfItsSettings holds the tile that frame pacing
// and latency share to what each is at: pacing always, latency where it is
// not the default and there is pacing for it to work with.
func TestThePacingTileSaysBothOfItsSettings(t *testing.T) {
	for _, sz := range measureSizes {
		m := press(start(newTestService(), sz[0], sz[1]), strings.Fields("tab enter right")...)
		if c := tilesFor(appSettings(m.ap.app))[1]; c.words(m.ap.settings) != "On" {
			t.Errorf("the tile at its defaults says %q", c.words(m.ap.settings))
		}
		m = press(m, strings.Fields("enter down enter down enter esc")...)
		if page := ansi.Strip(m.render()); !strings.Contains(page, "On, low latency") {
			t.Errorf("%dx%d: the tile does not say that latency is low:\n%s", sz[0], sz[1], page)
		}
		m = press(m, strings.Fields("enter enter down enter esc")...)
		if page := ansi.Strip(m.render()); !strings.Contains(page, "Off") || strings.Contains(page, "low latency") {
			t.Errorf("%dx%d: the tile does not say that pacing is off:\n%s", sz[0], sz[1], page)
		}
	}
}

// TestASheetShowsTheAppsOwnValue holds that a value the screen does not offer,
// as the command line sets, is among the choices of its sheet, in its place and
// chosen: ⏎ there changes nothing.
func TestASheetShowsTheAppsOwnValue(t *testing.T) {
	for _, c := range []struct{ key, value, words, before, after string }{
		{core.KeyFrameRate, "75", "75 fps", "60 fps", "90 fps"},
		{core.KeyFrameRate, "200", "200 fps", "120 fps", "As the app sets"},
		{core.KeyScale, "60", "60 %", "50 %", "67 %"},
		{core.KeyBrightness, "51", "51 %", "50 %", "75 %"},
		{core.KeyContrast, "149", "149 %", "125 %", "150 %"},
		{core.KeyPacing, "odd", "odd", "Off", ""},
	} {
		set := catalogue[slices.IndexFunc(catalogue, func(s setting) bool { return s.key == c.key })]
		offered := len(set.choices)
		sh := sheetFor(set, core.Settings{c.key: c.value})
		at := sh.set.choices
		if at[sh.cur] != (choice{c.value, c.words}) || at[sh.cur-1].words != c.before || len(at) != offered+1 {
			t.Errorf("%s=%s: on %v of %v", c.key, c.value, at[sh.cur], at)
		}
		if c.after != "" && at[sh.cur+1].words != c.after {
			t.Errorf("%s=%s: %v comes after it", c.key, c.value, at[sh.cur+1])
		}
		if len(set.choices) != offered {
			t.Errorf("%s: the choices of every app grew", c.key)
		}
	}
	// One that is offered, or means what an offered one does, stays as it is.
	if sh := sheetFor(catalogue[0], core.Settings{core.KeyFrameRate: "off"}); len(sh.set.choices) != len(catalogue[0].choices) || sh.set.choices[sh.cur].value != "0" {
		t.Errorf("off: on %v", sh.set.choices[sh.cur])
	}
}

// TestADefaultGoesOverThePackedValue sets an app that was packed with
// another value back to the default: the device has the default after that,
// not the packed value again.
func TestADefaultGoesOverThePackedValue(t *testing.T) {
	s := newTestService()
	// Field Notes was packed with exact CPU accuracy: to Fast, then apply. It is the first of the CPU tile's list.
	m := press(start(s, 120, 40), strings.Fields("tab enter right right right enter enter")...)
	if page := ansi.Strip(m.render()); !strings.Contains(page, "● Exact") {
		t.Fatalf("the CPU accuracy's values are not open:\n%s", page)
	}
	m = press(m, "up", "enter", "esc", "a")
	apps, _ := s.List(context.Background(), "R5CX10ABCDE")
	for _, a := range apps {
		if a.Package == "com.example.fieldnotes" && (a.Settings[core.KeyAccuracy] != "fast" || a.Sources[core.KeyAccuracy] != core.SourceDevice) {
			t.Errorf("after Apply the device has %q from %q, want fast from %s", a.Settings[core.KeyAccuracy], a.Sources[core.KeyAccuracy], core.SourceDevice)
		}
	}
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Fast") || strings.Contains(page, "Exact") {
		t.Errorf("the page does not show the default after Apply:\n%s", page)
	}
}

// TestAnAppliedValueIsSetOnThePhoneAtOnce looks at the page between Apply
// and the next reading of the app: the value was set on the phone, whatever
// the one before came from.
func TestAnAppliedValueIsSetOnThePhoneAtOnce(t *testing.T) {
	m := press(start(newTestService(), 120, 40), strings.Fields("tab enter")...)
	// The frame rate as packed, as an app has it that was packed here.
	m.ap.app.Settings, m.ap.app.Sources = core.Settings{core.KeyFrameRate: "auto"}, map[string]string{core.KeyFrameRate: core.SourcePacked}
	m.ap.settings = core.Settings{core.KeyFrameRate: "30"}
	next, _ := m.Update(setMsg{from: m.ap, s: core.Settings{core.KeyFrameRate: "30"}})
	if page := ansi.Strip(next.(model).render()); !strings.Contains(page, "30 fps, set on this phone") {
		t.Errorf("the page does not say that the value was set on the phone:\n%s", page)
	}
}

// TestAHintStandsWhereTheTextWill holds a field's hint and what is typed to
// one left edge.
func TestAHintStandsWhereTheTextWill(t *testing.T) {
	f := field{label: "Password", hint: "8 characters or more"}
	empty := ansi.Strip(f.view(newTheme(true, false), 40, false)[1])
	f.paste("typed")
	full := ansi.Strip(f.view(newTheme(true, false), 40, false)[1])
	if at, want := strings.Index(empty, "8"), strings.Index(full, "typed"); at != want {
		t.Errorf("the hint starts in cell %d, the text in cell %d", at, want)
	}
}

// TestAFailedInstallIsSaidOnce holds the page of an install that failed: the
// heading says that it did, and the sentence under it only why.
func TestAFailedInstallIsSaidOnce(t *testing.T) {
	s := newTestService()
	s.Fail["Install"] = "install failed: the device is out of storage (INSTALL_FAILED_INSUFFICIENT_STORAGE)"
	page := ansi.Strip(press(start(s, 80, 24), strings.Fields("p down down enter enter enter enter")...).render())
	if !strings.Contains(page, "✗ Installing failed") || !strings.Contains(page, "  The device is out of storage (INSTALL") || strings.Contains(page, "Install failed") {
		t.Errorf("the page after an install that failed:\n%s", page)
	}
}

// TestUpdateGoesOnBesideEverythingElse holds that the interface stays in use
// while arm32on64 is updated, that the update starts once, and that what came
// of it waits for the box that is open.
func TestUpdateGoesOnBesideEverythingElse(t *testing.T) {
	s := newTestService()
	// Nothing newer: the key does nothing.
	if m := press(start(s, 80, 24), "u"); m.dlg != nil {
		t.Errorf("a box about nothing: %+v", m.dlg)
	}
	withRelease(s)
	m := press(start(s, 80, 24), "u")
	next, work := m.Update(snapshotKey("enter"))
	m = next.(model)
	if m.upd == nil || !m.busy() || !strings.Contains(ansi.Strip(m.render()), "Updating arm32on64 to 0.3.0") {
		t.Fatalf("not under way:\n%s", ansi.Strip(m.render()))
	}
	// Asked again, it is under way already.
	if m = press(m, "u"); m.dlg != nil {
		t.Error("asked to update twice at once")
	}
	// A question is open when it ends: it stays, and the word comes after it.
	m = press(m, "k", "i").settle(work)
	if m.upd != nil || m.dlg == nil || len(m.dlg.fields) == 0 {
		t.Fatalf("the update's end took the place of a form: %+v", m.dlg)
	}
	if m = press(m, "esc"); m.dlg == nil || m.dlg.title != "arm32on64 0.3.0 is in place" {
		t.Errorf("after the form: %+v", m.dlg)
	}
	// Nothing is offered any more.
	if m = press(m, "enter", "esc"); strings.Contains(ansi.Strip(m.render()), "is out") || m.dlg != nil {
		t.Errorf("still offered:\n%s", ansi.Strip(m.render()))
	}
}

// TestATileOfSeveralSaysWhereItsValueComesFrom holds that a tile that
// stands for several settings names where those that are not the default
// come from, whichever of them it is, and names nothing where they come
// from different places.
func TestATileOfSeveralSaysWhereItsValueComesFrom(t *testing.T) {
	tile := func(name string) setting {
		for _, c := range tilesFor(appSettings(core.InstalledApp{})) {
			if c.name == name {
				return c
			}
		}
		t.Fatalf("no tile %s", name)
		return setting{}
	}
	for _, c := range []struct {
		tile     string
		settings core.Settings
		sources  map[string]string
		want     string
	}{
		{groupCPU, core.Settings{"codecache": "off"}, map[string]string{"codecache": core.SourceDevice}, core.SourceDevice},
		{groupCPU, core.Settings{"accuracy": "exact"}, map[string]string{"accuracy": core.SourcePacked}, core.SourcePacked},
		{groupCPU, core.Settings{"accuracy": "exact", "codecache": "off"}, map[string]string{"accuracy": core.SourcePacked, "codecache": core.SourceDevice}, ""},
		{groupCPU, core.Settings{"accuracy": "exact", "codecache": "off"}, map[string]string{"accuracy": core.SourceDevice, "codecache": core.SourceDevice}, core.SourceDevice},
		{groupPacing, core.Settings{"latency": "low"}, map[string]string{"latency": core.SourceProperty}, core.SourceProperty},
		{groupPicture, core.Settings{"scale": "75", "sharpness": "50"}, map[string]string{"scale": core.SourcePacked, "sharpness": core.SourceDevice}, core.SourcePacked},
		{"Performance HUD", core.Settings{"hud": "on"}, map[string]string{"hud": core.SourcePacked}, core.SourcePacked},
	} {
		if got := tile(c.tile).source(core.InstalledApp{Settings: c.settings, Sources: c.sources}); got != c.want {
			t.Errorf("%s with %v from %v: %q, want %q", c.tile, c.settings, c.sources, got, c.want)
		}
	}
}

// TestOpenGLSettingsSayWhenTheAppIsGivenVulkan holds the words under the
// settings that work on OpenGL ES alone: there for an app that is given
// Vulkan, by vulkan on or as packing found it needs it at auto, and not for
// one that is not, nor under the others.
func TestOpenGLSettingsSayWhenTheAppIsGivenVulkan(t *testing.T) {
	for _, c := range []struct {
		settings core.Settings
		needs    string
		want     bool
	}{
		{core.Settings{}, "", false},
		{core.Settings{}, "libgame.so links libvulkan.so", true},
		{core.Settings{core.KeyVulkan: "on"}, "", true},
		{core.Settings{core.KeyVulkan: "off"}, "libgame.so links libvulkan.so", false},
	} {
		if got := vulkanGiven(c.settings, c.needs); got != c.want {
			t.Errorf("vulkanGiven(%v, %q) = %v", c.settings, c.needs, got)
		}
	}
	only := map[string]bool{}
	for _, tile := range tilesFor(shownSettings(false, "")) {
		only[tile.name] = tile.onlyOpenGL()
	}
	for name, want := range map[string]bool{"Frame rate": true, "Frame pacing": true, "Picture": true, "Performance HUD": true,
		"CPU accuracy": false, "Statistics": false, "Trace log": false, "Vulkan": false} {
		if only[name] != want {
			t.Errorf("%s works on OpenGL ES alone: %v, want %v", name, only[name], want)
		}
	}
	// On an app's page, the HUD's words with vulkan on; the settings' column is the part of each line before the rule.
	settingsColumn := func(m model) string {
		var words []string
		for _, l := range strings.Split(ansi.Strip(m.render()), "\n") {
			left, _, _ := strings.Cut(l, "│")
			words = append(words, strings.Fields(left)...)
		}
		return strings.Join(words, " ")
	}
	s := newTestService()
	m := press(start(s, 120, 40), "tab", "enter")
	m.ap.settings = core.Settings{core.KeyVulkan: "on"}
	m = moveTo(m, core.KeyHUD)
	if !strings.Contains(settingsColumn(m), openGLWords) {
		t.Errorf("the HUD's words do not say it works on OpenGL ES alone:\n%s", ansi.Strip(m.render()))
	}
	m = moveTo(m, core.KeyStats)
	if strings.Contains(settingsColumn(m), openGLWords) {
		t.Errorf("the statistics' words say it:\n%s", ansi.Strip(m.render()))
	}
}

// TestASettingItsRuntimeDoesNotReadAsksForARefresh holds the words under a
// setting the app's runtime does not read, vulkan in an app packed before
// 0.7.0: they say that a refresh gives it one that does. Not under the others,
// and not for an app whose runtime reads it.
func TestASettingItsRuntimeDoesNotReadAsksForARefresh(t *testing.T) {
	settingsColumn := func(m model) string {
		var words []string
		for _, l := range strings.Split(ansi.Strip(m.render()), "\n") {
			left, _, _ := strings.Cut(l, "│")
			words = append(words, strings.Fields(left)...)
		}
		return strings.Join(words, " ")
	}
	s := newTestService()
	m := press(start(s, 120, 40), "tab", "enter")
	m = moveTo(m, core.KeyVulkan)
	if strings.Contains(settingsColumn(m), unreadWords) {
		t.Errorf("the words for an app whose runtime reads it:\n%s", ansi.Strip(m.render()))
	}
	m.ap.app.Unread = []string{core.KeyVulkan}
	if !strings.Contains(settingsColumn(m), unreadWords) {
		t.Errorf("no refresh asked for under Vulkan:\n%s", ansi.Strip(m.render()))
	}
	m = moveTo(m, core.KeyHUD)
	if strings.Contains(settingsColumn(m), unreadWords) {
		t.Errorf("the refresh asked for under the HUD:\n%s", ansi.Strip(m.render()))
	}
}
