package adb_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
)

// TestMain lets this test binary play adb for the tests.
func TestMain(m *testing.M) {
	adbtest.Main()
	os.Exit(m.Run())
}

// client returns a client of the fake adb.
func client(t *testing.T, rules ...adbtest.Rule) (*adb.Client, *adbtest.Fake) {
	t.Helper()
	f := adbtest.New(t, rules...)
	c, err := adb.Find()
	if err != nil || c.Path != f.Path {
		t.Fatalf("Find did not take %s: %v", adb.ADBEnv, err)
	}
	return c, f
}

// TestDevices reads devices with their details, and leaves those adb may not talk to as
// adb lists them.
func TestDevices(t *testing.T) {
	c, _ := client(t, adbtest.DeviceRules()...)
	got, err := c.Devices(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.Device{
		{Serial: "emulator-5554", State: "device", Model: "Example Phone", Android: "11", SDK: 30,
			// An x86_64 emulator lists x86_64 first: install makes a test build for it.
			ABIs: []string{"x86_64", "x86", "arm64-v8a", "armeabi-v7a", "armeabi"}, Supports32: true, PackABI: "x86_64"},
		{Serial: "0123456789ABCDEF", State: "unauthorized"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("devices\n got %+v\nwant %+v", got, want)
	}
}

// TestInstall uses install for one APK and install-multiple for a bundle's splits, both
// with -t so that an app marked testOnly installs too.
func TestInstall(t *testing.T) {
	c, f := client(t, adbtest.Rule{Match: `install`, Out: "Performing Streamed Install\nSuccess\n"})
	ctx := context.Background()
	if err := c.Install(ctx, "emulator-5554", []string{"app.apk"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Install(ctx, "emulator-5554", []string{"base.apk", "config.arm64_v8a.apk"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"-s emulator-5554 install -r -t app.apk", "-s emulator-5554 install-multiple -r -t base.apk config.arm64_v8a.apk"}
	if !reflect.DeepEqual(f.Calls(), want) {
		t.Fatalf("calls %q", f.Calls())
	}
}

// TestInstallFailures says what to do about the failures a person can act on.
func TestInstallFailures(t *testing.T) {
	for out, want := range map[string]string{
		"adb: failed to install app.apk: Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: Package org.example.app " +
			"signatures do not match previously installed version; ignoring!]": "signed with another key: uninstall it first",
		"adb: failed to install app.apk: Failure [-26: Package org.example.app new target SDK 22 doesn't support " +
			"runtime permissions but the old target SDK 24 does.]": "uninstall it first",
		"adb: failed to install app.apk: Failure [INSTALL_PARSE_FAILED_NO_CERTIFICATES: Failed to collect certificates from " +
			"/data/app/vmdl1.tmp/base.apk: Attempt to get length of null array]": "install failed: the app file is not signed",
		// What a phone said when the person chose OK at Google Play Protect's question.
		"adb: failed to install app.apk: Failure [INSTALL_FAILED_VERIFICATION_FAILURE: Install not allowed for " +
			"file:///data/app/vmdl1.tmp]": "Google Play Protect) did not let the app in: install again, and on the device choose More details",
		// Another app in the way is named, and what gets it out of the way said.
		"adb: failed to install app.apk: Failure [INSTALL_FAILED_DUPLICATE_PERMISSION: Package org.example.app attempting to " +
			"redeclare permission org.example.SHARED already owned by org.example.sister]": "org.example.sister on the device has a " +
			"permission of the same name and another key: uninstall it first (its data goes with it), then pack both apps with one key",
		"adb: failed to install app.apk: Failure [INSTALL_FAILED_CONFLICTING_PROVIDER: Scanning Failed.: Can't install because " +
			"provider name org.example.files (in package org.example.app) is already used by org.example.sister]": "org.example.sister " +
			"on the device has a content provider of the same name: uninstall it first (its data goes with it)",
		"adb: failed to install app.apk: Failure [INSTALL_FAILED_SHARED_USER_INCOMPATIBLE: Reconciliation failed...: Reconcile " +
			"failed: Package org.example.app has no signatures that match those in shared user org.example.uid; ignoring!]": "shares " +
			"its data with an app that is on the device with another key: uninstall that one first",
		// In words this tool has not seen, it is still another app.
		"adb: failed to install app.apk: Failure [INSTALL_FAILED_CONFLICTING_PROVIDER]": "another app on the device has a content provider",
		// One without advice of its own comes in Android's words, without the temporary file's name.
		"adb: failed to install /tmp/a b/app.apk: Failure [INSTALL_FAILED_SOMETHING_NEW: what it was]": "install failed: Failure [INSTALL_FAILED_SOMETHING_NEW: what it was]",
		// A cable pulled out half way: adb stops in the middle of its sentence, or names the device.
		"adb: failed to install /tmp/app.apk:":                  "the connection to the device was lost",
		"adb: device 'emulator-5554' not found":                 "the connection to the device was lost",
		"adb: failed to install app.apk: Failure [x not found]": "Failure [x not found]",
		// Android 15 has no code for a full phone, and begins its words with an empty line.
		"adb: failed to install /tmp/app.apk: \nException occurred while executing 'install':\nandroid.os.ParcelableException: java.io.IOException: " +
			"Requested internal only, but not enough space": "install failed: the device is out of storage (not enough space)",
		"adb: failed to install /tmp/app.apk: \nException occurred while executing 'install':\njava.lang.IllegalStateException: what it was": "install failed: " +
			"Exception occurred while executing 'install': / java.lang.IllegalStateException: what it was",
	} {
		c, _ := client(t, adbtest.Rule{Match: `install`, Out: "Performing Streamed Install\n", Err: out, Code: 1})
		err := c.Install(context.Background(), "emulator-5554", []string{"app.apk"})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// TestInstallSession installs a split app with the device's own commands where adb cannot
// read the end of its own install, as on Android 7.0, and says what the device says.
func TestInstallSession(t *testing.T) {
	const dir = "/data/local/tmp/arm32on64-install"
	for _, c := range []struct{ name, commit, want string }{
		{"installed", "Success\n", ""},
		{"refused", "Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: Package org.example.app signatures do not match]\n", "signed with another key"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cl, f := client(t,
				adbtest.Rule{Match: `install-multiple`, Err: "adb: failed to finalize session\n", Code: 1},
				adbtest.Rule{Match: `pm install-create`, Out: "Success: created install session [1262391184]\n"},
				adbtest.Rule{Match: `pm install-write`, Out: "Success: streamed 207121 bytes\n"},
				adbtest.Rule{Match: `pm install-commit`, Out: c.commit},
				adbtest.Rule{Match: `push|rm -rf`})
			err := cl.Install(context.Background(), "emulator-5554", []string{"a/base.apk", "b/base.apk"})
			if c.want == "" && err != nil {
				t.Fatal(err)
			}
			if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("%v, want %q", err, c.want)
			}
			// Both files under names of their own, and nothing left behind, however it ended.
			calls := strings.Join(f.Calls(), "\n")
			for _, want := range []string{
				// -t as install takes it: an app marked testOnly installs this way too.
				"pm install-create -r -t",
				"pm install-write 1262391184 0.apk " + dir + "/0.apk",
				"pm install-write 1262391184 1.apk " + dir + "/1.apk",
			} {
				if !strings.Contains(calls, want) {
					t.Errorf("no %q in\n%s", want, calls)
				}
			}
			if !strings.HasSuffix(calls, "rm -rf "+dir) {
				t.Errorf("the copies stay:\n%s", calls)
			}
		})
	}
}

// TestEndedAtOnce tells an app that crashed or ended from one that runs, one Android
// started again and one with no events at all.
func TestEndedAtOnce(t *testing.T) {
	const (
		began = "12-13 16:30:04.272   573   609 I am_proc_start: [0,3281,10209,org.example.app,next-top-activity,{org.example.app/org.example.app.Main}]\n"
		crash = "12-13 16:30:04.324   573  1898 I am_crash: [3281,0,org.example.app,950582852,java.lang.ClassNotFoundException,none,App.java,2]\n"
		died  = "12-13 16:30:04.337   573   908 I am_proc_died: [0,3281,org.example.app,0,2]\n"
	)
	for out, want := range map[string]bool{
		began + crash:                true, // Android keeps its process while it says so on the screen
		began + crash + died + began: true,
		began + died:                 true,
		strings.ReplaceAll(began+died, "\n", "\r\n"): true,
		began + died + began:                         false,
		began:                                        false,
	} {
		c, f := client(t, adbtest.Rule{Match: `shell events\(\)`, Out: out})
		got, err := c.EndedAtOnce(context.Background(), "emulator-5554", "org.example.app", "12-13 16:30:04.000")
		if err != nil || got != want || !f.Called(`-T '12-13 16:30:04\.000' .*grep -F ',org\.example\.app,'`) {
			t.Errorf("%q: ended %v, %v", out, got, err)
		}
	}
	// No event: grep fails, with nothing to say.
	c, _ := client(t, adbtest.Rule{Match: `shell events\(\)`, Code: 1})
	if ended, err := c.EndedAtOnce(context.Background(), "emulator-5554", "org.example.app", "12-13 16:30:04.000"); ended || err != nil {
		t.Errorf("no event: ended %v, %v", ended, err)
	}
	if _, err := c.EndedAtOnce(context.Background(), "emulator-5554", "org.example.app; reboot", "12-13 16:30:04.000"); err == nil {
		t.Error("a package name with a command in it")
	}
}

// TestNow takes a time from the device and nothing else.
func TestNow(t *testing.T) {
	for out, want := range map[string]string{"12-13 16:30:04.000\r\n": "12-13 16:30:04.000", "date: bad format\n": "", "12-13 16:30:04.000'; reboot '\n": ""} {
		c, _ := client(t, adbtest.Rule{Match: `shell date `, Out: out})
		if got, err := c.Now(context.Background(), "emulator-5554"); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", out, got, err)
		}
	}
}

// TestStart opens the launcher activity the package manager names, the way a launcher
// does, and tells a missing app from one without a launcher and from a device that left.
func TestStart(t *testing.T) {
	c, f := client(t,
		adbtest.Rule{Match: `resolve-activity .* org\.example\.app$`,
			Out: "priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=false\norg.example.app/.MainActivity\n"},
		adbtest.Rule{Match: `resolve-activity .* org\.example\.inner$`, Out: "org.example.inner/.Main$Screen\n"},
		adbtest.Rule{Match: `resolve-activity .* org\.example\.old$`, Out: "/system/bin/sh: cmd: not found\n", Code: 127},
		adbtest.Rule{Match: `resolve-activity`, Out: "No activity found\n"},
		adbtest.Rule{Match: `am start -a android\.intent\.action\.MAIN -c android\.intent\.category\.LAUNCHER -f 0x10200000 -n 'org\.example\.`,
			Out: "Starting: Intent { act=android.intent.action.MAIN }\n"},
		adbtest.Rule{Match: `pm list packages \$u org\.example\.left$`, Code: 1, Err: "error: device 'emulator-5554' not found\n"},
		// pm lists every package with the words in its name.
		adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.service\npackage:org.example.none.other\n"},
	)
	ctx := context.Background()
	if err := c.Start(ctx, "emulator-5554", "org.example.app"); err != nil || !f.Called(`am start .* -n 'org\.example\.app/\.MainActivity'$`) {
		t.Fatalf("start: %v %q", err, f.Calls())
	}
	// A class within a class reaches the device's shell with its $ as it is.
	if err := c.Start(ctx, "emulator-5554", "org.example.inner"); err != nil || !f.Called(`am start .* -n 'org\.example\.inner/\.Main\$Screen'$`) {
		t.Fatalf("start of a class within a class: %v %q", err, f.Calls())
	}
	// Android 5 and 6 cannot name the activity: that is said, and not that the app has none.
	if err := c.Start(ctx, "emulator-5554", "org.example.old"); err == nil || !strings.Contains(err.Error(), "needs Android 7 or later") {
		t.Fatalf("an older Android: %v", err)
	}
	if err := c.Start(ctx, "emulator-5554", "org.example.left"); err == nil || strings.Contains(err.Error(), "not installed") {
		t.Fatalf("device gone: %v", err)
	}
	if err := c.Start(ctx, "emulator-5554", "org.example.none"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("missing app: %v", err)
	}
	if err := c.Start(ctx, "emulator-5554", "org.example.service"); err == nil || !strings.Contains(err.Error(), "no launcher") {
		t.Fatalf("no launcher: %v", err)
	}
	if err := c.Start(ctx, "emulator-5554", "org.example.app; reboot"); err == nil {
		t.Fatal("a shell command passed as a package name")
	}
}

// TestExecIn feeds a file to a device command byte for byte.
func TestExecIn(t *testing.T) {
	c, f := client(t, adbtest.Rule{Match: `shell -T content write`})
	data := "\x00\x01\r\n\xff binary"
	if _, err := c.ExecIn(context.Background(), "emulator-5554", "content write --uri content://x/obb/a.obb", strings.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if string(f.Stdin()) != data {
		t.Fatalf("stdin %q", f.Stdin())
	}
}

// TestContent reads a provider's failure from what the content tool printed on stderr,
// since the tool ends with status 0 all the same.
func TestContent(t *testing.T) {
	c, _ := client(t,
		adbtest.Rule{Match: `content insert --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/settings`,
			Err: "Error while accessing provider:org.example.app.arm32on64\n" +
				"java.lang.IllegalArgumentException: framerate cannot be fast\n" +
				"\tat android.database.DatabaseUtils.readExceptionFromParcel(DatabaseUtils.java:172)\n"},
		adbtest.Rule{Match: `content query --user \$\(am get-current-user\) --uri content://org\.example\.none\.`,
			Err: "Error while accessing provider:org.example.none.arm32on64\n" +
				"java.lang.IllegalStateException: Could not find provider: org.example.none.arm32on64\n"},
		adbtest.Rule{Match: `content query`, Out: "Row: 0 name=label, value=Example, source=about\n"},
	)
	ctx := context.Background()
	if _, err := c.Content(ctx, "emulator-5554", "insert --uri content://org.example.app.arm32on64/settings --bind framerate:s:fast"); err == nil ||
		err.Error() != "framerate cannot be fast" {
		t.Fatalf("refused: %v", err)
	}
	if _, err := c.Content(ctx, "emulator-5554", "query --uri content://org.example.none.arm32on64/settings"); !errors.Is(err, adb.ErrNoProvider) {
		t.Fatalf("no provider: %v", err)
	}
	if out, err := c.Content(ctx, "emulator-5554", "query --uri content://org.example.app.arm32on64/settings"); err != nil || !strings.HasPrefix(out, "Row: 0") {
		t.Fatalf("query: %q %v", out, err)
	}
}

// TestCheck takes a current adb, refuses an old one before its server is started, and lets
// one that words its version differently through.
func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		out  string // what `adb version` prints
		code int    // and its exit status
		want string // in the error, "" for none
	}{
		{"Android Debug Bridge version 1.0.41\nVersion 35.0.2-12147458\n", 0, ""},
		{"Android Debug Bridge version 1.0.39\nRevision debian\n", 0, ""},
		{"Android Debug Bridge version 1.0.36\nRevision 1.0.36\n", 0, "adb 1.0.36 at "},
		{"some other adb 2.0\n", 0, ""},
		{"", 1, "does not run as adb"},
	} {
		c, f := client(t, adbtest.Rule{Match: `^version$`, Out: tc.out, Code: tc.code})
		err := c.Check(context.Background())
		if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v", tc.out, err)
		}
		// Only the version: nothing that would start a server.
		if calls := f.Calls(); !reflect.DeepEqual(calls, []string{"version"}) {
			t.Errorf("calls %q", calls)
		}
	}
}
