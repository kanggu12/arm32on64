package live

import (
	"archive/zip"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
)

// noProviderOut is what the content tool prints for an app whose process ended before its
// providers were up, with status 0.
const noProviderOut = "Error while accessing provider:org.example.app.arm32on64\n" +
	"java.lang.IllegalStateException: Could not find provider: org.example.app.arm32on64\n" +
	"\tat com.android.commands.content.Content$Command.execute(Content.java:521)\n"

// crashOut is logcat with user IDs, as Android 11 and 14 print them: the app's own lines,
// and another packed app's under the same tags.
const crashOut = `--------- beginning of main
12-13 14:56:47.955 10168  5641  5641 I arm32   : arm32: settings: all defaults
12-13 14:56:48.120 10169  5702  5702 I arm32   : arm32: another app's line
--------- beginning of crash
12-13 14:56:53.054 10168: 5641  5641 E AndroidRuntime: FATAL EXCEPTION: main
12-13 14:56:53.054 1010168  5641  5641 E AndroidRuntime: java.lang.ClassNotFoundException: org.example.app.App
12-13 14:56:54.000 10169  5702  5702 E AndroidRuntime: another app's crash
`

// silentRules are a device whose org.example.app stops when it starts.
func silentRules() []adbtest.Rule {
	return append([]adbtest.Rule{
		{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.(app|plain)\.arm32on64/`, Err: noProviderOut},
		// Android 11 and later keep the folder from the shell.
		{Match: `^-s emulator-5554 pull`, Err: "adb: error: failed to stat remote object: Permission denied", Code: 1},
		{Match: `shell logcat .*-v uid`, Out: crashOut},
		{Match: `shell cat '/data/app/~~AbCdEf==/org\.example\.app-GhIjKl=='/lib/\*/libarm32on64-settings\.so$`,
			Out: "# app: Example App\n# packer: 0.1.0\n# runtime: 0.1.0\n# engine: native\nhud=on\n"},
		{Match: `shell cat .*libarm32on64-settings\.so$`, Err: "cat: No such file or directory", Code: 1},
		{Match: `shell dumpsys package org\.example\.plain$`, Out: "Packages:\n    userId=10170\n    versionName=1.0\n"},
	}, deviceRules(appSettingsOut)...)
}

// reportFiles reads the texts of a report by their names.
func reportFiles(t *testing.T, path string) map[string]string {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	files := map[string]string{}
	for _, e := range z.File {
		r, err := e.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(r)
		r.Close()
		files[e.Name] = string(data)
	}
	return files
}

// TestSilentAppListed lists an app that stops when it starts with what is wrong, beside
// the others.
func TestSilentAppListed(t *testing.T) {
	adbtest.New(t, silentRules()...)
	apps, err := New(Options{}).List(context.Background(), "emulator-5554")
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 2 || apps[1].Package != "org.example.native" || apps[1].Problem != "" ||
		apps[0].Package != "org.example.app" || apps[0].VersionName != "2.1" || !strings.Contains(apps[0].Problem, "stops when it starts") ||
		// What packing wrote beside its libraries says what it is.
		apps[0].Label != "Example App" || apps[0].RuntimeVersion != "0.1.0" || apps[0].Engine != "native" {
		t.Fatalf("%+v", apps)
	}
	// A device that goes away in the middle has no list: half of one would pass for all.
	adbtest.New(t, append([]adbtest.Rule{{Match: `shell content query`, Err: "adb: device 'emulator-5554' not found", Code: 1}},
		deviceRules(appSettingsOut)...)...)
	if apps, err := New(Options{}).List(context.Background(), "emulator-5554"); err == nil {
		t.Fatalf("a device that went away lists %+v", apps)
	}
}

// TestSilentAppReport makes a report of an app that stops when it starts, with Android's
// words about the crash and no other app's lines, and refuses an app that was not packed.
func TestSilentAppReport(t *testing.T) {
	f := adbtest.New(t, silentRules()...)
	out, err := New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", t.TempDir())
	if err != nil {
		t.Fatalf("%v\n%q", err, f.Calls())
	}
	files := reportFiles(t, out)
	if sum := files["summary.txt"]; !strings.Contains(sum, "settings: not read, as the app does not answer") ||
		!strings.Contains(sum, "app: org.example.app 2.1, packed by 0.1.0, runtime 0.1.0") || strings.Contains(sum, "has not run") {
		t.Errorf("summary %q", sum)
	}
	// Both ways Android writes a user ID, and the app's in a work profile.
	log := files["logcat.txt"]
	if strings.Count(log, "\n") != 3 || !strings.Contains(log, "ClassNotFoundException") || strings.Contains(log, "another app") {
		t.Errorf("logcat %q", log)
	}
	if _, err := New(Options{}).Report(context.Background(), "emulator-5554", "org.example.plain", t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "was not packed by arm32on64") {
		t.Errorf("an app that was not packed: %v", err)
	}
}

// TestReportNames takes no file from a report folder whose name would mean something to a
// shell, or leads out of the folder the files land in.
func TestReportNames(t *testing.T) {
	f := adbtest.New(t, append([]adbtest.Rule{
		{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/report$`,
			Out: "Row: 0 name=session-1.log, size=48\nRow: 1 name=a;pm uninstall org.example.other;.log, size=1\n" +
				"Row: 2 name=../../up.log, size=1\nRow: 3 name=..\\up.log, size=1\nRow: 4 name=C:up.log, size=1\nRow: 5 name=$(id).log, size=1\n"},
		{Match: `exec-out content read`, Out: "a line\n"},
		{Match: `shell logcat`},
	}, deviceRules(appSettingsOut)...)...)
	out, err := New(Options{}).Report(context.Background(), "emulator-5554", "org.example.app", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if files := reportFiles(t, out); len(files) != 3 || files["logs/session-1.log"] != "a line\n" {
		t.Errorf("%v", files)
	}
	for _, c := range f.Calls() {
		if strings.Contains(c, "content read") && !strings.HasSuffix(c, "/report/session-1.log'") {
			t.Errorf("asked the device: %s", c)
		}
	}
}
