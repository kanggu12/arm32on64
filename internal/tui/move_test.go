package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kanggu12/arm32on64/internal/core"
)

// The made-up phones' serials: the one that needs arm32on64, and the older
// one.
const newSerial, oldSerial = "R5CX10ABCDE", "emulator-5554"

// asked fails unless the service was asked for exactly these.
func asked(t *testing.T, s *testService, want ...string) {
	t.Helper()
	if !slices.Equal(s.did, want) {
		t.Errorf("the service was asked for\n%s\nwant\n%s", strings.Join(s.did, "\n"), strings.Join(want, "\n"))
	}
}

// TestMoveKnowsTheOldPhone holds that three times ⏎ moves an app the way
// people mean it: from the phone that runs 32-bit apps to the one that does
// not, whichever of the two was selected.
func TestMoveKnowsTheOldPhone(t *testing.T) {
	for _, first := range []string{"", "down", "down up"} {
		s := newTestService()
		m := press(start(s, 100, 30), strings.Fields(first+" m enter enter enter")...)
		if m.wiz.step != wDone || m.wiz.runErr != nil {
			t.Errorf("%q: step %d, %v", first, m.wiz.step, m.wiz.runErr)
		}
		asked(t, s, "move com.example.lanternquest from "+oldSerial+" to "+newSerial+" replace=false")
	}
}

// TestAMovedAppIsSelected holds that the home screen then shows the app on
// the phone it went to, and that the old phone is no place it can go.
func TestAMovedAppIsSelected(t *testing.T) {
	s := newTestService()
	m := press(start(s, 100, 30), strings.Fields("m enter down enter")...)
	for _, to := range m.targets() {
		if to.dev.Serial == oldSerial {
			t.Error("the app can go to the phone it comes from")
		}
	}
	m = press(m, "enter", "esc")
	if got := m.selected(); m.screen != scrHome || got != (place{newSerial, "org.example.slopes"}) {
		t.Errorf("selected %+v on screen %d", got, m.screen)
	}
}

// TestDataThereIsReplacedOnlyWhenAskedFor holds that data the app has on the
// new phone goes only once the person has said so, for that one time.
func TestDataThereIsReplacedOnlyWhenAskedFor(t *testing.T) {
	first := "move com.example.lanternquest from " + oldSerial + " to " + newSerial + " replace=false"
	s := newTestService()
	lanternInstalled(s)
	m := press(start(s, 100, 30), strings.Fields("m enter enter enter")...)
	if m.dlg == nil || m.dlg.yes != "Replace" {
		t.Fatalf("no question:\n%s", ansi.Strip(m.render()))
	}
	if box := ansi.Strip(m.render()); !strings.Contains(box, "87 files") || !strings.Contains(box, "1.1 MB") {
		t.Errorf("the question does not say what is there:\n%s", box)
	}
	no := press(m, "esc")
	asked(t, s, first)
	if no.screen != scrWizard || no.wiz.step != wDevice || no.dlg != nil {
		t.Errorf("after no: step %d", no.wiz.step)
	}
	// Asked again for the next try, whatever was said before.
	no = press(no, "enter")
	if no.dlg == nil {
		t.Error("the second try did not ask")
	}
	yes := press(no, "enter")
	asked(t, s, first, first, strings.Replace(first, "false", "true", 1))
	if yes.wiz.step != wDone || yes.wiz.runErr != nil || yes.wiz.replace {
		t.Errorf("after yes: step %d, %v, replace %t", yes.wiz.step, yes.wiz.runErr, yes.wiz.replace)
	}
}

// TestAMoveToAnotherPublishersAppAsksFirst holds that an app moved over one on
// the new phone made from another publisher's app goes there only once the
// person says so, from the backup that was made: the old phone is not asked
// again.
func TestAMoveToAnotherPublishersAppAsksFirst(t *testing.T) {
	s := newTestService()
	s.otherPublisher = true
	m := press(start(s, 100, 30), strings.Fields("m enter enter enter")...)
	if m.dlg == nil || m.dlg.yes != "Install anyway" {
		t.Fatalf("no question:\n%s", ansi.Strip(m.render()))
	}
	yes := press(m, "enter")
	asked(t, s, "move com.example.lanternquest from "+oldSerial+" to "+newSerial+" replace=false",
		"restore com.example.lanternquest-2026-12-17.backup.zip on "+newSerial+" replace=false")
	if yes.wiz.step != wDone || yes.wiz.runErr != nil {
		t.Errorf("after yes: step %d, %v", yes.wiz.step, yes.wiz.runErr)
	}
}

// TestTryingAMoveAgainGoesOnFromItsBackup holds that the person is not asked
// again on the old phone when only the second half failed.
func TestTryingAMoveAgainGoesOnFromItsBackup(t *testing.T) {
	s := newTestService()
	s.Fail["Restore"] = "the device is out of storage"
	m := press(start(s, 100, 30), strings.Fields("m enter enter enter")...)
	file := "com.example.lanternquest-2026-12-17.backup.zip"
	page := ansi.Strip(m.render())
	if m.wiz.runErr == nil || m.wiz.left != file {
		t.Fatalf("%v, left %q", m.wiz.runErr, m.wiz.left)
	}
	if !strings.Contains(page, "The backup is kept") || !strings.Contains(page, file) || strings.Contains(page, "`arm32on64 restore") {
		t.Errorf("the page says:\n%s", page)
	}
	delete(s.Fail, "Restore")
	m = press(m, "enter")
	asked(t, s, "move com.example.lanternquest from "+oldSerial+" to "+newSerial+" replace=false", "restore "+file+" on "+newSerial+" replace=false")
	if m.wiz.runErr != nil {
		t.Error(m.wiz.runErr)
	}
	// The file stays, and the page says where, for the person to delete.
	if page := ansi.Strip(m.render()); !strings.Contains(page, file) {
		t.Errorf("the page does not name the backup:\n%s", page)
	}
	// Another app begins anew.
	m = press(m, "down", "enter", "down", "enter", "enter")
	if n := len(s.did); n != 3 || !strings.HasPrefix(s.did[2], "move org.example.slopes") {
		t.Errorf("then: %q", s.did)
	}
}

// TestBackingUpAlone holds that the last choice writes a file and touches no
// other phone: also the only one there is with one phone connected.
func TestBackingUpAlone(t *testing.T) {
	want := "backup com.example.lanternquest on " + oldSerial + " into /home/user/Downloads"
	s := newTestService()
	m := press(start(s, 100, 30), strings.Fields("m enter enter down enter")...)
	asked(t, s, want)
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Backed up") || !strings.Contains(page, "~/Downloads/com.example.lanternquest-2026-12-17.backup.zip") {
		t.Errorf("the page says:\n%s", page)
	}
	s = newTestService()
	s.devices = oldPhone
	press(start(s, 100, 30), strings.Fields("m enter enter enter")...)
	asked(t, s, want)
}

// TestThePhoneAnAppComesFromGoesAway holds that the app is then taken from
// no other phone by itself.
func TestThePhoneAnAppComesFromGoesAway(t *testing.T) {
	s := newTestService()
	m := press(start(s, 100, 30), strings.Fields("m enter enter")...)
	if m.wiz.step != wDevice {
		t.Fatalf("step %d", m.wiz.step)
	}
	s.devices = mixed[:1]
	m = press(m, "r")
	if m.wiz.step != wFrom || m.toast == nil || !strings.Contains(m.toast.text, "is not connected any more") {
		t.Errorf("step %d, %+v:\n%s", m.wiz.step, m.toast, ansi.Strip(m.render()))
	}
	asked(t, s)
}

// scanWaits is a service whose reading of a phone's apps goes on until it is
// stopped.
type scanWaits struct {
	*testService
	began, stopped chan struct{}
}

// Scan waits for its end.
func (s *scanWaits) Scan(ctx context.Context, serial string, progress func(core.Step)) ([]core.PhoneApp, error) {
	close(s.began)
	<-ctx.Done()
	close(s.stopped)
	return nil, ctx.Err()
}

// TestLeavingStopsTheReadingOfApps holds that a phone whose page was left is
// not read on.
func TestLeavingStopsTheReadingOfApps(t *testing.T) {
	for _, key := range []string{"backspace", "esc"} {
		s := &scanWaits{newTestService(), make(chan struct{}), make(chan struct{})}
		m := press(start(s, 100, 30), "m")
		// As in the program, where work runs beside the screen.
		m.still = false
		next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		<-s.began
		if m = next.(model); !m.finding() || !m.busy() {
			t.Error("the apps are not being read")
		}
		m = press(m, key)
		<-s.stopped
		if m.finding() {
			t.Errorf("%s: still reading", key)
		}
	}
}

// TestRefreshIsForOlderApps holds that f asks before it gives an app a new
// runtime, and says so where there is nothing newer.
func TestRefreshIsForOlderApps(t *testing.T) {
	s := newTestService()
	packedBefore(s)
	// The third app has this version's runtime.
	m := press(start(s, 100, 30), strings.Fields("tab down down f")...)
	if m.dlg != nil || m.toast == nil || !strings.Contains(m.toast.text, "has this version's runtime already") {
		t.Errorf("toast %+v", m.toast)
	}
	m = press(m, "up", "up", "f")
	if m.dlg == nil {
		t.Fatal("no question")
	}
	asked(t, s)
	if press(m, "esc").screen != scrHome {
		t.Error("esc left the home screen")
	}
	m = press(press(m, "f"), "enter")
	asked(t, s, "refresh com.example.fieldnotes on "+newSerial)
	if page := ansi.Strip(m.render()); !strings.Contains(page, "Its data and its settings stayed") {
		t.Errorf("the page says:\n%s", page)
	}
	// Back home, the app is selected and has nothing older about it.
	m = press(m, "esc")
	if page := ansi.Strip(m.render()); m.selected().pkg != "com.example.fieldnotes" || strings.Contains(page, olderWords) {
		t.Errorf("selected %+v:\n%s", m.selected(), page)
	}
}

// stopsAsItEnds is a service whose first refresh ends well at the moment when
// the person stops the work.
type stopsAsItEnds struct {
	*testService
	stop func()
}

// Refresh is one that ends, and the stop.
func (s stopsAsItEnds) Refresh(ctx context.Context, serial, pkg string, set core.Settings, progress func(core.Step)) (core.InstallResult, error) {
	res, err := s.testService.Refresh(ctx, serial, pkg, set, progress)
	s.stop()
	return res, err
}

// TestStoppedBetweenTwoApps holds that a stop that comes as one app's refresh
// ends well leaves the others to be done, and is not taken for all done.
func TestStoppedBetweenTwoApps(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	s, r := newTestService(), newRun(stop)
	r.serial = newSerial
	end := refreshAll(ctx, stopsAsItEnds{s, stop}, r,
		[]core.InstalledApp{{Package: "com.example.fieldnotes", Label: "Field Notes"}, {Package: "org.example.marblerun", Label: "Marble Run"}})
	if len(end.rest) != 1 || end.rest[0].Label != "Marble Run" || !errors.Is(end.err, context.Canceled) {
		t.Errorf("left to be done: %+v, with %v", end.rest, end.err)
	}
}

// TestMoveAfterARefresh holds that an app just refreshed is selected among its
// phone's apps once those are read, and that no row stands for it before.
func TestMoveAfterARefresh(t *testing.T) {
	s := newTestService()
	packedBefore(s)
	m := press(start(s, 100, 30), strings.Fields("m up enter enter enter")...)
	s.finding = true
	m = press(m, "enter")
	if m.wiz.step != wApps || len(m.wiz.found) != 0 {
		t.Errorf("on page %d with %d apps while they are read", m.wiz.step, len(m.wiz.found))
	}
	s.finding = false
	m = press(m, "backspace", "enter")
	if len(m.wiz.found) == 0 || m.wiz.found[m.wiz.pick].App.Package != "com.example.fieldnotes" {
		t.Errorf("selected after the reading: %d of %+v", m.wiz.pick, m.wiz.found)
	}
}

// TestRefreshTakesTheChangesAlong holds that settings changed on an app's page go into it after a refresh, whether the
// person asked for one or an older runtime had no such setting, and that they stay there if the answer is no.
func TestRefreshTakesTheChangesAlong(t *testing.T) {
	const (
		refreshed = "refresh com.example.fieldnotes on " + newSerial
		rate      = "tab enter enter down down enter"
		scale     = toPicture + " enter down enter esc"
	)
	for _, c := range []struct{ name, keys, says, set string }{
		{"asked for", rate + " f", "The setting changed here is applied after it.", "framerate"},
		{"the runtime has no such setting", scale + " a", "which has no setting scale.", "scale"},
	} {
		s := newTestService()
		packedBefore(s)
		m := press(start(s, 100, 30), strings.Fields(c.keys)...)
		if m.dlg == nil || m.screen != scrApp || !strings.Contains(strings.Join(m.dlg.text, " "), c.says) {
			t.Errorf("%s: screen %d, asks %+v", c.name, m.screen, m.dlg)
			continue
		}
		if no := press(m, "esc"); no.screen != scrApp || len(no.ap.pending()) != 1 {
			t.Errorf("%s: no leaves screen %d with %d changes", c.name, no.screen, len(no.ap.pending()))
		}
		press(m, "enter")
		asked(t, s, refreshed, "set "+c.set+" of com.example.fieldnotes on "+newSerial)
	}
}

// TestAnAppThatNeedsARefreshIsNotMoved holds that an app whose runtime cannot hand out its data is refreshed first.
func TestAnAppThatNeedsARefreshIsNotMoved(t *testing.T) {
	s := newTestService()
	packedBefore(s)
	m := press(start(s, 100, 30), strings.Fields("m up enter enter")...)
	if m.dlg == nil || m.wiz.step != wApps || !strings.Contains(strings.Join(m.dlg.text, " "), "no way to take its data out") {
		t.Fatalf("step %d, asks %+v", m.wiz.step, m.dlg)
	}
	m = press(m, "enter")
	asked(t, s, "refresh com.example.fieldnotes on "+newSerial)
	// Then it goes on where it was: the same app, whose data comes along now.
	m = press(m, "enter")
	if m.screen != scrWizard || m.wiz.step != wApps || m.wiz.job != jobMove || m.wiz.from.Serial != newSerial ||
		m.wiz.found[m.wiz.pick].App.Package != "com.example.fieldnotes" || m.wiz.found[m.wiz.pick].Data != core.DataAll {
		t.Fatalf("after it: step %d of %d, from %s, %+v", m.wiz.step, m.wiz.job, m.wiz.from.Serial, m.wiz.found)
	}
	if m = press(m, "enter"); m.wiz.step != wDevice || m.dlg != nil {
		t.Errorf("then step %d, asks %+v", m.wiz.step, m.dlg)
	}
}

// TestAllOlderAppsAreRefreshed holds that f on a device takes every app an older version packed, that one which fails
// keeps no other from it, and that trying again takes that one alone.
func TestAllOlderAppsAreRefreshed(t *testing.T) {
	const on = " on " + newSerial
	s := newTestService()
	packedBefore(s)
	m := press(start(s, 100, 30), "f")
	if m.dlg == nil || m.dlg.title != "Refresh 2 apps?" || !strings.Contains(m.dlg.text[0], "Field Notes, Marble Run") {
		t.Fatalf("asks %+v", m.dlg)
	}
	s.refuses = "org.example.marblerun"
	m = press(m, "enter")
	asked(t, s, "refresh com.example.fieldnotes"+on, "refresh org.example.marblerun"+on)
	page := strings.Join(strings.Fields(ansi.Strip(m.render())), " ")
	if m.wiz.step != wDone || !strings.Contains(page, "1 of 2 done. Marble Run: ") || strings.Contains(page, "Start the app") {
		t.Errorf("step %d:\n%s", m.wiz.step, ansi.Strip(m.render()))
	}
	s.refuses, s.did = "", nil
	m = press(m, "enter")
	asked(t, s, "refresh org.example.marblerun"+on)
	// One of them is left by now, and it is one app that the page is about.
	if page = strings.Join(strings.Fields(ansi.Strip(m.render())), " "); !strings.Contains(page, "Refreshed 1 app on") || m.wiz.runErr != nil || !strings.Contains(page, "Their data and their settings stayed") {
		t.Errorf("%v:\n%s", m.wiz.runErr, ansi.Strip(m.render()))
	}
	// Nothing older is there any more.
	if m = press(m, "esc"); m.screen != scrHome {
		t.Fatalf("screen %d", m.screen)
	}
	m.focus = 0
	if m = press(m, "f"); m.dlg != nil || m.toast == nil || !strings.Contains(m.toast.text, "runtime already") {
		t.Errorf("asks %+v, says %+v", m.dlg, m.toast)
	}
}

// TestABackupIsRestored holds that a backup chosen as an app file goes on a
// phone with its data, through the pages of one that takes no settings.
func TestABackupIsRestored(t *testing.T) {
	s := newTestService()
	m := press(start(s, 100, 30), strings.Fields(toBackup)...)
	if got := len(m.route()); got != len(plainRoute) || m.deed() != deedRestore {
		t.Errorf("%d pages, deed %d", got, m.deed())
	}
	for _, to := range m.targets() {
		if to.file {
			t.Error("a backup can be packed into a file")
		}
	}
	press(m, "enter", "enter")
	asked(t, s, "restore /home/user/Saves/com.example.lanternquest-2026-12-08.backup.zip on "+newSerial+" replace=false")
	if s.installedOn != "" {
		t.Error("the backup was installed as an app file")
	}
}

// TestDataAloneNeedsTheApp holds a backup without the app: it goes only where
// the app is.
func TestDataAloneNeedsTheApp(t *testing.T) {
	s := newTestService()
	s.file = func(i *core.ApkInfo) { i.Backup.App = false }
	m := press(start(s, 100, 30), strings.Fields(toBackup+" enter")...)
	if m.chooseAny() {
		t.Errorf("a phone without the app takes its data:\n%s", ansi.Strip(m.render()))
	}
	s = newTestService()
	lanternInstalled(s)
	s.file = func(i *core.ApkInfo) { i.Backup.App = false }
	m = press(start(s, 100, 30), strings.Fields(toBackup+" enter")...)
	if d, _ := m.deviceBySerial(newSerial); !m.canGo(target{dev: d}) {
		t.Errorf("the phone with the app takes no data:\n%s", ansi.Strip(m.render()))
	}
}

// TestAnOlderPackedFileIsPackedAgain holds that a packed file is installed as
// it is, but for one of an older version, which gets this one's runtime.
func TestAnOlderPackedFileIsPackedAgain(t *testing.T) {
	for by, again := range map[string]bool{"0.0.9": true, Version: false, "9.0.0": false, "": false} {
		s := newTestService()
		s.file = func(i *core.ApkInfo) { i.Packed, i.PackedBy, i.ABIs = true, by, []string{"arm64-v8a", "armeabi-v7a"} }
		m := press(start(s, 100, 30), "p", "enter", "enter")
		if got := m.going() == goesPacked; got != again {
			t.Errorf("packed by %q: packed again %t, want %t", by, got, again)
		}
		// On a phone that runs 32-bit code itself too.
		m = press(m, "down")
		if got := m.going() == goesPlain; got != again {
			t.Errorf("packed by %q, for the older phone: packed again %t, want %t", by, got, again)
		}
	}
}

// TestClicksInTheMovePages holds that a click selects a phone and an app, and
// another one goes on with it.
func TestClicksInTheMovePages(t *testing.T) {
	s := newTestService()
	m := press(start(s, 100, 30), "m")
	click := func(m model, kind string, i int) model {
		for _, h := range m.wizardHits() {
			if h.kind == kind && h.i == i {
				next, cmd := m.Update(tea.MouseClickMsg{X: h.x0 + 4, Y: h.y, Button: tea.MouseLeft})
				return next.(model).settle(cmd)
			}
		}
		t.Fatalf("no %s %d", kind, i)
		return m
	}
	if m = click(m, "from", 0); m.wiz.from.Serial != newSerial || m.wiz.step != wFrom {
		t.Errorf("from %q", m.wiz.from.Serial)
	}
	// One that waits to be allowed is no choice.
	if m = click(m, "from", 2); m.wiz.from.Serial != newSerial {
		t.Errorf("from %q", m.wiz.from.Serial)
	}
	if m = click(click(m, "from", 1), "from", 1); m.wiz.step != wApps {
		t.Fatalf("step %d", m.wiz.step)
	}
	if m = click(m, "phoneapp", 2); m.wiz.pick != 2 || m.wiz.step != wApps {
		t.Errorf("app %d", m.wiz.pick)
	}
	if m = click(m, "phoneapp", 2); m.wiz.step != wDevice || m.wiz.info.Label != "Word Garden" {
		t.Errorf("step %d, %q", m.wiz.step, m.wiz.info.Label)
	}
}

// TestTheQuestionSaysWhatIsThere holds the words of the question whether data
// on the new phone may go: files of the app's, folders, and an app from before
// that cannot tell.
func TestTheQuestionSaysWhatIsThere(t *testing.T) {
	m := press(start(newTestService(), 100, 30), strings.Fields("m enter enter")...)
	for want, has := range map[string]core.HasDataError{
		"The app has data on Example Phone X9 already: 1 file, 5 B.":                                                  {Files: 1, Bytes: 5},
		"The app has data on Example Phone X9 already: the folder org.example.slopes.":                                {Folders: []string{"org.example.slopes"}},
		"The app has data on Example Phone X9 already: 2 files, 5 B, and the folders a, b.":                           {Files: 2, Bytes: 5, Folders: []string{"a", "b"}},
		"The app is on Example Phone X9 already, and cannot say whether it has data there.":                           {Unknown: true},
		"The folder a on Example Phone X9: the app has files there already, and cannot say whether it has more data.": {Unknown: true, Folders: []string{"a"}},
	} {
		if got := m.askReplace(&has).next[0].text[0]; got != want {
			t.Errorf("%+v: %q, want %q", has, got, want)
		}
	}
}

// TestStoppingSaysWhatStays holds that the page and the question whether to
// stop tell the truth about the data on the new phone at each step.
func TestStoppingSaysWhatStays(t *testing.T) {
	m := press(start(newTestService(), 100, 30), strings.Fields("m enter enter")...)
	m.wiz.run = newRun(func() {})
	for _, c := range []struct {
		step core.Step
		want string
	}{
		{core.Step{Name: "Installing"}, "Nothing is installed."},
		{core.Step{Name: "Copying folders"}, "The app stays, without its data."},
		{core.Step{Name: "Copying folders", Keeps: true}, "The app stays, with the data it had there."},
		{core.Step{Name: "Putting the data in", Keeps: true}, "The app stays, with the data it had there."},
		{core.Step{Name: "Putting it in place", Ends: true}, "The rest goes in place first, so that nothing stays halfway."},
	} {
		m.wiz.run.steps = []core.Step{c.step}
		if got := m.stopWords(); got != c.want || m.stoppedWords() != c.want {
			t.Errorf("%+v: %q and %q, want %q", c.step, got, m.stoppedWords(), c.want)
		}
	}
	// While what was copied is cleared away, that is said; once it is, what the app has.
	m.wiz.run.steps = []core.Step{{Name: core.ClearStep, Keeps: true, Ends: true}}
	if got, after := m.stopWords(), m.stoppedWords(); got != clearWords || after != "The app stays, with the data it had there." {
		t.Errorf("clearing away: %q, then %q", got, after)
	}
	m.wiz.run.steps = []core.Step{{Name: "Putting the data in", Keeps: true}}
	for want, after := range map[string]core.RestoreResult{"Updated, with the data it had": {}, "Its data is there, but not all the rest": {Data: true}} {
		if m.wiz.back = after; m.failed() != want {
			t.Errorf("%+v: %q, want %q", after, m.failed(), want)
		}
	}
	m.wiz.back, m.wiz.runErr = core.RestoreResult{}, &core.UnfinishedError{Err: errors.New("not all folders are in place")}
	if got := m.failed(); got != "Not all of its data is in place" {
		t.Errorf("halfway: %q", got)
	}
}

// TestABackupAndItsRestoreCountAlike holds that the page of a backup and the last page of its restore say the same of the
// same data: the files for inside the app, and those of its folder apart.
func TestABackupAndItsRestoreCountAlike(t *testing.T) {
	m := start(newTestService(), 100, 30)
	saved := core.Saved{App: true, VersionName: "1.0", Files: 1503, Bytes: 300_000_000, Folders: []string{"Saves"}, FolderFiles: 1501, FolderBytes: 30_000}
	m.wiz.info.Backup, m.wiz.path = &saved, "/home/user/a.backup.zip"
	facts := strings.Join(strings.Fields(ansi.Strip(strings.Join(m.backupFacts(90), "\n"))), " ")
	m.wiz.back = core.RestoreResult{Saved: saved, Data: true, Files: 1503, Bytes: 300_000_000, Folders: []string{"Saves"}, FolderFiles: 1501, FolderBytes: 30_000}
	came := strings.Join(strings.Fields(ansi.Strip(strings.Join(m.cameAlong(90), "\n"))), " ")
	for _, c := range []struct{ page, want string }{
		{facts, "Data 286.1 MB " + sep() + " 1503 files"}, {facts, "Folders Saves " + sep() + " 29 KB " + sep() + " 1501 files"},
		{came, "286.1 MB of data in 1503 files"}, {came, "The folder Saves in the shared storage, 29 KB in 1501 files"},
	} {
		if !strings.Contains(c.page, c.want) {
			t.Errorf("%q not in %q", c.want, c.page)
		}
	}
}
