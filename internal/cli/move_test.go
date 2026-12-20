package cli

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// The two ready devices of the made-up service: an older one that runs 32-bit code, and a newer one that does not.
const (
	older = "emulator-5554"
	newer = "R5CX10ABCDE"
)

// TestScanCommand lists the apps of the phone that runs 32-bit code, whichever else is connected, and what comes along.
func TestScanCommand(t *testing.T) {
	code, out, errOut := run(t, "scan")
	if code != 0 || !strings.HasPrefix(out, "PACKAGE") || !strings.Contains(out, "Lantern Quest") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Word Garden") != strings.Contains(line, "shared files") {
			t.Errorf("the line %q", line)
		}
	}
	// Who packed it, for an app that is packed.
	if code, out, _ := run(t, "scan", "-s", newer); code != 0 || !strings.Contains(out, "0.1.0") {
		t.Errorf("the newer one: %d %q", code, out)
	}
	var apps []core.PhoneApp
	code, out, _ = run(t, "scan", "--json")
	if code != 0 || json.Unmarshal([]byte(out), &apps) != nil || len(apps) != 3 || apps[1].Folders[0] != "org.example.slopes" {
		t.Errorf("--json: %d %s", code, out)
	}
}

// TestBackupCommand says where the backup is and what is in it, and what is not.
func TestBackupCommand(t *testing.T) {
	code, out, errOut := run(t, "backup", "net.example.wordgarden", "--folder", "Words")
	if code != 0 || !strings.HasPrefix(out, "backed up Word Garden 4.0: net.example.wordgarden-2026-12-17.backup.zip (") ||
		!strings.Contains(out, "with the folder Words") || !strings.Contains(out, "not in it: the data inside the app") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	// What to do at the phone, where whoever waits reads it.
	if _, out, errOut := run(t, "backup", "com.example.lanternquest"); !strings.Contains(errOut, "tap BACK UP MY DATA") || strings.Contains(out, "BACK UP MY DATA") {
		t.Errorf("at the phone: %q %q", out, errOut)
	}
	if code, _, errOut := run(t, "backup", "Lantern Quest"); code != 2 || !strings.Contains(errOut, "is not a package name") {
		t.Errorf("a name for people: %d %q", code, errOut)
	}
}

// TestMoveCommand takes the app from the older device to the newer one without being told which is which.
func TestMoveCommand(t *testing.T) {
	code, out, errOut := run(t, "move", "org.example.slopes", "--keep", "kept.zip", "--set", "framerate=60")
	if code != 0 || !strings.HasPrefix(out, "moved Slopes 1.0.9 to "+newer+"\n") || !strings.Contains(out, "with the folder org.example.slopes") ||
		!strings.Contains(out, "kept the backup at kept.zip") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	var res core.MoveResult
	code, out, _ = run(t, "move", "org.example.slopes", "--json")
	if code != 0 || json.Unmarshal([]byte(out), &res) != nil || res.From != older || res.Serial != newer || !res.Data {
		t.Errorf("--json: %d %s", code, out)
	}
	if code, _, errOut := run(t, "move", "org.example.slopes", "--set", "framerate=fast"); code != 2 || !strings.Contains(errOut, "auto, 0, off") {
		t.Errorf("a wrong setting: %d %q", code, errOut)
	}
}

// TestWhichPhoneIsWhich picks the old and the new device from what is connected, and asks where that is not plain.
func TestWhichPhoneIsWhich(t *testing.T) {
	a := core.Device{Serial: "A", State: "device", Supports32: true}
	b := core.Device{Serial: "B", State: "device", Supports32: true}
	x := core.Device{Serial: "X", State: "device"}
	y := core.Device{Serial: "Y", State: "device"}
	locked := core.Device{Serial: "L", State: "unauthorized"}
	for _, c := range []struct {
		devices  []core.Device
		from, to string
		old, new string
		says     string
		usage    bool
	}{
		{[]core.Device{x, a}, "", "", "A", "X", "", false},
		{[]core.Device{a, b, x}, "B", "", "B", "X", "", false},
		// Named, whatever they are.
		{nil, "P", "Q", "P", "Q", "", false},
		{[]core.Device{a, b}, "A", "", "A", "B", "", false},
		{[]core.Device{x, y}, "", "X", "Y", "X", "", false},
		{[]core.Device{a, x, y}, "", "", "", "", "3 devices are connected (A device, X device, Y device): say which is which with --from and --to", true},
		{[]core.Device{a, b}, "", "", "", "", "say which is which", true},
		{[]core.Device{a}, "", "", "", "", "adb sees one: connect the other", false},
		{nil, "", "", "", "", "plug in both phones", false},
		{[]core.Device{a, locked}, "", "", "", "", "L waits for USB debugging to be allowed", false},
		// The new one may be the one that is not ready: another old one is not taken for it.
		{[]core.Device{a, b, locked}, "A", "", "", "", "L waits for USB debugging to be allowed", false},
		{[]core.Device{a, x, locked}, "A", "", "A", "X", "", false},
	} {
		old, next, err := pickPair(context.Background(), devicesOnly{fake.New(), c.devices}, c.from, c.to)
		var usage usageError
		if old != c.old || next != c.new || (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) || errors.As(err, &usage) != c.usage {
			t.Errorf("%v from %q to %q: %q %q %v", c.devices, c.from, c.to, old, next, err)
		}
	}
	// The other way where one device is enough: the one that runs 32-bit code has the apps.
	if dev, err := pickOld(context.Background(), devicesOnly{fake.New(), []core.Device{x, a, locked}}, ""); dev != "A" || err != nil {
		t.Errorf("the old one: %q %v", dev, err)
	}
	if _, err := pickOld(context.Background(), devicesOnly{fake.New(), []core.Device{a, b}}, ""); err == nil || !strings.Contains(err.Error(), "pick one with -s") {
		t.Errorf("two old ones: %v", err)
	}
}

// TestReplaceIsAsked stops before data on the device is replaced: for the person at the terminal with a question, and for a
// program with the flag that allows it.
func TestReplaceIsAsked(t *testing.T) {
	was := askReplace
	t.Cleanup(func() { askReplace = was })
	asked, answer := 0, false
	askReplace = func(_ *cobra.Command, e *core.HasDataError) bool {
		asked++
		if e.Files != 87 {
			t.Errorf("asked about %+v", e)
		}
		return answer
	}
	for _, args := range [][]string{{"restore", "-s", newer, "org.example.marblerun-2026-12-17.backup.zip"}, {"move", "--from", newer, "--to", older, "org.example.marblerun"}} {
		s := fake.New()
		if args[0] == "move" {
			// There already from an earlier move.
			if code, _, errOut := runWith(t, s, args...); code != 0 {
				t.Fatalf("the first move: %d %q", code, errOut)
			}
		}
		asked, answer = 0, false
		if code, _, errOut := runWith(t, s, args...); code != 1 || asked != 1 || !strings.Contains(errOut, "which the backup would replace: --replace lets it") {
			t.Errorf("%v, no: %d, asked %d times, %q", args, code, asked, errOut)
		}
		answer = true
		if code, out, errOut := runWith(t, s, args...); code != 0 || asked != 2 || out == "" {
			t.Errorf("%v, yes: %d, asked %d times, %q %q", args, code, asked, out, errOut)
		}
		if code, _, errOut := runWith(t, s, append(args, "--replace")...); code != 0 || asked != 2 {
			t.Errorf("%v --replace: %d, asked %d times, %q", args, code, asked, errOut)
		}
		// A program has nobody to ask.
		if code, _, _ := runWith(t, s, append(args, "--json")...); code != 1 || asked != 2 {
			t.Errorf("%v --json: %d, asked %d times", args, code, asked)
		}
	}
}

// claims is the made-up service whose backups say more of themselves than they hold.
type claims struct {
	*fake.Service
	files int64 // how many files of data the restore put in place
}

func (s claims) Restore(ctx context.Context, serial, file string, opts core.RestoreOptions, p func(core.Step)) (core.RestoreResult, error) {
	res, err := s.Service.Restore(ctx, serial, file, opts, p)
	res.Saved.Files, res.Saved.Bytes = 2, 80
	res.Data, res.Files, res.Bytes, res.Folders = s.files > 0, s.files, s.files*1000, nil
	return res, err
}

// TestRestoreSaysWhatItPutInPlace holds that restore says what went into the app, not what the backup said it holds.
func TestRestoreSaysWhatItPutInPlace(t *testing.T) {
	for files, want := range map[int64]string{0: "", 3: "  3 KB of data in 3 files\n"} {
		code, out, errOut := runWith(t, claims{fake.New(), files}, "restore", "-s", newer, "org.example.marblerun-2026-12-17.backup.zip", "--replace")
		if code != 0 || strings.Contains(out, "80 B") || !strings.Contains(out, want) || want == "" && strings.Contains(out, "of data") {
			t.Errorf("%d files: %d %q %q", files, code, out, errOut)
		}
	}
}

// namesFolders is the made-up service that keeps the folders a restore was told to put in place.
type namesFolders struct {
	*fake.Service
	got *[]string
}

func (s namesFolders) Restore(ctx context.Context, serial, file string, opts core.RestoreOptions, p func(core.Step)) (core.RestoreResult, error) {
	*s.got = opts.Folders
	return s.Service.Restore(ctx, serial, file, opts, p)
}

// TestRestoreTakesFoldersByName holds that restore passes on the folders of other names that it was told to put in place.
func TestRestoreTakesFoldersByName(t *testing.T) {
	var got []string
	code, _, errOut := runWith(t, namesFolders{fake.New(), &got}, "restore", "-s", newer, "org.example.marblerun-2026-12-17.backup.zip", "--replace",
		"--folder", "MyGame", "--folder", "games/saves")
	if code != 0 || !slices.Equal(got, []string{"MyGame", "games/saves"}) {
		t.Errorf("%d %q %q", code, got, errOut)
	}
}

// countsAlike is the made-up service whose backup and its restore have data and a folder of many files.
type countsAlike struct{ *fake.Service }

func (s countsAlike) Backup(ctx context.Context, serial, pkg string, opts core.BackupOptions, p func(core.Step)) (core.BackupResult, error) {
	res, err := s.Service.Backup(ctx, serial, pkg, opts, p)
	res.Saved.Files, res.Saved.Bytes, res.Saved.Folders, res.Saved.FolderFiles, res.Saved.FolderBytes = 1503, 300_000_000, []string{"Saves"}, 1501, 30_000
	return res, err
}

func (s countsAlike) Restore(ctx context.Context, serial, file string, opts core.RestoreOptions, p func(core.Step)) (core.RestoreResult, error) {
	res, err := s.Service.Restore(ctx, serial, file, opts, p)
	res.Data, res.Files, res.Bytes, res.Folders, res.FolderFiles, res.FolderBytes = true, 1503, 300_000_000, []string{"Saves"}, 1501, 30_000
	return res, err
}

// TestBackupAndRestoreCountAlike holds that a backup and its restore say the same of the same data: the files for inside
// the app, and those of its folder apart.
func TestBackupAndRestoreCountAlike(t *testing.T) {
	s := countsAlike{fake.New()}
	code, saved, errOut := runWith(t, s, "backup", "net.example.wordgarden")
	if code != 0 {
		t.Fatalf("%d %q", code, errOut)
	}
	code, restored, errOut := runWith(t, s, "restore", "-s", newer, "org.example.marblerun-2026-12-17.backup.zip", "--replace")
	if code != 0 {
		t.Fatalf("%d %q", code, errOut)
	}
	for _, line := range []string{"  286.1 MB of data in 1503 files\n", "  with the folder Saves: 29 KB in 1501 files\n"} {
		if !strings.Contains(saved, line) || !strings.Contains(restored, line) {
			t.Errorf("%q in\n%s\nand\n%s", line, saved, restored)
		}
	}
}

// TestStoppedMove says where the half that is done is, for whoever ends a move in the middle.
func TestStoppedMove(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	var out strings.Builder
	if code := report(&core.KeptError{Err: context.Canceled, Path: "/home/user/a b.zip"}, ctx, &out); code != 130 ||
		out.String() != "arm32on64: stopped. The backup is in /home/user/a b.zip: `arm32on64 restore \"/home/user/a b.zip\"` goes on from there\n" {
		t.Errorf("%d %q", code, out.String())
	}
	out.Reset()
	if code := report(errors.New("device gone"), ctx, &out); code != 130 || out.String() != "arm32on64: stopped\n" {
		t.Errorf("without a backup: %d %q", code, out.String())
	}
}

// outdated is the made-up service with a device where some of the apps were packed by an older version.
type outdated struct {
	*fake.Service
	fails string // the app whose refresh fails
	mute  bool   // the one app that is not outdated says nothing of itself
}

func (s outdated) List(ctx context.Context, serial string) ([]core.InstalledApp, error) {
	apps, err := s.Service.List(ctx, serial)
	for i := range apps {
		apps[i].Outdated = i != 1
		if i == 1 && s.mute {
			apps[i].Problem = "it stops when it starts"
		}
	}
	return apps, err
}

func (s outdated) Refresh(ctx context.Context, serial, pkg string, set core.Settings, p func(core.Step)) (core.InstallResult, error) {
	if pkg == s.fails {
		return core.InstallResult{}, errors.New("no room on the device")
	}
	return s.Service.Refresh(ctx, serial, pkg, set, p)
}

// TestRefreshCommand takes the apps an older version packed when none is named, and lets one that fails stop no other.
func TestRefreshCommand(t *testing.T) {
	s := outdated{Service: fake.New()}
	apps, _ := s.List(context.Background(), newer)
	code, out, errOut := runWith(t, s, "refresh", "-s", newer)
	if code != 0 || strings.Count(out, "refreshed ") != len(apps)-1 || strings.Contains(out, "refreshed "+apps[1].Label) || !strings.Contains(out, "(its data kept)") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	// One that does not get as far as saying who packed it may be the one that needs this most.
	s.mute = true
	if code, out, _ := runWith(t, s, "refresh", "-s", newer); code != 0 || strings.Count(out, "refreshed ") != len(apps) {
		t.Errorf("one that says nothing: %d %q", code, out)
	}
	s.mute, s.fails = false, apps[0].Package
	code, out, errOut = runWith(t, s, "refresh", "-s", newer)
	if code != 1 || !strings.Contains(errOut, apps[0].Package+": no room on the device") || strings.Count(out, "refreshed ") != len(apps)-2 {
		t.Errorf("one that fails: %d %q %q", code, out, errOut)
	}
	// One that is named, whoever packed it.
	if code, out, _ := runWith(t, s, "refresh", "-s", newer, apps[1].Package); code != 0 || strings.Count(out, "refreshed ") != 1 {
		t.Errorf("named: %d %q", code, out)
	}
	var res []core.InstallResult
	if code, out, _ := runWith(t, s, "refresh", "-s", newer, apps[1].Package, "--json"); code != 0 || json.Unmarshal([]byte(out), &res) != nil || len(res) != 1 {
		t.Errorf("--json: %d %s", code, out)
	}
	// None to take: said to a person, and an empty list for a program.
	if code, out, _ := run(t, "refresh", "-s", newer); code != 0 || !strings.Contains(out, "has the runtime of this version") {
		t.Errorf("none: %d %q", code, out)
	}
	if code, out, _ := run(t, "refresh", "-s", newer, "--json"); code != 0 || strings.TrimSpace(out) != "[]" {
		t.Errorf("none, --json: %d %q", code, out)
	}
}

// shadowing is the made-up service whose device has its own value of a setting given to install and refresh.
type shadowing struct{ *fake.Service }

// shadow is what that device's value does to hud=off.
var shadow = []core.Shadowed{{Key: core.KeyHUD, Packed: "off", Runs: "on", Source: core.SourceDevice}}

func (s shadowing) Install(ctx context.Context, serial string, opts core.PackOptions, p func(core.Step)) (core.InstallResult, error) {
	res, err := s.Service.Install(ctx, serial, opts, p)
	res.Shadowed = shadow
	return res, err
}

func (s shadowing) Refresh(ctx context.Context, serial, pkg string, set core.Settings, p func(core.Step)) (core.InstallResult, error) {
	res, err := s.Service.Refresh(ctx, serial, pkg, set, p)
	res.Shadowed = shadow
	return res, err
}

// TestASettingTheDeviceGoesOver holds that install and refresh say which setting given went into the app and runs with
// the device's own value instead, and how to let it through.
func TestASettingTheDeviceGoesOver(t *testing.T) {
	s := shadowing{fake.New()}
	apps, _ := s.List(context.Background(), newer)
	pkg := apps[0].Package
	for _, args := range [][]string{{"refresh", "-s", newer, pkg, "--set", "hud=off"}, {"install", "-s", newer, "space-trader.apk", "--set", "hud=off"}} {
		code, out, errOut := runWith(t, s, args...)
		want := "  hud=off went into the app, and on, set on this device, goes over it: `arm32on64 set "
		if code != 0 || !strings.Contains(out, want) || !strings.Contains(out, " hud=` lets it through\n") {
			t.Errorf("%s: %d %q %q", args[0], code, out, errOut)
		}
		code, out, _ = runWith(t, s, append(args, "--json")...)
		if code != 0 || !strings.Contains(out, `"shadowed": [`) || !strings.Contains(out, `"source": "device"`) {
			t.Errorf("%s --json: %d %s", args[0], code, out)
		}
	}
}

// stopsAfterOne is the made-up service whose first refresh ends well at the moment when the person stops the command.
type stopsAfterOne struct {
	*fake.Service
	stop func()
}

func (s stopsAfterOne) Refresh(ctx context.Context, serial, pkg string, set core.Settings, p func(core.Step)) (core.InstallResult, error) {
	res, err := s.Service.Refresh(ctx, serial, pkg, set, p)
	s.stop()
	return res, err
}

// TestRefreshStoppedBetweenTwo holds that a stop as one app ends well is told as a stop, and not taken for all done.
func TestRefreshStoppedBetweenTwo(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	s := fake.New()
	was := newService
	newService = func(*globals) core.Service { return stopsAfterOne{s, stop} }
	t.Cleanup(func() { newService = was })
	apps, _ := s.List(context.Background(), newer)
	var out, errOut strings.Builder
	root := newRoot(&globals{})
	root.SetArgs([]string{"refresh", "-s", newer, apps[0].Package, apps[1].Package})
	root.SetOut(&out)
	root.SetErr(&errOut)
	if err := root.ExecuteContext(ctx); !errors.Is(err, context.Canceled) || strings.Count(out.String(), "refreshed ") != 1 {
		t.Errorf("%v, %q, %q", err, out.String(), errOut.String())
	}
}

// halfway is the made-up service whose restores end with some of the data in place.
type halfway struct{ *fake.Service }

func (halfway) Restore(context.Context, string, string, core.RestoreOptions, func(core.Step)) (core.RestoreResult, error) {
	return core.RestoreResult{}, &core.UnfinishedError{Err: errors.New("not all folders are in place, so run this again")}
}

// TestRunAgainAfterHalf names the flag that running it again takes, as the half that is there would be replaced.
func TestRunAgainAfterHalf(t *testing.T) {
	const file, flag = "org.example.marblerun-2026-12-17.backup.zip", "so run this again (add --replace"
	if code, _, errOut := runWith(t, halfway{fake.New()}, "restore", "-s", newer, file); code != 1 || !strings.Contains(errOut, flag) {
		t.Errorf("%d %q", code, errOut)
	}
	if code, _, errOut := runWith(t, halfway{fake.New()}, "restore", "-s", newer, file, "--replace"); code != 1 || strings.Contains(errOut, flag) {
		t.Errorf("with it: %d %q", code, errOut)
	}
}
