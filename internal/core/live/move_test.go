package live

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/backup"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// The app these tests take from phone to phone, the old phone, which runs 32-bit code, and the new one, which does not.
const (
	movedApp = "org.example.sample"
	oldPhone = "emulator-5554"
	newPhone = "emulator-5556"
)

// phone is a made-up device and what it has of the app.
type phone struct {
	serial   string
	sdk      int
	supports bool     // it runs 32-bit code
	there    bool     // the app is on it
	packed   bool     // by arm32on64
	version  int      // the app's version there, 7 as the sample has when not given
	target   int      // the app's target, 22 when not given
	stopped  bool     // never opened
	noBackup bool     // it keeps its data out of Android's backups
	apks     []string // its APKs, as files on this computer
	tops     string   // the folders at the top of the shared storage, a line each as topFolders asks for them
	data     string   // what a packed app says of its data; none for one from before there was such a question
	used     string   // the folders of the shared storage that have something in them, a line each as usedFolders asks for them
	beside   string   // what is in the app's folder in Android/data, a line each as beside asks for it
}

// describe is the line adb devices has for it, and the answer about what it is.
func (p phone) describe() (line, about string) {
	abis, abis32 := "arm64-v8a", ""
	if p.supports {
		abis, abis32 = "arm64-v8a,armeabi-v7a,armeabi", "armeabi-v7a,armeabi"
	}
	android := map[int]string{19: "4.4.2", 21: "5.0", 24: "7.0", 26: "8.0.0", 30: "11", 35: "15"}[p.sdk]
	old := ""
	if p.sdk < 21 {
		// Android 4 has other properties for these.
		abis, abis32, old = "", "", "armeabi-v7a\narmeabi\n"
	}
	return p.serial + "\tdevice\n", fmt.Sprintf("Example Phone\n%s\n%d\n%s\n%s\n%s", android, p.sdk, abis, abis32, old)
}

// on begins a rule's pattern for the phone's shell.
func (p phone) on(command string) string { return `^-s ` + p.serial + ` shell ` + command }

// rules are the phones' answers to every question about the app, after the test's own rules.
func rules(own []adbtest.Rule, phones ...phone) []adbtest.Rule {
	list := "List of devices attached\n"
	out := slices.Clone(own)
	for _, p := range phones {
		line, about := p.describe()
		list += line
		installed, providers, dumped := "", "", ""
		if p.there {
			installed = "package:" + movedApp + "\n"
			version, target := p.version, p.target
			if version == 0 {
				version = 7
			}
			if target == 0 {
				target = 22
			}
			flags, abi := " ALLOW_BACKUP", "arm64-v8a"
			if p.supports {
				abi = "armeabi-v7a"
			}
			if p.noBackup {
				flags = ""
			}
			dumped = fmt.Sprintf("Packages:\n  Package [%s] (1624be0):\n    codePath=/data/app/a\n    primaryCpuAbi=%s\n    versionCode=%d minSdk=9 targetSdk=%d\n"+
				"    versionName=1.%d\n    flags=[ HAS_CODE%s ]\n    User 0: installed=true stopped=%t notLaunched=%t\n", movedApp, abi, version, target, version, flags, p.stopped, p.stopped)
		}
		if p.packed {
			providers = "  " + movedApp + "/arm32on64.Bootstrap:\n"
		}
		var paths, sizes string
		for i, file := range p.apks {
			remote := fmt.Sprintf("/data/app/a/%d.apk", i)
			st, err := os.Stat(file)
			if err != nil {
				panic(err)
			}
			paths += "package:" + remote + "\n"
			sizes += fmt.Sprintf("-rw-r--r-- 1 system system %d 2026-12-17 00:25 %s\n", st.Size(), remote)
			out = append(out, adbtest.Rule{Match: `^-s ` + p.serial + ` (exec-out|shell) (cat|dd) .*` + regexp.QuoteMeta(remote), File: file},
				adbtest.Rule{Match: `^-s ` + p.serial + ` pull ` + regexp.QuoteMeta(remote), Gives: file})
		}
		ask := adbtest.Rule{Match: p.on(`content call .*arm32on64 --method data$`), Out: p.data}
		if p.data == "" {
			// As the provider of 0.1 and 0.2 answers a method it does not know.
			ask.Out = "Result: null\n"
		}
		out = append(out,
			adbtest.Rule{Match: p.on(`echo "\$\(getprop ro\.product\.model\)"`), Out: about},
			adbtest.Rule{Match: p.on(`am get-current-user$`), Out: "0\n"},
			adbtest.Rule{Match: p.on(`.*pm list packages`), Out: installed},
			adbtest.Rule{Match: p.on(`dumpsys package providers$`), Out: providers},
			adbtest.Rule{Match: p.on(`dumpsys package `), Out: dumped},
			adbtest.Rule{Match: p.on(`pm path `), Out: paths},
			adbtest.Rule{Match: p.on(`ls -l `), Out: sizes},
			adbtest.Rule{Match: p.on(`cd /sdcard/ && for f in \* \.\* Android/media/\*;`), Out: p.tops},
			adbtest.Rule{Match: p.on(`cd '/sdcard/' && for f in`), Out: p.used},
			adbtest.Rule{Match: p.on(`c\(\) \{ `)}, // what staged.clash asks: nothing is in the way
			adbtest.Rule{Match: p.on(`cd '/sdcard/Android/data/org\.example\.sample/'`), Out: p.beside},
			adbtest.Rule{Match: p.on(`ls -d '/sdcard/`), Out: "ls: /sdcard/x: No such file or directory\n//\nls: /sdcard/x/: No such file or directory\n//\n"},
			adbtest.Rule{Match: p.on(`getprop$`), Out: "[ro.product.model]: [Example Phone]\n"},
			adbtest.Rule{Match: p.on(`content query .*/settings$`), Out: "Row: 0 name=label, value=Sample, source=about\nRow: 1 name=packer, value=0.2.1, source=about\n" +
				"Row: 2 name=runtime, value=0.2.1, source=about\nRow: 3 name=hud, value=on, source=packed\nRow: 4 name=framerate, value=30, source=device\n"},
			adbtest.Rule{Match: p.on(`content insert `)},
			adbtest.Rule{Match: p.on(`input keyevent 3$`)},
			adbtest.Rule{Match: p.on(`am force-stop --user current ` + regexp.QuoteMeta(movedApp) + `$`)},
			adbtest.Rule{Match: p.on(`am force-stop com\.android\.backupconfirm$`)},
			ask,
			adbtest.Rule{Match: `^-s ` + p.serial + ` install`, Out: "Success\n"},
			adbtest.Rule{Match: p.on(`pm grant `)},
		)
	}
	return append(out, adbtest.Rule{Match: `^devices$`, Out: list})
}

// takes are the answers of a packed app that the data of a backup goes into, up to how that ended.
func takes(serial, ended string) []adbtest.Rule {
	on := `^-s ` + serial
	return []adbtest.Rule{
		{Match: on + ` shell -T content write .*arm32on64/data$`},
		{Match: on + ` shell content call .*--method data-done `, Out: "Result: Bundle[mParcelledData=null]\n"},
		// Only after the data went in does it say how that ended, by the name the data was given.
		{Match: on + ` shell content call .*arm32on64 --method data$`, Out: "Result: Bundle[{files=0, bytes=0, room=900000000}]\n", Times: 1},
		{Match: on + ` shell content call .*arm32on64 --method data$`, Caught: `--extra id:s:([0-9a-f]+)`,
			Out: "Result: Bundle[{files=2, bytes=10, restore=CAUGHT " + ended + ", room=900000000}]\n"},
	}
}

// mover is a service with a runtime and a key of its own, the current folder set to an empty one, and the waits cut short.
func mover(t *testing.T) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	for _, v := range []*time.Duration{&openTime, &settleTime, &doneTime, &lostWait, &lostLook} {
		was := *v
		t.Cleanup(func() { *v = was })
	}
	openTime, settleTime, doneTime = 900*time.Millisecond, time.Millisecond, 600*time.Millisecond
	// A device that went away is looked for a few times.
	lostWait, lostLook = 300*time.Millisecond, 50*time.Millisecond
	here := filepath.Join(dir, "here")
	if err := os.Mkdir(here, 0o700); err != nil {
		t.Fatal(err)
	}
	// Before the folder changes: the sample's parts are named from this package's.
	sampleAPK(t, sampleFile(dir))
	t.Chdir(here)
	return New(Options{Version: "0.3.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}), dir
}

// sampleFile is the app as its maker made it, and packedFile the same one packed by this version.
func sampleFile(dir string) string { return filepath.Join(dir, "sample.apk") }

func packedFile(t *testing.T, s *Service, dir string) string {
	t.Helper()
	res, err := s.Pack(context.Background(), core.PackOptions{Input: sampleFile(dir), HostABI: "arm64-v8a", Output: filepath.Join(dir, "packed.apk"),
		Settings: core.Settings{core.KeyHUD: "on"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Output
}

// androidBackup is a file as adb backup writes it, with these files of the app.
func androidBackup(t *testing.T, dir string, files ...string) string {
	t.Helper()
	var out bytes.Buffer
	out.WriteString("ANDROID BACKUP\n5\n1\nnone\n")
	z := zlib.NewWriter(&out)
	w := tar.NewWriter(z)
	for i := 0; i < len(files); i += 2 {
		w.WriteHeader(&tar.Header{Name: "apps/" + movedApp + "/" + files[i], Mode: 0o600, Size: int64(len(files[i+1])), Typeflag: tar.TypeReg})
		io.WriteString(w, files[i+1])
	}
	w.Close()
	z.Close()
	return writeFile(t, filepath.Join(dir, "android.ab"), out.Bytes())
}

// handedOut is the data a packed app hands out, with the names of what it could not read.
func handedOut(t *testing.T, dir, unread string, files ...string) string {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for i := 0; i < len(files); i += 2 {
		w, _ := z.Create(files[i])
		io.WriteString(w, files[i+1])
	}
	w, _ := z.Create("end")
	io.WriteString(w, unread)
	z.Close()
	return writeFile(t, filepath.Join(dir, "data.zip"), out.Bytes())
}

func writeFile(t *testing.T, file string, data []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// inside lists the entries of a backup but for the one that describes it.
func inside(t *testing.T, file string) (names []string) {
	t.Helper()
	z, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != backup.MetaName {
			names = append(names, f.Name)
		}
	}
	slices.Sort(names)
	return names
}

// changes are the calls that change something on a phone.
func changes(f *adbtest.Fake) (out []string) {
	re := regexp.MustCompile(`^-s \S+ (install|push|shell -T)|force-stop|data-done|rm -rf|mkdir|insert|keyevent| bu `)
	for _, c := range f.Calls() {
		if re.MatchString(c) {
			out = append(out, c)
		}
	}
	return out
}

// made makes a backup file of the sample app with this data.
func made(t *testing.T, dir string, version int64, withApp bool, folders map[string]string) string {
	t.Helper()
	file := filepath.Join(dir, fmt.Sprintf("made-%d.backup.zip", version))
	w, err := backup.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Discard()
	day := time.Date(2015, 6, 1, 12, 30, 0, 0, time.UTC)
	saved := core.Saved{Package: movedApp, Label: "Sample", VersionName: fmt.Sprintf("1.%d", version), VersionCode: version, Created: day, App: withApp,
		Settings: core.Settings{core.KeyFrameRate: "30"}}
	if withApp {
		f, err := os.Open(sampleFile(dir))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := w.App(backup.AppDir, "base.apk", day, f); err != nil {
			t.Fatal(err)
		}
	}
	w.Data("f", "save", day, false, strings.NewReader("level 3"))
	w.Data("sp", "a.xml", day, false, strings.NewReader("<a>"))
	// In one order each time, which is the order a restore copies them in.
	for _, name := range slices.Sorted(maps.Keys(folders)) {
		folder, _, _ := strings.Cut(name, "/")
		if !slices.Contains(saved.Folders, folder) {
			saved.Folders = append(saved.Folders, folder)
		}
		w.Storage(name, day, strings.NewReader(folders[name]))
	}
	if err := w.Finish(saved); err != nil {
		t.Fatal(err)
	}
	return file
}

// TestScan finds the apps that need packing and the packed ones among what is installed, and says what comes along.
func TestScan(t *testing.T) {
	s, dir := mover(t)
	app := func(name, abi, flags string) string {
		return fmt.Sprintf("  Package [%s] (1):\n    primaryCpuAbi=%s\n    versionCode=3 targetSdk=19\n    versionName=0.3\n    flags=[ %s ]\n    User 0: installed=true stopped=false\n", name, abi, flags)
	}
	own := []adbtest.Rule{
		{Match: `pm list packages`, Out: "package:" + movedApp + "\npackage:org.example.modern\npackage:org.example.broken\npackage:com.android.chrome\n"},
		{Match: `dumpsys package packages$`, Out: "Packages:\n" + app(movedApp, "armeabi-v7a", "HAS_CODE") + app("org.example.modern", "arm64-v8a", "ALLOW_BACKUP") +
			app("org.example.broken", "armeabi-v7a", "ALLOW_BACKUP") + app("com.android.chrome", "armeabi-v7a", "SYSTEM ALLOW_BACKUP")},
		{Match: `pm path org\.example\.broken$`, Out: "package:/data/app/b/base.apk\n"},
		{Match: `ls -l '/data/app/b/base\.apk'$`, Out: "ls: /data/app/b/base.apk: Permission denied\n"},
	}
	old := phone{serial: oldPhone, sdk: 30, supports: true, there: true, apks: []string{sampleFile(dir)}, tops: "/Android/\n/.ORG.example.sample/\n/org.example.sample/\n/Music/\n/Android/media/org.example.sample/\n/Android/media/org.example.other/\n/Android/media/*/\nsh: x\n"}
	adbtest.New(t, rules(own, old)...)
	apps, err := s.Scan(context.Background(), oldPhone, nil)
	if err != nil || len(apps) != 2 {
		t.Fatalf("%+v, %v", apps, err)
	}
	// By name, and the one that cannot be read by what the package manager says.
	broken, sample := apps[0], apps[1]
	if broken.App.Package != "org.example.broken" || broken.Data != core.DataAll || broken.App.VersionName != "0.3" {
		t.Errorf("the unreadable one: %+v", broken)
	}
	if sample.App.Package != movedApp || sample.Data != core.DataShared || sample.App.Path != "" || !slices.Equal(sample.Folders, []string{".ORG.example.sample", movedApp, "Android/media/" + movedApp}) {
		t.Errorf("the sample: %+v", sample)
	}
	// On Android 4, which says no ABI.
	old.sdk = 19
	adbtest.New(t, rules([]adbtest.Rule{{Match: `for d in '/data/app-lib/org\.example\.sample-1'; `, Out: "/data/app-lib/org.example.sample-1\r\n"},
		{Match: `dumpsys package packages$`, Out: "Packages:\n" + strings.Replace(app(movedApp, "", "ALLOW_BACKUP"), "primaryCpuAbi=", "nativeLibraryPath=/data/app-lib/org.example.sample-1", 1)}}, old)...)
	if apps, err = s.Scan(context.Background(), oldPhone, nil); err != nil || len(apps) != 1 || apps[0].App.Label != sample.App.Label || apps[0].Data != core.DataAll {
		t.Errorf("Android 4: %+v, %v", apps, err)
	}
	// Packed, where all of the data comes along.
	old.sdk, old.packed, old.apks = 30, true, []string{packedFile(t, s, dir)}
	adbtest.New(t, rules(own[2:], old)...)
	apps, err = s.Scan(context.Background(), oldPhone, nil)
	if err != nil || len(apps) != 1 || apps[0].App.PackedBy != "0.3.0" || apps[0].Data != core.DataAll {
		t.Errorf("packed: %+v, %v", apps, err)
	}
	// Packed by a version that had no way to its data: a move would stop there.
	earlier := New(Options{Version: "0.2.1", RuntimeDir: s.opts.RuntimeDir, KeyPath: s.opts.KeyPath})
	old.apks = []string{packedFile(t, earlier, dir)}
	adbtest.New(t, rules(own[2:], old)...)
	if apps, err = s.Scan(context.Background(), oldPhone, nil); err != nil || len(apps) != 1 || apps[0].Data != core.DataRefresh {
		t.Errorf("packed by 0.2.1: %+v, %v", apps, err)
	}
}

// TestBackupThroughAndroid takes an app that is not packed: its data once the person allows it, the folder it has in the
// shared storage, and the app.
func TestBackupThroughAndroid(t *testing.T) {
	s, dir := mover(t)
	folder := filepath.Join(dir, "folder")
	writeFile(t, filepath.Join(folder, "scores", "best"), []byte("1000"))
	writeFile(t, filepath.Join(dir, "saves", "slot1"), []byte("gold"))
	own := []adbtest.Rule{
		{Match: ` pull -a /sdcard/Android/data/org\.example\.sample/saves `, Gives: filepath.Join(dir, "saves")},
		{Match: ` pull -a /sdcard/Android/data/org\.example\.sample/name `, Gives: writeFile(t, filepath.Join(dir, "name"), []byte("A"))},
		{Match: ` exec-out bu backup -obb -noapk ` + regexp.QuoteMeta(movedApp) + ` 2>/dev/null$`, File: androidBackup(t, dir, "f/save", "level 3", "obb/main.7.org.example.sample.obb", "expansion")},
		{Match: ` pull -a /sdcard/org\.example\.sample `, Gives: folder},
		{Match: `ls -d '/sdcard/Android/obb/`, Out: "/sdcard/Android/obb/" + movedApp + "\n//\nls: /sdcard/Android/obb/" + movedApp + "/: Permission denied\n//\n"},
	}
	old := phone{serial: oldPhone, sdk: 30, supports: true, there: true, apks: []string{sampleFile(dir)}, tops: "/" + movedApp + "/\n",
		beside: "/files/\n/saves/\n/name\n/./\n/../\n/cache/\n"}
	f := adbtest.New(t, rules(own, old)...)
	var asks []string
	res, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{}, func(st core.Step) {
		if st.Asks != "" {
			asks = append(asks, st.Asks)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := movedApp + "-" + time.Now().Format("2006-01-02") + ".backup.zip"; res.Path != want {
		t.Errorf("written to %s, want %s", res.Path, want)
	}
	if len(asks) != 1 || asks[0] != askBackup {
		t.Errorf("asks: %q", asks)
	}
	// Each area by its name too, so that a restore empties the ones the app had nothing in.
	want := []string{"app/0.apk", "data/db/", "data/ef/", "data/er/name", "data/er/saves/", "data/er/saves/slot1", "data/f/", "data/f/save", "data/r/", "data/sp/", "obb/main.7.org.example.sample.obb", "storage/org.example.sample/", "storage/org.example.sample/scores/",
		"storage/org.example.sample/scores/best"}
	if got := inside(t, res.Path); !slices.Equal(got, want) {
		t.Errorf("in it: %q, want %q", got, want)
	}
	// The data apart from the files of its folder, as a restore counts them.
	if sv := res.Saved; len(sv.Missing) != 0 || sv.Files != 3 || sv.Bytes != 12 || sv.FolderFiles != 1 || sv.FolderBytes != 4 || !slices.Equal(sv.Folders, []string{movedApp}) ||
		sv.VersionCode != 7 || !sv.App || res.Size == 0 {
		t.Errorf("says %+v", res)
	}
	// Nothing but the screen is changed there: an older question goes, and the app goes to the background.
	if got := changes(f); len(got) != 3 || !strings.Contains(got[1], "force-stop com.android.backupconfirm") {
		t.Errorf("changed: %q", got)
	}
	// Where Android keeps that folder from adb, the backup says what it may lack.
	old.beside = "sh: cd: /sdcard/Android/data/" + movedApp + ": Permission denied\n"
	adbtest.New(t, rules(own, old)...)
	if res, err = s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{}, nil); err != nil || len(res.Saved.Missing) != 1 ||
		!strings.Contains(res.Saved.Missing[0], "beside the folder files") {
		t.Errorf("kept from adb: %+v, %v", res.Saved.Missing, err)
	}
}

// rulesFile is the app with rules of its own for Android's backups, and 32-bit code as the sample has.
func rulesFile(t *testing.T, dir string) string {
	t.Helper()
	file := filepath.Join(dir, "rules.apk")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := zip.NewWriter(f)
	for name, only := range map[string]string{rulesSource: "", sampleFile(dir): "lib/"} {
		in, err := zip.OpenReader(name)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		for _, e := range in.File {
			if !strings.HasPrefix(e.Name, only) {
				continue
			}
			if err := out.Copy(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return file
}

// rulesSource is the app with such rules that the tests of the app files have.
var rulesSource, _ = filepath.Abs("../../apk/testdata/backup-rules.apk")

// TestBackupByTheAppsRules says before and after a backup that the app keeps some of its data out of it.
func TestBackupByTheAppsRules(t *testing.T) {
	s, dir := mover(t)
	give := adbtest.Rule{Match: ` bu backup `, File: androidBackup(t, dir, "f/save", "level 3")}
	old := phone{serial: oldPhone, sdk: 26, supports: true, there: true, apks: []string{rulesFile(t, dir)}}
	for _, c := range []struct {
		sdk     int
		data    core.DataAccess
		missing []string
	}{
		// Android 5 knows no such rules, and leaves nothing out.
		{22, core.DataAll, nil},
		{26, core.DataPart, []string{"shared_prefs/account.xml, databases/cache.db, which the app keeps out of Android's backups"}},
		{30, core.DataPart, []string{"the app's data but for Android/data/org.example.sample/files, files/saves: the app lets Android back up nothing else",
			"files/saves/tmp, which the app keeps out of Android's backups"}},
	} {
		old.sdk = c.sdk
		dumped := adbtest.Rule{Match: `dumpsys package packages$`, Out: "Packages:\n  Package [" + movedApp + "] (1):\n    primaryCpuAbi=armeabi-v7a\n" +
			"    versionCode=1 targetSdk=29\n    flags=[ HAS_CODE ALLOW_BACKUP ]\n    User 0: installed=true stopped=false\n"}
		adbtest.New(t, rules([]adbtest.Rule{give, dumped}, old)...)
		apps, err := s.Scan(context.Background(), oldPhone, nil)
		if err != nil || len(apps) != 1 || apps[0].Data != c.data {
			t.Errorf("SDK %d: found %+v, %v", c.sdk, apps, err)
		}
		res, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{NoApp: true, Output: fmt.Sprint(c.sdk, ".zip")}, nil)
		if err != nil || !slices.Equal(res.Saved.Missing, c.missing) || res.Saved.Files != 1 {
			t.Errorf("SDK %d: missing %q of %d files, %v", c.sdk, res.Saved.Missing, res.Saved.Files, err)
		}
	}
}

// phoneShell is this computer's shell, which stands in for a phone's. Windows has none of its own: one that came with
// another program reads paths its own way.
func phoneShell(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("runs a device's command line with sh, which Windows lacks")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	return sh
}

// TestFoldersAreMerged runs what the device's shell is told to do for a folder that has files of others: every file gets
// there under its name, over the one that is there, and what else is there stays.
func TestFoldersAreMerged(t *testing.T) {
	sh := phoneShell(t)
	dir := t.TempDir()
	fresh, live := filepath.Join(dir, "new one's"), filepath.Join(dir, "live")
	want := map[string]string{"others": "stays", "both/others": "stays", "both/same": "new", "-rf": "new", ".hidden": "new", "..two": "new", "whole/a b": "new", "both/deep/x": "new"}
	// More than go with one mv, and more than the arguments of a few.
	for i := range 250 {
		want[fmt.Sprintf("both/%03d", i)] = "new"
	}
	writeFile(t, filepath.Join(live, "both", "same"), []byte("old"))
	for name, text := range want {
		root := fresh
		if text == "stays" {
			root = live
		}
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), []byte(text))
	}
	if out, err := exec.Command(sh, "-c", staged{live: live, fresh: fresh}.place()+" && echo done").CombinedOutput(); err != nil || string(out) != "done\n" {
		t.Fatalf("%s, %v", out, err)
	}
	got := map[string]string{}
	if err := filepath.WalkDir(live, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		text, err := os.ReadFile(p)
		name, _ := filepath.Rel(live, p)
		got[filepath.ToSlash(name)] = string(text)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, want) {
		t.Errorf("there are %d files, want %d: %v", len(got), len(want), got)
	}
	if _, err := os.Stat(fresh); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy is still there: %v", err)
	}
}

// TestClashes finds what is a file in one of two folders and a folder in the other, with this computer's shell.
func TestClashes(t *testing.T) {
	sh := phoneShell(t)
	dir := t.TempDir()
	f := staged{fresh: filepath.Join(dir, "new one's"), live: filepath.Join(dir, "live")}
	said := func() string {
		out, err := exec.Command(sh, "-c", f.clashes()).CombinedOutput()
		if err != nil {
			t.Errorf("%s, %v", out, err)
		}
		return string(out)
	}
	for _, name := range []string{"both/same", "deep er/a/file", "only"} {
		writeFile(t, filepath.Join(f.fresh, filepath.FromSlash(name)), nil)
	}
	if got := said(); got != "" {
		t.Errorf("with nothing there: %q", got)
	}
	for _, name := range []string{"both/same", "deep er/a/file/b", "both/other/x"} {
		writeFile(t, filepath.Join(f.live, filepath.FromSlash(name)), nil)
	}
	writeFile(t, filepath.Join(f.fresh, "both", "new", "x"), nil)
	if got := said(); got != "folder:./deep er/a/file\n" {
		t.Errorf("a folder there: %q", got)
	}
	f.fresh, f.live = f.live, f.fresh
	if got := said(); got != "file:./deep er/a/file\n" {
		t.Errorf("a file there: %q", got)
	}
}

// TestRestoreLeavesOutWhatTheStorageRefuses restores a folder with a file that Android 11 takes by no such name, and stops
// before anything is changed where a file would go into the place of a folder.
func TestRestoreLeavesOutWhatTheStorageRefuses(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, map[string]string{"Games/one": "1", "Games/a:b": "2", "Games/odd?/x": "3", "Games/odd?/y": "4"})
	do := func(sdk int, clash string) (core.RestoreResult, *adbtest.Fake, error) {
		own := append([]adbtest.Rule{
			{Match: ` shell m\(\) `, Out: "done\n"}, {Match: ` shell c\(\) `, Out: clash}, {Match: ` shell \{ \[ -e `}, {Match: ` shell rm -rf `},
			{Match: ` push `}, {Match: ` shell dumpsys package .* \| grep _EXTERNAL_STORAGE:$`}, {Match: ` shell \{ \[ ! -e `},
		}, takes(newPhone, "ok")...)
		f := adbtest.New(t, rules(own, phone{serial: newPhone, sdk: sdk, there: true, packed: true})...)
		res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true, Folders: []string{"Games"}}, nil)
		return res, f, err
	}
	res, _, err := do(35, "")
	if err != nil || !slices.Equal(res.Folders, []string{"Games"}) || len(res.Notes) != 1 ||
		!strings.HasPrefix(res.Notes[0], `Games/a:b and 2 more stayed in the backup: from Android 11 on the shared storage takes no name with any of " * : < > ? \ |`) {
		t.Errorf("%+v, %v", res, err)
	}
	// Android 9 takes them all. Windows gives those names no file: they come under stand-ins, and get their names on the
	// device.
	res, f, err := do(28, "")
	if err != nil || len(res.Notes) != 0 {
		t.Errorf("Android 9: %+v, %v", res, err)
	}
	const fresh = `'/sdcard/\.arm32on64-new-Games/`
	if renamed := f.Called(` shell \{ \[ ! -e ` + fresh + `arm32on64-0' \] \|\| mv ` + fresh + `arm32on64-0' ` + fresh + `a:b'; \} && \{ .*` + fresh + `odd\?'; \}$`); renamed != (runtime.GOOS == "windows") {
		t.Errorf("Android 9: renamed %t:\n%s", renamed, strings.Join(f.Calls(), "\n"))
	}
	_, f, err = do(35, "folder:./one\r\n")
	if err == nil || !strings.Contains(err.Error(), "copying the folder Games: one is a file in the backup and a folder on "+newPhone) {
		t.Errorf("a clash: %v", err)
	}
	if f.Called(` shell m\(\) `) || f.Called(`--method data`) && f.Called(`content write`) {
		t.Errorf("something was changed:\n%s", strings.Join(f.Calls(), "\n"))
	}
}

// TestBackupNotAllowed leaves no file when the person does not allow the backup, and says so.
func TestBackupNotAllowed(t *testing.T) {
	s, dir := mover(t)
	old := phone{serial: oldPhone, sdk: 30, supports: true, there: true, apks: []string{sampleFile(dir)}}
	empty := writeFile(t, filepath.Join(dir, "empty.ab"), nil)
	for name, r := range map[string]adbtest.Rule{"nothing": {Match: ` bu backup `}, "an empty file": {Match: ` bu backup `, File: empty}} {
		adbtest.New(t, rules([]adbtest.Rule{r}, old)...)
		if _, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{Output: "x.backup.zip"}, nil); err == nil || err.Error() != notAllowed {
			t.Errorf("%s: %v", name, err)
		}
		if left, _ := os.ReadDir("."); len(left) != 0 {
			t.Errorf("%s: left %v", name, left)
		}
	}
}

// TestBackupOfAnAppNeverOpened has the person open it first, as Android leaves it out until then, and gives up in time.
func TestBackupOfAnAppNeverOpened(t *testing.T) {
	s, dir := mover(t)
	closed := phone{serial: oldPhone, sdk: 30, supports: true, there: true, stopped: true, apks: []string{sampleFile(dir)}}
	start := adbtest.Rule{Match: `resolve-activity`, Out: "No activity found\n"}
	give := adbtest.Rule{Match: ` bu backup `, File: androidBackup(t, dir, "f/save", "level 3")}
	// Opened after the third look.
	first := rules(nil, closed)
	for i := range first {
		if strings.HasSuffix(first[i].Match, "dumpsys package ") {
			first[i].Times = 3
		}
	}
	opened := closed
	opened.stopped = false
	adbtest.New(t, append([]adbtest.Rule{start, give}, append(first, rules(nil, opened)...)...)...)
	var asks []string
	tell := func(st core.Step) {
		if st.Asks != "" {
			asks = append(asks, st.Asks)
		}
	}
	res, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{NoApp: true}, tell)
	if err != nil || res.Saved.Files != 1 || res.Saved.App {
		t.Errorf("%+v, %v", res, err)
	}
	if len(asks) != 2 || !strings.Contains(asks[0], "open ") || asks[1] != askBackup {
		t.Errorf("asks: %q", asks)
	}
	adbtest.New(t, rules([]adbtest.Rule{start, give}, closed)...)
	if _, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{}, nil); err == nil || !strings.Contains(err.Error(), "until it has been opened; then run this again") {
		t.Errorf("never opened: %v", err)
	}
}

// TestBackupOfAnAppThatKeepsItsData takes what there is to take, and names what is missing.
func TestBackupOfAnAppThatKeepsItsData(t *testing.T) {
	s, dir := mover(t)
	files := filepath.Join(dir, "files")
	writeFile(t, filepath.Join(files, "files", "level"), []byte("3"))
	writeFile(t, filepath.Join(files, "cache", "x"), []byte("x"))
	writeFile(t, filepath.Join(files, "own", "y"), []byte("y"))
	own := []adbtest.Rule{
		{Match: `ls -d '/sdcard/Android/data/`, Out: "/sdcard/Android/data/" + movedApp + "\n//\ntotal 4\n//\n"},
		{Match: ` pull -a /sdcard/Android/data/org\.example\.sample `, Gives: files},
	}
	old := phone{serial: oldPhone, sdk: 26, supports: true, there: true, noBackup: true, apks: []string{sampleFile(dir)}}
	f := adbtest.New(t, rules(own, old)...)
	res, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{NoApp: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := inside(t, res.Path), []string{"data/ef/", "data/ef/level", "data/er/", "data/er/own/", "data/er/own/y"}; !slices.Equal(got, want) {
		t.Errorf("in it: %q, want %q", got, want)
	}
	if len(res.Saved.Missing) != 1 || !strings.Contains(res.Saved.Missing[0], "keeps out of Android's backups") || f.Called(` bu `) {
		t.Errorf("missing: %q", res.Saved.Missing)
	}
	// Where Android keeps that folder from adb too.
	own[0].Out = "/sdcard/Android/data/" + movedApp + "\n//\nls: /sdcard/Android/data/x/: Permission denied\n//\n"
	adbtest.New(t, rules(own, old)...)
	if res, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{NoApp: true}, nil); err != nil || len(res.Saved.Missing) != 2 || res.Saved.Files != 0 {
		t.Errorf("kept from adb: %+v, %v", res.Saved, err)
	}
}

// TestTwoBackupsAtOnce holds that a backup replaces none that was made while it was: both are there.
func TestTwoBackupsAtOnce(t *testing.T) {
	s, dir := mover(t)
	old := phone{serial: oldPhone, sdk: 30, supports: true, there: true, apks: []string{sampleFile(dir)}}
	adbtest.New(t, rules([]adbtest.Rule{{Match: ` bu backup `, File: androidBackup(t, dir, "f/save", "level 3")}}, old)...)
	other := filepath.Join(dir, "game.zip")
	res, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{Output: other, NoApp: true}, func(core.Step) {
		writeFile(t, other, []byte("the other one"))
	})
	if err != nil || res.Path != filepath.Join(dir, "game-2.zip") || res.Size == 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	if data, _ := os.ReadFile(other); string(data) != "the other one" {
		t.Errorf("the other one has %q", data)
	}
	if b, err := backup.Open(res.Path); err != nil || b.Files != 1 {
		t.Errorf("this one: %+v, %v", b, err)
	} else {
		b.Close()
	}
}

// TestBackupRefuses holds what no backup is made of, and names that cannot be taken.
func TestBackupRefuses(t *testing.T) {
	s, dir := mover(t)
	app := sampleFile(dir)
	modern := filepath.Join(dir, "modern.apk")
	addEntry(t, app, modern, "lib/arm64-v8a/libmain.so")
	old := phone{serial: oldPhone, sdk: 30, supports: true, there: true, apks: []string{app}}
	none, both := old, old
	none.there = false
	both.apks = []string{modern}
	there := writeFile(t, filepath.Join(dir, "there.zip"), []byte("mine"))
	for name, c := range map[string]struct {
		p    phone
		o    core.BackupOptions
		want string
	}{
		"not installed":   {none, core.BackupOptions{}, "is not installed on"},
		"64-bit code":     {both, core.BackupOptions{}, "is not an app for arm32on64"},
		"no such folder":  {old, core.BackupOptions{Folders: []string{"/sdcard/games/mine/"}}, "has no folder games/mine in its shared storage"},
		"a folder above":  {old, core.BackupOptions{Folders: []string{"../x"}}, "is not a folder of the phone's shared storage"},
		"a file is there": {old, core.BackupOptions{Output: there}, "a backup replaces no file"},
	} {
		f := adbtest.New(t, rules(nil, c.p)...)
		if _, err := s.Backup(context.Background(), oldPhone, movedApp, c.o, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if got := changes(f); len(got) != 0 {
			t.Errorf("%s: changed %q", name, got)
		}
	}
	if data, _ := os.ReadFile(there); string(data) != "mine" {
		t.Errorf("the file that was there has %q", data)
	}
}

// TestBackupOfAPackedApp asks the app itself for its data and settings, and sends one that cannot answer to refresh.
func TestBackupOfAPackedApp(t *testing.T) {
	s, dir := mover(t)
	old := phone{serial: oldPhone, sdk: 35, there: true, packed: true, apks: []string{packedFile(t, s, dir)}, data: "Result: Bundle[{files=2, bytes=10, room=5000}]\n"}
	own := []adbtest.Rule{{Match: ` exec-out content read .*arm32on64/data$`, File: handedOut(t, dir, "f/a\nf/b\nearly/\n", "f/save", "level 3", "sp/a.xml", "<a>")}}
	f := adbtest.New(t, rules(own, old)...)
	res, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := inside(t, res.Path), []string{"app/0.apk", "data/f/save", "data/sp/a.xml"}; !slices.Equal(got, want) {
		t.Errorf("in it: %q, want %q", got, want)
	}
	// The settings set on the phone: the packed ones are in the app.
	if sv := res.Saved; len(sv.Settings) != 1 || sv.Settings[core.KeyFrameRate] != "30" || !slices.Equal(sv.Missing, []string{missEarly, "files/a and 1 more, which the app could not hand out"}) {
		t.Errorf("says %+v", sv)
	}
	if !f.Called(`am force-stop`) || f.Called(` bu `) {
		t.Errorf("calls: %q", f.Calls())
	}
	// Its expansion files come through the app where adb cannot read them: whole, or not at all, and under their own names.
	text := writeFile(t, filepath.Join(dir, "obb"), []byte("expansion"))
	for name, size := range map[string]int{"whole": 9, "cut off": 900} {
		adbtest.New(t, rules(append([]adbtest.Rule{
			{Match: `ls -d '/sdcard/Android/obb/`, Out: "/sdcard/Android/obb/x\n//\nls: /sdcard/Android/obb/x/: Permission denied\n//\n"},
			{Match: `content query .*/obb$`, Out: fmt.Sprintf("Row: 0 name=main 7 file.obb, size=%d\n", size)},
			{Match: ` exec-out content read .*/obb/main%207%20file\.obb'$`, File: text},
		}, own...), old)...)
		res, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{Output: name + ".zip"}, nil)
		if name == "cut off" {
			if _, gone := os.Stat(name + ".zip"); err == nil || !strings.Contains(err.Error(), "gave 9 of the 900 bytes of main 7 file.obb") || gone == nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err != nil || !slices.Contains(inside(t, res.Path), "obb/main 7 file.obb") {
			t.Errorf("%s: %v", name, err)
		}
	}
	old.data = ""
	adbtest.New(t, rules(nil, old)...)
	if _, err := s.Backup(context.Background(), oldPhone, movedApp, core.BackupOptions{Output: "y.zip"}, nil); err == nil || !strings.Contains(err.Error(), "packed by arm32on64 0.2.1") ||
		!strings.Contains(err.Error(), "arm32on64 refresh "+movedApp) {
		t.Errorf("from before: %v", err)
	}
}

// TestRestore puts the app on a phone that does not have it, then its data, its folder and its settings.
func TestRestore(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000", "games/shared/x": "x"})
	next := phone{serial: newPhone, sdk: 35}
	// On the phone once it is installed.
	after := next
	after.there, after.packed = true, true
	// Asked for twice before the install.
	before := adbtest.Rule{Match: next.on(`.*pm list packages`), Times: 2}
	own := append(takes(newPhone, "ok"),
		// What it was set to is what it says afterwards.
		adbtest.Rule{Match: `content query .*/settings$`, Out: "Row: 0 name=framerate, value=30, source=device\nRow: 1 name=hud, value=on, source=device\n"},
		adbtest.Rule{Match: ` shell if \[ -e `, Out: "done\n"}, adbtest.Rule{Match: ` shell \{ \[ -e `}, adbtest.Rule{Match: ` shell m\(\) `, Out: "done\n"}, adbtest.Rule{Match: ` push `})
	f := adbtest.New(t, rules(append(own, before), after)...)
	// Whoever may stop it is told once the rest goes on to its end, and not before.
	ends := false
	res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{Settings: core.Settings{core.KeyHUD: "on"}, Folders: []string{"/sdcard/games/"}}, func(st core.Step) {
		if placed := f.Called(` shell m\(\) `); st.Ends && placed && !ends || ends && !st.Ends {
			t.Errorf("the step %+v, with folders in place: %v", st, placed)
		}
		ends = ends || st.Ends
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(f.Calls(), "\n"))
	}
	if !ends {
		t.Error("no step says that the rest goes on to its end")
	}
	// What went in, as the app counted it: the two files of data and their ten bytes, and apart from them the two files of
	// the folders and their five bytes, as the backup counts them.
	b, err := backup.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	if res.Install == nil || !res.Data || res.Files != 2 || res.Bytes != 10 || res.FolderFiles != 2 || res.FolderBytes != 5 || len(res.Folders) != 2 || len(res.Notes) != 0 ||
		b.Files != res.Files || b.Bytes != res.Bytes || b.FolderFiles != res.FolderFiles || b.FolderBytes != res.FolderBytes {
		t.Errorf("%+v", res)
	}
	// What the app was fed is the data, whole.
	z, err := zip.NewReader(bytes.NewReader(f.Stdin()), int64(len(f.Stdin())))
	if err != nil || len(z.File) != 3 || z.File[0].Name != "f/save" || z.File[2].Name != "end" {
		t.Errorf("fed %d bytes: %v", len(f.Stdin()), err)
	}
	// In this order: everything is beside its place before the app takes the data, and the folders follow.
	at := 0
	for _, want := range []string{
		` install .*\.apk$`,
		` push .* /sdcard/\.arm32on64-new-games/$`,
		` push .* /sdcard/\.arm32on64-new-org\.example\.sample/$`,
		` shell -T content write `,
		`--method data-done --extra id:s:[0-9a-f]{16} --extra files:l:2 --extra bytes:l:10$`,
		// The files of the folder with another name go beside what is in it, and the app's own takes the place of the one there.
		` shell m\(\) .*mkdir -p '/sdcard/games' && .* m '/sdcard/\.arm32on64-new-games' '/sdcard/games' && .* rm -rf '/sdcard/\.arm32on64-new-games'; .* && echo done$`,
		` shell if \[ -e '/sdcard/\.arm32on64-new-org\.example\.sample' \]; .* mv '/sdcard/\.arm32on64-new-org\.example\.sample' '/sdcard/org\.example\.sample' .* && echo done$`,
		`content insert .*framerate.*30`,
	} {
		i := slices.IndexFunc(f.Calls()[at:], regexp.MustCompile(want).MatchString)
		if i < 0 {
			t.Fatalf("no call %s after the one before in\n%s", want, strings.Join(f.Calls(), "\n"))
		}
		at += i + 1
	}
	if !f.Called(`content insert .*hud`) {
		t.Errorf("hud was not set")
	}
}

// TestRestoreStopsBeforeItChangesAnything holds every end that can be told before the phone is touched.
func TestRestoreStopsBeforeItChangesAnything(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000"})
	dataOnly := made(t, dir, 9, false, nil)
	other := made(t, dir, 11, true, map[string]string{"MyGame/slot": "gold"})
	foreign := filepath.Join(dir, "foreign.backup.zip")
	w, err := backup.Create(foreign)
	if err != nil {
		t.Fatal(err)
	}
	app, err := os.Open(sampleFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := errors.Join(w.App(backup.AppDir, "base.apk", time.Now(), app), w.Finish(core.Saved{Package: "org.example.harmless", App: true})); err != nil {
		t.Fatal(err)
	}
	const full, empty = "Result: Bundle[{files=12, bytes=3400, room=900000000}]\n", "Result: Bundle[{files=0, bytes=0, room=900000000}]\n"
	const aside = "Result: Bundle[{files=0, bytes=0, restore=00c0ffee unfinished: no room, room=900000000}]\n"
	for name, c := range map[string]struct {
		p    phone
		file string
		o    core.RestoreOptions
		want string
	}{
		"Android 8":                {phone{sdk: 26}, file, core.RestoreOptions{}, "data goes in from Android 9 on"},
		"Android 5":                {phone{sdk: 21, supports: true}, file, core.RestoreOptions{}, "before Android 7"},
		"the original app":         {phone{sdk: 35, there: true}, file, core.RestoreOptions{}, "as the original app"},
		"data there":               {phone{sdk: 35, there: true, packed: true, data: full}, file, core.RestoreOptions{}, "has data of its own on " + newPhone + " (12 files)"},
		"a folder there":           {phone{sdk: 35, there: true, packed: true, data: empty, used: "/" + movedApp + "/\n"}, file, core.RestoreOptions{}, "has data of its own on " + newPhone + " (the folder " + movedApp + ")"},
		"a folder without the app": {phone{sdk: 35, used: "/" + movedApp + "/\n"}, file, core.RestoreOptions{}, "has data of its own on " + newPhone + " (the folder " + movedApp + ")"},
		"a folder of another name": {phone{sdk: 35, there: true, packed: true, data: full, used: "/MyGame/\n"}, other, core.RestoreOptions{Folders: []string{"MyGame"}},
			"has data of its own on " + newPhone + " (12 files), which the backup would replace; the folder MyGame of the shared storage on " + newPhone +
				" has files, and the backup's files would replace those of the same names"},
		"only a folder of another name": {phone{sdk: 35, there: true, packed: true, data: empty, used: "/MyGame/\n"}, other, core.RestoreOptions{Folders: []string{"MyGame"}},
			"the folder MyGame of the shared storage on " + newPhone + " has files, and the backup's files would replace those of the same names"},
		"a folder that is not in it": {phone{sdk: 35, there: true, packed: true, data: empty}, other, core.RestoreOptions{Folders: []string{"DCIM"}}, "the backup has no folder DCIM"},
		"old data not back yet":      {phone{sdk: 35, there: true, packed: true, data: aside}, file, core.RestoreOptions{}, "is on " + newPhone + " already, and cannot say whether it has data there"},
		"packed by 0.2":              {phone{sdk: 35, there: true, packed: true}, file, core.RestoreOptions{}, "is on " + newPhone + " already, and cannot say whether it has data there"},
		"a newer one by 0.2":         {phone{sdk: 35, there: true, packed: true, version: 8}, file, core.RestoreOptions{Replace: true}, "run `arm32on64 refresh " + movedApp + "` first"},
		"its data alone, by 0.2":     {phone{sdk: 35, there: true, packed: true}, file, core.RestoreOptions{NoApp: true, Replace: true}, "run `arm32on64 refresh " + movedApp + "` first"},
		"another app in it":          {phone{sdk: 35}, foreign, core.RestoreOptions{}, "says that it is a backup of org.example.harmless, and the app in it is " + movedApp},
		"the data alone, no app":     {phone{sdk: 35}, file, core.RestoreOptions{NoApp: true}, "install it there first"},
		"the data of a newer app":    {phone{sdk: 35, there: true, packed: true, data: empty}, dataOnly, core.RestoreOptions{}, "the data is of version 1.9"},
		"a setting that there isn't": {phone{sdk: 35}, file, core.RestoreOptions{Settings: core.Settings{"speed": "9"}}, "speed"},
	} {
		c.p.serial = newPhone
		f := adbtest.New(t, rules(nil, c.p)...)
		_, err := s.Restore(context.Background(), newPhone, c.file, c.o, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if got := changes(f); len(got) != 0 {
			t.Errorf("%s: changed %q", name, got)
		}
		// An interface asks the person with these.
		var has *core.HasDataError
		if errors.As(err, &has) != (strings.Contains(c.want, "data of its own") || strings.Contains(c.want, "cannot say") || strings.Contains(c.want, "has files")) {
			t.Errorf("%s: %#v", name, err)
		}
	}
}

// TestRestoreIntoAnAppThatIsThere replaces its data with leave to, and keeps a newer version of the app.
func TestRestoreIntoAnAppThatIsThere(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, nil)
	newer := phone{serial: newPhone, sdk: 35, there: true, packed: true, version: 8}
	f := adbtest.New(t, rules(takes(newPhone, "ok"), newer)...)
	res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{Replace: true}, nil)
	if err != nil || res.Install != nil || !res.Data || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "version 1.8 of the app stays") || f.Called(` install`) {
		t.Errorf("newer: %+v, %v", res, err)
	}
}

// TestRestoreThatFails says what the app has when its data does not arrive, or cannot be put in place.
func TestRestoreThatFails(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, nil)
	there := phone{serial: newPhone, sdk: 35, there: true, packed: true}
	done := func(says string) []adbtest.Rule {
		return append([]adbtest.Rule{{Match: `--method data-done `, Err: "Error while accessing provider:x\njava.lang.IllegalArgumentException: " + says + "\n"}}, takes(newPhone, "ok")...)
	}
	for name, c := range map[string]struct {
		own  []adbtest.Rule
		want string
	}{
		"no room to begin with": {[]adbtest.Rule{{Match: `--method data$`, Out: "Result: Bundle[{files=0, bytes=0, room=9}]\n"}}, "has no room for the app's data: free 1 MB more"},
		"no room on the way":    {done("write failed: No space left on device"), "has no room left for the app's data, and the app has the data it had"},
		"a part of it":          {done("1 files of 2 came"), "the app did not take the data, and has the data it had: 1 files of 2 came"},
		"another answer":        {done("the zip is broken"), "the app did not take the data, and has the data it had: the zip is broken"},
		"not put in place":      {takes(newPhone, "f could not be renamed"), "the app could not put the data in place, and has the data it had: f could not be renamed"},
		"half way back":         {takes(newPhone, "unfinished: no room"), "some of the data it had is not back yet: make room on " + newPhone + " and open the app"},
		"nothing said of it": {append([]adbtest.Rule{{Match: `--method data$`, Out: "Result: Bundle[{files=0, bytes=0, room=900000000}]\n"}}, takes(newPhone, "")...),
			"does not say whether the data is in place"},
		"the cable": {append([]adbtest.Rule{{Match: ` shell -T `, Err: "adb: device '" + newPhone + "' not found\n", Code: 1}}, takes(newPhone, "")...),
			"the connection to the device was lost while the data was copied, and the app has the data it had"},
		// As adb ends a shell whose device it lost on the way: no word, and no status of the command.
		"the cable, without a word": {append([]adbtest.Rule{{Match: ` shell -T `, Code: 255}}, takes(newPhone, "")...),
			"the connection to the device was lost while the data was copied, and the app has the data it had"},
	} {
		f := adbtest.New(t, rules(c.own, there)...)
		res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true}, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) || res.Data {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		// Only where somebody has to look: not where all is as it was.
		if whole := !strings.Contains(c.want, "not back yet") && !strings.Contains(c.want, "does not say"); errors.As(err, new(*core.UnfinishedError)) == whole {
			t.Errorf("%s: %#v", name, err)
		}
		// What was copied is cleared away again: the app does that as it starts, and it is asked once more for that.
		if calls := f.Calls(); slices.Contains([]string{"no room on the way", "a part of it", "another answer"}, name) &&
			(!strings.Contains(calls[len(calls)-2], "force-stop") || !strings.HasSuffix(calls[len(calls)-1], "--method data")) {
			t.Errorf("%s: the copy stays there: %s", name, strings.Join(calls, "\n"))
		}
	}
}

// TestRestoreStopped ends the work while the data is copied, when nothing of it stays, and once the app has been told to
// take it, when the rest has to follow.
func TestRestoreStopped(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000"})
	there := phone{serial: newPhone, sdk: 35, there: true, packed: true}
	folder := []adbtest.Rule{{Match: ` shell if \[ -e `, Out: "done\n"}, {Match: ` shell \{ \[ -e `}, {Match: ` shell rm -rf '/sdcard/\.arm32on64-new-org\.example\.sample'; `}, {Match: ` push `},
		{Match: ` shell dumpsys package .* \| grep _EXTERNAL_STORAGE:$`}}
	for name, c := range map[string]struct {
		at   string // the call it is stopped at
		goes bool   // whether the new data is in place in the end
	}{
		"while a folder is copied":   {` push `, false},
		"while the data is copied":   {` shell -T content write `, false},
		"when the app has all of it": {`--method data-done `, true},
	} {
		own := append(slices.Clone(folder), takes(newPhone, "ok")...)
		for i := range own {
			if own[i].Match == c.at || strings.Contains(own[i].Match, c.at) {
				own[i].Wait = 400
			}
		}
		f := adbtest.New(t, rules(own, there)...)
		told := false
		ctx, stop := context.WithCancel(context.Background())
		go func() {
			for end := time.Now().Add(5 * time.Second); !f.Called(c.at) && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond)
			stop()
		}()
		cleared := false
		res, err := s.Restore(ctx, newPhone, file, core.RestoreOptions{NoApp: true, Replace: true}, func(now core.Step) {
			// The clearing away goes on to its end, for an app that has what it had.
			if now.Name == core.ClearStep {
				cleared = now.Ends && now.Keeps
			}
			// Whoever waits for the end of a stopped restore hears of it before the app may take long to answer.
			if now.Ends && !told {
				told = true
				if f.Called(`data-done`) {
					t.Errorf("%s: the app was asked to take the data before that was said", name)
				}
			}
		})
		stop()
		if c.goes {
			if err != nil || !res.Data || len(res.Folders) != 1 || !f.Called(` shell if \[ -e `) || !f.Called(`content insert .*framerate`) || cleared {
				t.Errorf("%s: %+v, %v", name, res, err)
			}
			continue
		}
		if !errors.Is(err, context.Canceled) || f.Called(`data-done| shell if \[ -e `) || !f.Called(` shell rm -rf '/sdcard/\.arm32on64-new-`) {
			t.Errorf("%s: %v\n%s", name, err, strings.Join(f.Calls(), "\n"))
		}
		if !cleared {
			t.Errorf("%s: whoever waits does not hear that the copy is cleared away", name)
		}
		// A copy cut off on its way is looked for again until nothing more of it comes; one that was whole is not.
		if looks := f.Called(` shell rm -rf '/sdcard/\.arm32on64-new-.* while \[ \$i -lt 12 \]`); looks != (c.at == ` push `) {
			t.Errorf("%s: the copy is looked for again: %t", name, looks)
		}
	}
}

// TestPlaceFolders runs the commands that a phone's shell gets, with this computer's: an app's own folder replaces the one
// that is there, and another's files go into it, also where neither has one yet.
func TestPlaceFolders(t *testing.T) {
	sh := phoneShell(t)
	for name, c := range map[string]struct {
		own   bool
		there map[string]string // the files in the folder before; nil for no folder
		want  string
	}{
		"its own, over one":    {true, map[string]string{"old": "o", "a b": "old"}, "a b=new,d/e/f=new,d/g=new,.h=new"},
		"its own, the first":   {true, nil, "a b=new,d/e/f=new,d/g=new,.h=new"},
		"another's, over one":  {false, map[string]string{"old": "o", "a b": "old", "d/e/f": "old", "d/z": "old"}, "a b=new,d/e/f=new,d/g=new,d/z=old,old=o,.h=new"},
		"another's, the first": {false, nil, "a b=new,d/e/f=new,d/g=new,.h=new"},
	} {
		top := t.TempDir()
		f := staged{name: "it's a game", own: c.own, live: top + "/it's a game", fresh: top + "/.arm32on64-new-it's a game", old: top + "/.arm32on64-old-it's a game"}
		for file, text := range c.there {
			writeFile(t, filepath.Join(f.live, file), []byte(text))
		}
		for _, file := range []string{"a b", "d/e/f", "d/g", ".h"} {
			writeFile(t, filepath.Join(f.fresh, file), []byte("new"))
		}
		out, err := exec.Command(sh, "-c", f.place()+" && echo done").CombinedOutput()
		if err != nil || string(out) != "done\n" {
			t.Errorf("%s: %v, %s", name, err, out)
		}
		var got []string
		filepath.WalkDir(f.live, func(p string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				rel, _ := filepath.Rel(f.live, p)
				text, _ := os.ReadFile(p)
				got = append(got, filepath.ToSlash(rel)+"="+string(text))
			}
			return err
		})
		want := strings.Split(c.want, ",")
		slices.Sort(want)
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
		// Nothing is left beside it.
		if left, _ := os.ReadDir(top); len(left) != 1 {
			t.Errorf("%s: left %v", name, left)
		}
	}
}

// TestACutCopyIsClearedOnceItSettles has the device go on writing a copy for a while after the copy was removed, as it
// writes what adb's server had taken of one that was cut off on its way: the copy is gone once that has ended, nothing of
// it is written meanwhile, and a copy that was whole is removed without waiting.
func TestACutCopyIsClearedOnceItSettles(t *testing.T) {
	sh := phoneShell(t)
	top := t.TempDir()
	f := stage(top, "it's a game", true)
	writeFile(t, filepath.Join(f.live, "save"), []byte("old"))
	writeFile(t, filepath.Join(f.fresh, "first"), nil)
	// The device's writes: a file every tenth of a second for four seconds, wherever the folder went, longer than the
	// first time round waits.
	var writer sync.WaitGroup
	wrote := 0
	writer.Go(func() {
		for i := range 40 {
			if os.MkdirAll(filepath.Join(f.fresh, "bulk"), 0o700) == nil && os.WriteFile(filepath.Join(f.fresh, "bulk", fmt.Sprint(i)), []byte("late"), 0o600) == nil {
				wrote++
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	time.Sleep(50 * time.Millisecond)
	began := time.Now()
	out, err := exec.Command(sh, "-c", dropping([]staged{f}, &f)).CombinedOutput()
	took := time.Since(began)
	writer.Wait()
	if err != nil || len(out) > 0 {
		t.Errorf("%v, %s", err, out)
	}
	// Gone, also after the last write, which was kept out for most of the time.
	if _, err := os.Stat(f.fresh); !errors.Is(err, fs.ErrNotExist) || took < 9*time.Second || took > 20*time.Second || wrote > 25 {
		t.Errorf("after %v, with %d of 40 writes: %v", took, wrote, err)
	}
	if fileText(filepath.Join(f.live, "save")) != "old" {
		t.Errorf("the folder in its place changed")
	}
	// A folder that the device made again before the file could take its place, as an rm that it beats leaves one.
	rm, err := exec.LookPath("rm")
	if err != nil {
		t.Fatal(err)
	}
	bin, count := t.TempDir(), filepath.Join(t.TempDir(), "count")
	writeFile(t, count, []byte("0"))
	script := "#!/bin/sh\nn=$(($(cat \"$COUNT\") + 1)); echo $n > \"$COUNT\"\n[ $n -gt 4 ] || { echo 'rm: bulk: Directory not empty' >&2; exit 1; }\nexec " + rm + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "rm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.fresh, "bulk", "late"), nil)
	cmd := exec.Command(sh, "-c", dropping([]staged{f}, &f))
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "COUNT="+count)
	if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "create") {
		t.Errorf("beaten by the device: %v, %s", err, out)
	}
	if _, err := os.Stat(f.fresh); !errors.Is(err, fs.ErrNotExist) || fileText(count) != "6\n" {
		t.Errorf("beaten by the device, after %s rm: %v", fileText(count), err)
	}
	writeFile(t, filepath.Join(f.fresh, "whole"), nil)
	began = time.Now()
	if out, err := exec.Command(sh, "-c", dropping([]staged{f}, nil)).CombinedOutput(); err != nil || time.Since(began) > time.Second {
		t.Errorf("a whole copy: %v, %s, after %v", err, out, time.Since(began))
	}
	if _, err := os.Stat(f.fresh); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a whole copy stays: %v", err)
	}
}

// TestARestoreClearsWhatAnEarlierOneLeft has a restore begin where one before it was cut off: a copy of the app's own
// folder that this backup has none of goes, an old folder that was set aside comes back, and the folders on their way get
// an empty place.
func TestARestoreClearsWhatAnEarlierOneLeft(t *testing.T) {
	sh := phoneShell(t)
	top := t.TempDir()
	going := []staged{stage(top, movedApp, true), stage(top, "games/example", false)}
	others := ownStages(top, movedApp, going)
	if len(others) != 2 || others[0].name != "."+movedApp || others[1].name != "Android/media/"+movedApp {
		t.Fatalf("the app's own places: %+v", others)
	}
	writeFile(t, filepath.Join(going[0].fresh, "half"), nil)
	writeFile(t, filepath.Join(going[0].old, "save"), []byte("set aside"))
	writeFile(t, filepath.Join(others[1].fresh, "left"), nil)
	writeFile(t, filepath.Join(others[0].live, "save"), []byte("kept"))
	if out, err := exec.Command(sh, "-c", prepare(going, others)).CombinedOutput(); err != nil {
		t.Fatalf("%v, %s", err, out)
	}
	if fileText(filepath.Join(going[0].live, "save")) != "set aside" || fileText(filepath.Join(others[0].live, "save")) != "kept" {
		t.Errorf("the old folders are not in their places")
	}
	for _, f := range append(going, others...) {
		inside, _ := os.ReadDir(f.fresh)
		_, old := os.Stat(f.old)
		_, made := os.Stat(f.fresh)
		if len(inside) > 0 || !errors.Is(old, fs.ErrNotExist) || (made == nil) != slices.Contains(going, f) {
			t.Errorf("%s: the copy has %v, made %v, the old one %v", f.name, inside, made, old)
		}
	}
}

// TestRenamesGiveNamesBack runs what the device's shell is told to do for a folder that came under stand-ins: each file and
// folder has its name again, those in a folder of a stand-in too, and a second run changes nothing.
func TestRenamesGiveNamesBack(t *testing.T) {
	sh := phoneShell(t)
	fresh := filepath.Join(t.TempDir(), "new one's")
	for _, name := range []string{"arm32on64-1/arm32on64-2/y", "arm32on64-1/x", "arm32on64-0", "plain"} {
		writeFile(t, filepath.Join(fresh, filepath.FromSlash(name)), []byte(name))
	}
	renames := [][2]string{{"arm32on64-1/arm32on64-2", "arm32on64-1/deep:er"}, {"arm32on64-0", "what?.txt"}, {"arm32on64-1", "odd?"}}
	for range 2 {
		for _, cmd := range renaming(fresh, renames) {
			if out, err := exec.Command(sh, "-c", cmd).CombinedOutput(); err != nil {
				t.Fatalf("%v, %s", err, out)
			}
		}
	}
	for name, was := range map[string]string{"odd?/deep:er/y": "arm32on64-1/arm32on64-2/y", "odd?/x": "arm32on64-1/x", "what?.txt": "arm32on64-0", "plain": "plain"} {
		if got := fileText(filepath.Join(fresh, filepath.FromSlash(name))); got != was {
			t.Errorf("%s has %q", name, got)
		}
	}
	// Many go in several commands, none longer than adb of Android 7 takes.
	var many [][2]string
	for i := range 200 {
		many = append(many, [2]string{fmt.Sprintf("arm32on64-%d", i), fmt.Sprintf("name %d?", i)})
	}
	if cmds := renaming(fresh, many); len(cmds) < 2 || slices.ContainsFunc(cmds, func(c string) bool { return len(c) > 4000 }) {
		t.Errorf("%d commands", len(cmds))
	}
}

// TestPlaceFoldersGoesOn cuts the commands off at each of their moves, as a shared storage that goes away does, and runs
// them once more: everything is in its place then, and a person's old files were never gone without the new ones.
func TestPlaceFoldersGoesOn(t *testing.T) {
	sh := phoneShell(t)
	mv, err := exec.LookPath("mv")
	if err != nil {
		t.Fatal(err)
	}
	// An mv that fails from the one whose number is in FROM on, as all of them do while the storage is away, or that one alone.
	bin := t.TempDir()
	script := "#!/bin/sh\nn=$(($(cat \"$COUNT\") + 1)); echo $n > \"$COUNT\"\n" +
		"if [ $n = $FROM ] || { [ $n -gt $FROM ] && [ $ALL = 1 ]; }; then echo 'mv: Permission denied' >&2; exit 1; fi\nexec " + mv + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "mv"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, own := range []bool{true, false} {
		for _, all := range []string{"0", "1"} {
			for from := 1; ; from++ {
				top := t.TempDir()
				when := fmt.Sprintf("own %t, from move %d, all %s", own, from, all)
				f := staged{name: "game", own: own, live: top + "/game", fresh: top + "/.arm32on64-new-game", old: top + "/.arm32on64-old-game"}
				writeFile(t, filepath.Join(f.live, "save"), []byte("old"))
				writeFile(t, filepath.Join(f.live, "d", "save"), []byte("old"))
				for i := range 250 {
					writeFile(t, filepath.Join(f.fresh, "d", fmt.Sprint(i)), []byte("new"))
				}
				writeFile(t, filepath.Join(f.fresh, "save"), []byte("new"))
				writeFile(t, filepath.Join(f.fresh, "d", "save"), []byte("new"))
				count := filepath.Join(t.TempDir(), "count")
				writeFile(t, count, []byte("0"))
				cmd := exec.Command(sh, "-c", f.place()+" && echo done")
				cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "COUNT="+count, fmt.Sprint("FROM=", from), "ALL="+all)
				out, _ := cmd.CombinedOutput()
				if cut := strings.Contains(string(out), "denied"); cut == strings.Contains(string(out), "done") {
					t.Errorf("%s: it says %s", when, out)
				} else if !cut {
					// More moves than there are.
					if from < 3 {
						t.Errorf("only %d moves", from-1)
					}
					break
				}
				if own {
					// One of the two is whole, in its place or beside it.
					if a, b := fileText(filepath.Join(f.live, "save")), fileText(filepath.Join(f.old, "save")); a != "old" && a != "new" && b != "old" {
						t.Errorf("%s: the save is %q, and the one set aside %q", when, a, b)
					}
				}
				if out, err := exec.Command(sh, "-c", f.place()+" && echo done").CombinedOutput(); err != nil || string(out) != "done\n" {
					t.Errorf("%s: once more: %v, %s", when, err, out)
				}
				files, _ := os.ReadDir(filepath.Join(f.live, "d"))
				if left, _ := os.ReadDir(top); len(left) != 1 || len(files) != 251 || fileText(filepath.Join(f.live, "save")) != "new" || fileText(filepath.Join(f.live, "d", "save")) != "new" {
					t.Errorf("%s: %d files, and beside it %v", when, len(files), left)
				}
			}
		}
	}
	// A storage that is not there is no folder that is done, and neither is a file that was not seen: a link to nothing is one.
	// Nothing can be below a file.
	away := filepath.Join(t.TempDir(), "file")
	writeFile(t, away, nil)
	for _, own := range []bool{true, false} {
		f := staged{own: own, live: away + "/game", fresh: away + "/new", old: away + "/old"}
		if out, _ := exec.Command(sh, "-c", f.place()+" && echo done").CombinedOutput(); strings.Contains(string(out), "done") {
			t.Errorf("own %t, nowhere: %s", own, out)
		}
	}
	top := t.TempDir()
	f := staged{live: top + "/game", fresh: top + "/new"}
	writeFile(t, filepath.Join(f.fresh, "save"), []byte("new"))
	if err := os.Symlink("nothing", filepath.Join(f.fresh, "unseen")); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command(sh, "-c", f.place()+" && echo done").CombinedOutput()
	if _, err := os.Lstat(filepath.Join(f.fresh, "unseen")); err != nil || strings.Contains(string(out), "done") {
		t.Errorf("with a file that was passed over: %v, %s", err, out)
	}
}

// fileText is what is in a file, "" for none.
func fileText(name string) string {
	text, _ := os.ReadFile(name)
	return string(text)
}

// TestAFolderThatIsCutOff has the shared storage go away while a folder goes in its place: it goes on when the storage is
// back, and one that stays away is told also to a person who pressed ctrl+c, as the app has its new data by then.
func TestAFolderThatIsCutOff(t *testing.T) {
	s, dir := mover(t)
	was := placeTime
	placeTime = time.Millisecond
	t.Cleanup(func() { placeTime = was })
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000"})
	for _, times := range []int{placeTries - 1, placeTries} {
		own := append([]adbtest.Rule{
			{Match: ` shell if \[ -e `, Err: "mv: bad '/sdcard/x': Permission denied\n", Code: 1, Times: times}, {Match: ` shell if \[ -e `, Out: "done\n"},
			{Match: ` shell \{ \[ -e `}, {Match: ` shell rm -rf `}, {Match: ` push `}, {Match: ` shell dumpsys package .* \| grep _EXTERNAL_STORAGE:$`},
		}, takes(newPhone, "ok")...)
		f := adbtest.New(t, rules(own, phone{serial: newPhone, sdk: 35, there: true, packed: true})...)
		res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true}, nil)
		if times < placeTries {
			if err != nil || len(res.Folders) != 1 {
				t.Errorf("back after %d times: %+v, %v", times, res, err)
			}
			continue
		}
		if !errors.As(err, new(*core.UnfinishedError)) || !strings.Contains(err.Error(), "the data inside the app is in place, and not all of its folders are, so run this again: copying the folder "+movedApp) {
			t.Errorf("away for good: %v", err)
		}
		if !f.Called(` shell rm -rf '/sdcard/\.arm32on64-new-org\.example\.sample'; \{ \[ -e `) {
			t.Errorf("the copy stays there:\n%s", strings.Join(f.Calls(), "\n"))
		}
	}
}

// TestAFolderWhoseDeviceGoesAway has the device leave while a folder is copied, in the words adb has for a copy that gets
// no answer: the person is told what happened and what to do.
func TestAFolderWhoseDeviceGoesAway(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000"})
	own := append([]adbtest.Rule{
		{Match: ` shell \{ \[ -e `}, {Match: ` shell rm -rf `},
		{Match: ` push `, Err: "adb: error: failed to read copy response: EOF\nadb: error: failed to read copy response: EOF\n[ 25%] /sdcard/.arm32on64-new-org.example.sample/./scores: 100%\n", Code: 1},
	}, takes(newPhone, "ok")...)
	adbtest.New(t, rules(own, phone{serial: newPhone, sdk: 35, there: true, packed: true})...)
	_, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true}, nil)
	if err == nil || err.Error() != "the connection to the device was lost while the folder "+movedApp+" was copied, and the app has the data it had: connect it again, then run this again" {
		t.Errorf("%v", err)
	}
}

// TestAFolderWhoseStorageGoesAway has the shared storage go away while a folder is copied, as it does when the part of
// Android behind it ends: the copy begins again once it is back, and one that stays away is told as that.
func TestAFolderWhoseStorageGoesAway(t *testing.T) {
	s, dir := mover(t)
	was := placeTime
	placeTime = time.Millisecond
	t.Cleanup(func() { placeTime = was })
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000"})
	const away = "adb: error: failed to copy 'scores' to '/sdcard/.arm32on64-new-org.example.sample/./scores': remote couldn't create file: Software caused connection abort\n" +
		"adb: error: failed to read copy response: EOF\n"
	for _, times := range []int{placeTries - 1, placeTries} {
		own := append([]adbtest.Rule{
			{Match: ` push `, Err: away, Code: 1, Times: times}, {Match: ` push `},
			{Match: ` shell if \[ -e `, Out: "done\n"}, {Match: ` shell \{ \[ -e `}, {Match: ` shell rm -rf `}, {Match: ` shell dumpsys package .* \| grep _EXTERNAL_STORAGE:$`},
		}, takes(newPhone, "ok")...)
		f := adbtest.New(t, rules(own, phone{serial: newPhone, sdk: 35, there: true, packed: true})...)
		res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true}, nil)
		pushes := len(slices.DeleteFunc(f.Calls(), func(c string) bool { return !strings.Contains(c, " push ") }))
		if times < placeTries {
			if err != nil || len(res.Folders) != 1 || pushes != times+1 {
				t.Errorf("back after %d times: %+v, %v, %d copies", times, res, err, pushes)
			}
			continue
		}
		if err == nil || err.Error() != "the device's shared storage was away while the folder "+movedApp+" was copied, and the app has the data it had: run this again" ||
			pushes != placeTries || f.Called(`shell -T`) {
			t.Errorf("away for good: %v, %d copies", err, pushes)
		}
	}
}

// TestADeviceThatGoesAwayWhileTheDataIsCopied has the device leave in the middle of the copy of the data: one that is back
// soon has the app's copy and the folder's cleared away, and of one that is not, the error says where the folder's copy
// stays.
func TestADeviceThatGoesAwayWhileTheDataIsCopied(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000"})
	const gone = "adb: device '" + newPhone + "' not found\n"
	for _, back := range []bool{true, false} {
		own := append([]adbtest.Rule{
			{Match: ` shell -T content write `, Code: 255},
			// The app is stopped before the copy, and then not, as the device is away.
			{Match: ` shell am force-stop --user current `, Times: 1}, {Match: ` shell am force-stop --user current `, Err: gone, Code: 1, Times: 2},
			{Match: ` shell \{ \[ -e `}, {Match: ` push `}, {Match: ` shell dumpsys package .* \| grep _EXTERNAL_STORAGE:$`},
		}, takes(newPhone, "ok")...)
		// Back at the first look, or never.
		answer := adbtest.Rule{Match: ` shell (true|rm -rf .*)$`}
		if !back {
			answer.Err, answer.Code = gone, 1
		}
		own = append([]adbtest.Rule{answer}, own...)
		f := adbtest.New(t, rules(own, phone{serial: newPhone, sdk: 35, there: true, packed: true})...)
		_, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true}, nil)
		lost := "the connection to the device was lost while the data was copied, and the app has the data it had: connect it again, then run this again"
		if back {
			// Once back: stopped, asked, which clears the app's copy, and the folder's copy removed.
			calls := f.Calls()
			write := slices.IndexFunc(calls, func(c string) bool { return strings.Contains(c, "content write") })
			after := strings.Join(calls[write+1:], "\n")
			if err == nil || err.Error() != lost || !strings.Contains(after, " shell true") || !regexp.MustCompile(`(?s)force-stop.*force-stop.*--method data.*rm -rf '/sdcard/\.arm32on64-new-`).MatchString(after) {
				t.Errorf("back: %v\n%s", err, after)
			}
			continue
		}
		want := lost + "; the copy of its folder stays on the device, in the hidden folder .arm32on64-new-" + movedApp + ", until the next restore of the app clears it away"
		if err == nil || err.Error() != want {
			t.Errorf("away: %v", err)
		}
	}
}

// TestRestoreGivesTheStorageItsFoldersNeed has an app that is there without the shared storage get it, before the data
// starts it anew, and one that has it, or never asks for it, left as it is.
func TestRestoreGivesTheStorageItsFoldersNeed(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000"})
	const asks = "        android.permission.READ_EXTERNAL_STORAGE: granted=%[1]s, flags=[ USER_SENSITIVE_WHEN_GRANTED]\n" +
		"        android.permission.WRITE_EXTERNAL_STORAGE: granted=%[1]s, flags=[ USER_SENSITIVE_WHEN_GRANTED]\n"
	for has, want := range map[string]bool{fmt.Sprintf(asks, "false"): true, fmt.Sprintf(asks, "true"): false, "": false} {
		own := append([]adbtest.Rule{
			{Match: ` shell dumpsys package .* \| grep _EXTERNAL_STORAGE:$`, Out: has}, {Match: ` shell pm grant --user .* android\.permission\.(READ|WRITE)_EXTERNAL_STORAGE$`},
			{Match: ` shell if \[ -e `, Out: "done\n"}, {Match: ` shell \{ \[ -e `}, {Match: ` push `},
		}, takes(newPhone, "ok")...)
		f := adbtest.New(t, rules(own, phone{serial: newPhone, sdk: 35, there: true, packed: true})...)
		res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true}, nil)
		if err != nil || res.Storage != want || f.Called(`pm grant .*READ_E`) != want || f.Called(`pm grant .*WRITE_E`) != want {
			t.Errorf("%q: %+v, %v", has, res.Storage, err)
		}
		grant, starts := slices.IndexFunc(f.Calls(), func(c string) bool { return strings.Contains(c, "pm grant") }),
			slices.IndexFunc(f.Calls(), func(c string) bool { return strings.Contains(c, "force-stop") })
		if want && grant > starts {
			t.Errorf("the access came after the app was started anew:\n%s", strings.Join(f.Calls(), "\n"))
		}
	}
}

// TestAFolderThatFindsNoRoom has the copy that was begun gone from the phone again, and the app's own folder left alone.
func TestAFolderThatFindsNoRoom(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, true, map[string]string{movedApp + "/scores": "1000"})
	const fresh = `'/sdcard/\.arm32on64-new-org\.example\.sample'`
	own := append([]adbtest.Rule{
		{Match: ` shell \{ \[ -e `}, {Match: ` shell rm -rf ` + fresh + `; `},
		{Match: ` push `, Err: "adb: error: failed to copy 'scores' to '/sdcard/scores': remote write failed: No space left on device\n", Code: 1},
	}, takes(newPhone, "ok")...)
	f := adbtest.New(t, rules(own, phone{serial: newPhone, sdk: 35, there: true, packed: true})...)
	_, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true}, nil)
	if err == nil || !strings.Contains(err.Error(), "copying the folder "+movedApp+": the device has no room left") {
		t.Errorf("%v", err)
	}
	calls := f.Calls()
	// The data inside the app was not touched yet either.
	if last := calls[len(calls)-1]; !strings.Contains(last, "rm -rf") || f.Called(` shell if \[ -e |shell -T`) {
		t.Errorf("the last call is %s in\n%s", last, strings.Join(calls, "\n"))
	}
}

// TestRestoreBeginsACopyThatStandsStillAgain feeds the data a second time when the first copy takes nothing.
func TestRestoreBeginsACopyThatStandsStillAgain(t *testing.T) {
	s, dir := mover(t)
	was := stallTime
	stallTime = 300 * time.Millisecond
	t.Cleanup(func() { stallTime = was })
	own := takes(newPhone, "ok")
	own[0].Stall = 1
	f := adbtest.New(t, rules(own, phone{serial: newPhone, sdk: 35, there: true, packed: true})...)
	res, err := s.Restore(context.Background(), newPhone, made(t, dir, 7, true, nil), core.RestoreOptions{NoApp: true, Replace: true}, nil)
	if err != nil || !res.Data || len(f.Stdin()) == 0 {
		t.Errorf("%+v, %v", res, err)
	}
}

// TestRestoreSaysWhatItPutInPlace restores a backup that says of itself that it has data, and has none: nothing is said to
// have been put in place, nor does the backup count what it claims.
func TestRestoreSaysWhatItPutInPlace(t *testing.T) {
	s, dir := mover(t)
	file := filepath.Join(dir, "says.backup.zip")
	out, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(out)
	meta, _ := z.Create(backup.MetaName)
	meta.Write([]byte(`{"format": 1, "package": "` + movedApp + `", "version_code": 7, "app": false, "files": 2, "bytes": 80}`))
	if err := z.Close(); err != nil || out.Close() != nil {
		t.Fatal(err)
	}
	adbtest.New(t, rules(nil, phone{serial: newPhone, sdk: 35, there: true, packed: true, data: "Result: Bundle[{files=0, bytes=0, room=900000000}]\n"})...)
	res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{Replace: true}, nil)
	if err != nil || res.Data || res.Files != 0 || res.Bytes != 0 || res.Saved.Files != 0 || res.Saved.Bytes != 0 {
		t.Errorf("%+v, %v", res, err)
	}
}

// TestRestoreOfFoldersThatAreNotTheApps restores a backup that someone else made, with the camera's folder and the
// downloads in it beside the app's own: those stay in the backup and are named, also where they have files on the device,
// and go there only when they are named to.
func TestRestoreOfFoldersThatAreNotTheApps(t *testing.T) {
	s, dir := mover(t)
	file := made(t, dir, 7, false, map[string]string{movedApp + "/scores": "1000", "DCIM/Camera/IMG_0001.jpg": "not a photo", "Download/planted.apk": "x"})
	for _, named := range [][]string{nil, {"DCIM"}} {
		own := append([]adbtest.Rule{
			{Match: ` shell if \[ -e `, Out: "done\n"}, {Match: ` shell \{ \[ -e `}, {Match: ` shell m\(\) `, Out: "done\n"}, {Match: ` push `},
			{Match: ` shell dumpsys package .* \| grep _EXTERNAL_STORAGE:$`},
		}, takes(newPhone, "ok")...)
		f := adbtest.New(t, rules(own, phone{serial: newPhone, sdk: 35, there: true, packed: true, used: "/DCIM/\n/Download/\n"})...)
		res, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true, Replace: true, Folders: named}, nil)
		if err != nil {
			t.Fatalf("%v: %v", named, err)
		}
		pushed := slices.DeleteFunc(f.Calls(), func(c string) bool { return !strings.Contains(c, " push ") })
		if named == nil {
			if len(pushed) != 1 || !strings.HasSuffix(pushed[0], "/sdcard/.arm32on64-new-"+movedApp+"/") || !slices.Equal(res.Folders, []string{movedApp}) ||
				len(res.Notes) != 2 || !strings.HasPrefix(res.Notes[0], "the folder DCIM of the shared storage stayed in the backup, as it is not the app's own by its name") ||
				f.Called(` m\(\) `) {
				t.Errorf("as it came: %+v\n%s", res, strings.Join(f.Calls(), "\n"))
			}
			continue
		}
		if len(pushed) != 2 || !slices.Contains(res.Folders, "DCIM") || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "Download") {
			t.Errorf("with DCIM named: %+v\n%s", res, strings.Join(f.Calls(), "\n"))
		}
	}
	// Without leave to replace, a folder that is not the app's and has files is asked about in those words, and one that
	// stays in the backup is not.
	adbtest.New(t, rules(nil, phone{serial: newPhone, sdk: 35, there: true, packed: true, data: "Result: Bundle[{files=0, bytes=0, room=900000000}]\n", used: "/DCIM/\n/Download/\n"})...)
	if _, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{NoApp: true}, nil); errors.As(err, new(*core.HasDataError)) {
		t.Errorf("as it came, with files in the camera's folder: %v", err)
	}
}

// TestRestoreOfAForeignFolder refuses a backup whose folder leads out of the shared storage, whoever wrote it.
func TestRestoreOfAForeignFolder(t *testing.T) {
	s, dir := mover(t)
	file := filepath.Join(dir, "odd.backup.zip")
	w, err := backup.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(core.Saved{Package: movedApp, VersionCode: 7, Folders: []string{"../../data/local/tmp"}}); err != nil {
		t.Fatal(err)
	}
	f := adbtest.New(t, rules(nil, phone{serial: newPhone, sdk: 35, there: true, packed: true})...)
	if _, err := s.Restore(context.Background(), newPhone, file, core.RestoreOptions{Replace: true}, nil); err == nil || !strings.Contains(err.Error(), "no folder of the shared storage") {
		t.Errorf("%v", err)
	}
	if f.Called(`push|mkdir|rm -rf`) {
		t.Errorf("calls: %q", f.Calls())
	}
}

// TestMove takes the app over in one go, and leaves no backup behind when that went well and nobody asked for one.
func TestMove(t *testing.T) {
	s, dir := mover(t)
	old := phone{serial: oldPhone, sdk: 30, supports: true, there: true, apks: []string{sampleFile(dir)}}
	// A newer version there already: the install is the restore's, which has a test of its own.
	next := phone{serial: newPhone, sdk: 35, there: true, packed: true, version: 8}
	give := adbtest.Rule{Match: ` bu backup `, File: androidBackup(t, dir, "f/save", "level 3")}
	f := adbtest.New(t, rules(append(takes(newPhone, "ok"), give), old, next)...)
	res, err := s.Move(context.Background(), oldPhone, newPhone, movedApp, core.MoveOptions{Replace: true}, nil)
	if err != nil || res.From != oldPhone || res.Serial != newPhone || !res.Data || res.Kept != "" || res.Saved.Files != 1 {
		t.Errorf("%+v, %v", res, err)
	}
	if left, _ := os.ReadDir("."); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	// The app stays on the old phone as it is.
	if f.Called(`^-s ` + oldPhone + ` (install|shell -T|shell .*(force-stop --user|pm clear))`) {
		t.Errorf("calls: %q", f.Calls())
	}
	adbtest.New(t, rules(append(takes(newPhone, "ok"), give), old, next)...)
	if res, err := s.Move(context.Background(), oldPhone, newPhone, movedApp, core.MoveOptions{Replace: true, Keep: "kept.backup.zip"}, nil); err != nil || res.Kept != "kept.backup.zip" {
		t.Errorf("kept as asked: %+v, %v", res, err)
	} else if _, err := os.Stat("kept.backup.zip"); err != nil {
		t.Error(err)
	}
}

// TestMoveThatFailsHalfway keeps the backup, which the old phone's person has allowed already, and says where it is.
func TestMoveThatFailsHalfway(t *testing.T) {
	s, dir := mover(t)
	old := phone{serial: oldPhone, sdk: 30, supports: true, there: true, apks: []string{sampleFile(dir)}}
	next := phone{serial: newPhone, sdk: 35}
	own := []adbtest.Rule{{Match: ` bu backup `, File: androidBackup(t, dir, "f/save", "level 3")},
		{Match: ` install`, Err: "adb: failed to install x.apk: Failure [INSTALL_FAILED_INSUFFICIENT_STORAGE]\n", Code: 1}}
	adbtest.New(t, rules(own, old, next)...)
	res, err := s.Move(context.Background(), oldPhone, newPhone, movedApp, core.MoveOptions{}, nil)
	if err == nil || res.Kept == "" || !strings.Contains(err.Error(), "goes on from there") || !strings.Contains(err.Error(), res.Kept) {
		t.Fatalf("%+v, %v", res, err)
	}
	b, err := backup.Open(res.Kept)
	if err != nil || !b.HasData() || !b.App {
		t.Fatalf("the backup: %v", err)
	}
	b.Close()
}

// TestMoveAsksBeforeAnythingElse stops for data on the new phone before the person has to do anything on the old one.
func TestMoveAsksBeforeAnythingElse(t *testing.T) {
	s, dir := mover(t)
	old := phone{serial: oldPhone, sdk: 30, supports: true, there: true, apks: []string{sampleFile(dir)}}
	next := phone{serial: newPhone, sdk: 35, there: true, packed: true, data: "Result: Bundle[{files=12, bytes=3400, room=900000000}]\n"}
	f := adbtest.New(t, rules(nil, old, next)...)
	_, err := s.Move(context.Background(), oldPhone, newPhone, movedApp, core.MoveOptions{}, nil)
	var has *core.HasDataError
	if !errors.As(err, &has) || has.Serial != newPhone || len(changes(f)) != 0 {
		t.Errorf("%v, changed %q", err, changes(f))
	}
	if _, err := s.Move(context.Background(), oldPhone, oldPhone, movedApp, core.MoveOptions{}, nil); err == nil || !strings.Contains(err.Error(), "both the old and the new device") {
		t.Errorf("one phone: %v", err)
	}
}

// TestRefresh packs an app anew from what is on the phone, over itself, and touches none of its data.
func TestRefresh(t *testing.T) {
	s, dir := mover(t)
	packed := packedFile(t, s, dir)
	there := phone{serial: newPhone, sdk: 35, there: true, packed: true, apks: []string{packed}}
	f := adbtest.New(t, rules(nil, there)...)
	res, err := s.Refresh(context.Background(), newPhone, movedApp, core.Settings{core.KeyStats: "on"}, nil)
	if err != nil || !res.Updated || res.Serial != newPhone || res.Pack.NewKey != "" {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := changes(f); len(got) != 1 || !strings.Contains(got[0], " install ") {
		t.Errorf("changed: %q", got)
	}
	plain, none := there, there
	plain.packed, none.there = false, false
	for want, p := range map[string]phone{"was not packed by arm32on64": plain, "is not installed on": none} {
		f := adbtest.New(t, rules(nil, p)...)
		if _, err := s.Refresh(context.Background(), newPhone, movedApp, nil, nil); err == nil || !strings.Contains(err.Error(), want) || len(changes(f)) != 0 {
			t.Errorf("%v, want %q; changed %q", err, want, changes(f))
		}
	}
}
