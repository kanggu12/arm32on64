package live

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
)

// TestMain lets this test binary play adb for the tests, and another arm32on64 at work.
func TestMain(m *testing.M) {
	adbtest.Main()
	if file := os.Getenv("ARM32ON64_TEST_CLAIM"); file != "" {
		holdClaim(file)
		return
	}
	// Away from the restores that a person has under way on this computer.
	dir, err := os.MkdirTemp("", "arm32on64-test-")
	if err != nil {
		panic(err)
	}
	busyFile = func() (string, error) { return filepath.Join(dir, "lock"), nil }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// The device's answers, in the formats Android 11 prints, for two packed apps: one that
// runs with the runtime, one that Android runs as 32-bit code itself.
var (
	providersOut = `Published content providers (by class):
  org.example.app/arm32on64.Bootstrap:
    Provider{5478748 org.example.app/arm32on64.Bootstrap}
  com.android.providers.contacts/.ContactsProvider2:
    Provider{dfbffaa com.android.providers.contacts/.ContactsProvider2}
  org.example.native/arm32on64.Bootstrap:
    Provider{26e9295 org.example.native/arm32on64.Bootstrap}

ContentProvider Authorities:
  [org.example.app.arm32on64]:
    Provider{5478748 org.example.app/arm32on64.Bootstrap}
      applicationInfo=ApplicationInfo{3c35c55 org.example.app}
`
	appOut = `Packages:
  Package [org.example.app] (8a3b1c2):
    userId=10168
    pkg=Package{1d2e3f4 org.example.app}
    codePath=/data/app/~~AbCdEf==/org.example.app-GhIjKl==
    legacyNativeLibraryDir=/data/app/~~AbCdEf==/org.example.app-GhIjKl==/lib
    primaryCpuAbi=x86_64
    secondaryCpuAbi=null
    versionCode=21 minSdk=21 targetSdk=24
    versionName=2.1
`
	nativeOut = `Packages:
  Package [org.example.native] (5f6a7b8):
    codePath=/data/app/~~MnOpQr==/org.example.native-StUvWx==
    primaryCpuAbi=armeabi-v7a
    versionName=1.0
`
	// A property for this app, another app's, and one for every app.
	getpropOut = "[debug.arm32on64.org.example.app.framerate]: [30]\n[debug.arm32on64.org.example.other.hud]: [on]\n" +
		"[debug.arm32on64.accuracy]: [exact]\n[debug.arm32on64.org.example.app.pacing]: []\n[ro.product.model]: [Example Phone]\n"
	// The provider's settings rows: what packed the app, its packed settings, and the ones set on the device.
	appSettingsOut = "Row: 0 name=label, value=Example App, source=about\n" +
		"Row: 1 name=app, value=Example App, source=about\n" +
		"Row: 2 name=packer, value=0.1.0, source=about\n" +
		"Row: 3 name=runtime, value=0.1.0, source=about\n" +
		"Row: 4 name=engine, value=unity-il2cpp, source=about\n" +
		"Row: 5 name=hud, value=on, source=packed\n" +
		"Row: 6 name=stats, value=on, source=device\n"
	// An app Android runs as 32-bit code: what packed it comes from its APK all the same.
	nativeSettingsOut = "Row: 0 name=label, value=Native Example, source=about\n" +
		"Row: 1 name=packer, value=0.1.0, source=about\n" +
		"Row: 2 name=hud, value=on, source=packed\n"
	// What the content tool prints on stderr when the provider refuses, with status 0.
	refusedOut = "Error while accessing provider:org.example.app.arm32on64\n" +
		"java.lang.IllegalArgumentException: framerate cannot be fast\n" +
		"\tat android.os.Parcel.createExceptionOrNull(Parcel.java:2373)\n"
)

// deviceRules answer what List, Set and Report ask of the device, with the app's device
// settings as given.
func deviceRules(device string) []adbtest.Rule {
	return append(adbtest.DeviceRules(),
		adbtest.Rule{Match: `shell dumpsys package providers$`, Out: providersOut},
		adbtest.Rule{Match: `shell dumpsys package org\.example\.app$`, Out: appOut},
		adbtest.Rule{Match: `shell dumpsys package org\.example\.native$`, Out: nativeOut},
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/settings$`, Out: device},
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.native\.arm32on64/settings$`, Out: nativeSettingsOut},
		adbtest.Rule{Match: `shell content (insert|delete) --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/settings`},
		adbtest.Rule{Match: `shell getprop$`, Out: getpropOut},
		adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.app\npackage:org.example.native\npackage:org.example.plain\n"},
		adbtest.Rule{Match: `shell setprop`},
	)
}

// TestList finds the packed apps by their provider and reads what each runs with: the
// packed settings, the ones set on the device, then the properties for every app and for it.
func TestList(t *testing.T) {
	adbtest.New(t, deviceRules(appSettingsOut)...)
	apps, err := New(Options{}).List(context.Background(), "emulator-5554")
	if err != nil {
		t.Fatal(err)
	}
	want := []core.InstalledApp{
		// Each value with where it comes from: packed, set on the device, or a property.
		{Package: "org.example.app", Label: "Example App", VersionName: "2.1", RuntimeVersion: "0.1.0", Engine: "unity-il2cpp",
			Settings: core.Settings{core.KeyHUD: "on", core.KeyStats: "on", core.KeyAccuracy: "exact", core.KeyFrameRate: "30"},
			Sources: map[string]string{core.KeyHUD: core.SourcePacked, core.KeyStats: core.SourceDevice,
				core.KeyAccuracy: core.SourceProperty, core.KeyFrameRate: core.SourceProperty},
			// The runtime of 0.1.0 reads neither the picture's settings nor the code cache nor vulkan.
			Unread: []string{core.KeyLatency, core.KeyScale, core.KeyUpscale, core.KeySharpness, core.KeyAntialias, core.KeyBrightness,
				core.KeyContrast, core.KeySaturation, core.KeyCodeCache, core.KeyVulkan}},
		// Packed before the engine was kept: none to say.
		// The device runs it without the runtime, so none of its settings is in effect.
		{Package: "org.example.native", Label: "Native Example", VersionName: "1.0", RuntimeVersion: "0.1.0", Native: true,
			Settings: core.Settings{}, Sources: map[string]string{}},
	}
	if !reflect.DeepEqual(apps, want) {
		t.Fatalf("list\n got %+v\nwant %+v", apps, want)
	}
	// A device that waits for USB debugging to be allowed says so.
	if _, err := New(Options{}).List(context.Background(), "0123456789ABCDEF"); err == nil || !strings.Contains(err.Error(), "allowed") {
		t.Fatalf("unauthorized: %v", err)
	}
}

// TestListTakesWhatTheRuntimeReads takes vulkan as read where the app's file says that its runtime reads it, which the
// provider hands over among the facts, whatever version packed it: a build on its way to a release is numbered as the one
// before.
func TestListTakesWhatTheRuntimeReads(t *testing.T) {
	out := "Row: 0 name=label, value=Example App, source=about\n" +
		"Row: 1 name=packer, value=0.5.0, source=about\n" +
		"Row: 2 name=runtime, value=0.5.0, source=about\n" +
		"Row: 3 name=reads, value=vulkan, source=about\n" +
		"Row: 4 name=vulkan, value=on, source=device\n"
	adbtest.New(t, deviceRules(out)...)
	apps, err := New(Options{}).List(context.Background(), "emulator-5554")
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) == 0 || apps[0].Settings[core.KeyVulkan] != "on" || slices.Contains(apps[0].Unread, core.KeyVulkan) {
		t.Fatalf("vulkan of an app whose runtime reads it: %+v", apps)
	}
}

// TestListReadsAppsAtOnce reads many apps in little more than the time of one, with the device's properties once, and
// lists them in the same order as ever.
func TestListReadsAppsAtOnce(t *testing.T) {
	var providers, packages strings.Builder
	var want []string
	for i := range 16 {
		pkg := fmt.Sprintf("org.example.app%c", 'a'+i)
		want = append(want, pkg)
		fmt.Fprintf(&providers, "  %s/arm32on64.Bootstrap:\n", pkg)
		fmt.Fprintf(&packages, "package:%s\n", pkg)
	}
	const each = 300
	f := adbtest.New(t, append(adbtest.DeviceRules(),
		adbtest.Rule{Match: `shell dumpsys package providers$`, Out: providers.String()},
		adbtest.Rule{Match: `pm list packages`, Out: packages.String()},
		adbtest.Rule{Match: `shell getprop$`, Out: getpropOut},
		// The first ones answer last.
		adbtest.Rule{Match: `shell content query .*org\.example\.app[a-d]\.`, Wait: 2 * each},
		adbtest.Rule{Match: `shell content query`, Wait: each},
		adbtest.Rule{Match: `shell dumpsys package `, Out: appOut})...)
	start := time.Now()
	apps, err := New(Options{}).List(context.Background(), "emulator-5554")
	if err != nil {
		t.Fatal(err)
	}
	// One after another they would take 20 times as long as one, and a busy computer takes its time to start adb.
	if took := time.Since(start); took > 15*each*time.Millisecond {
		t.Errorf("took %v", took)
	}
	var got []string
	for _, a := range apps {
		got = append(got, a.Package)
	}
	if !slices.Equal(got, want) {
		t.Errorf("order %q", got)
	}
	asked := 0
	for _, c := range f.Calls() {
		if strings.HasSuffix(c, "shell getprop") {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("asked for the properties %d times", asked)
	}
}

// TestAppsOfAnotherUser leaves an app that only another user of the device has out of the list, and says of it in every
// other command that it is not there: for the user at the device it is not, and it would look like one that stops when
// it starts.
func TestAppsOfAnotherUser(t *testing.T) {
	adbtest.New(t, append([]adbtest.Rule{{Match: `pm list packages`, Out: "package:org.example.app\npackage:org.example.plain\n"}},
		deviceRules(appSettingsOut)...)...)
	s, ctx := New(Options{}), context.Background()
	apps, err := s.List(ctx, "emulator-5554")
	if err != nil || len(apps) != 1 || apps[0].Package != "org.example.app" {
		t.Errorf("list %+v: %v", apps, err)
	}
	const want = "org.example.native is not installed on emulator-5554"
	if _, err := s.Set(ctx, "emulator-5554", "org.example.native", core.Settings{core.KeyHUD: "on"}); err == nil || err.Error() != want {
		t.Errorf("set: %v", err)
	}
	if _, err := s.Report(ctx, "emulator-5554", "org.example.native", t.TempDir()); err == nil || err.Error() != want {
		t.Errorf("report: %v", err)
	}
}

// TestSet keeps the settings in the app's data through its provider, in one insert, and
// takes away this app's property that would hide one.
func TestSet(t *testing.T) {
	// What the provider lists after the insert.
	after := appSettingsOut + "Row: 6 name=framerate, value=60, source=device\n"
	f := adbtest.New(t, deviceRules(after)...)
	s := New(Options{})
	ctx := context.Background()
	res, err := s.Set(ctx, "emulator-5554", "org.example.app", core.Settings{core.KeyFrameRate: "60", core.KeyStats: "on"})
	if err != nil {
		t.Fatal(err)
	}
	// The result names what went, and the value it had.
	if notes := res.Notes(); len(notes) != 1 || notes[0] != "removed the device property debug.arm32on64.org.example.app.framerate=30, which went over it" {
		t.Errorf("notes %q", notes)
	}
	for _, call := range []string{
		`^-s emulator-5554 shell content insert --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/settings --bind framerate:s:60 --bind stats:s:on$`,
		// The property for this app went: set is the newer choice.
		`^-s emulator-5554 shell setprop debug\.arm32on64\.org\.example\.app\.framerate ''$`,
	} {
		if !f.Called(call) {
			t.Fatalf("no %s in %q", call, f.Calls())
		}
	}
	if f.Called(`setprop debug\.arm32on64\.org\.example\.app\.(stats|pacing)`) {
		t.Fatalf("a property that was not there was removed: %q", f.Calls())
	}
	// Back to the packed value: one delete.
	f = adbtest.New(t, deviceRules(appSettingsOut)...)
	if res, err := s.Set(ctx, "emulator-5554", "org.example.app", core.Settings{core.KeyHUD: ""}); err != nil || len(res.Removed) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if !f.Called(`^-s emulator-5554 shell content delete --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/settings/hud$`) {
		t.Fatalf("calls %q", f.Calls())
	}
}

// TestSetOnAnAppOfAnOlderVersion says what to do where the app's provider, which went in with the app, does not know a
// setting that came later: no other value helps there, and the provider's own words would have a person try some.
func TestSetOnAnAppOfAnOlderVersion(t *testing.T) {
	adbtest.New(t, append([]adbtest.Rule{{Match: `content insert`, Out: "Error while accessing provider:org.example.app.arm32on64\n" +
		"java.lang.IllegalArgumentException: scale is not a setting a device can change\n\tat android.database.DatabaseUtils.readExceptionFromParcel(DatabaseUtils.java:172)\n"}},
		deviceRules(appSettingsOut)...)...)
	_, err := New(Options{}).Set(context.Background(), "emulator-5554", "org.example.app", core.Settings{core.KeyScale: "50", core.KeyHUD: "on"})
	const want = "org.example.app was packed by an older arm32on64, which has no setting scale: run `arm32on64 refresh org.example.app` first, which keeps its data"
	if err == nil || err.Error() != want {
		t.Errorf("%v", err)
	}
}

// TestSetOverAPropertyForEveryApp takes away a property for every app that would go over the setting, and says so in the
// result: the setting is saved and applies, which is no failure, and nobody has to take a command to a shell.
func TestSetOverAPropertyForEveryApp(t *testing.T) {
	f := adbtest.New(t, deviceRules(appSettingsOut+"Row: 7 name=accuracy, value=fast, source=device\n")...)
	res, err := New(Options{}).Set(context.Background(), "emulator-5554", "org.example.app", core.Settings{core.KeyAccuracy: "fast"})
	if err != nil {
		t.Fatal(err)
	}
	want := core.SetResult{Package: "org.example.app", Serial: "emulator-5554", Settings: core.Settings{core.KeyAccuracy: "fast"},
		Removed: []core.Property{{Name: "debug.arm32on64.accuracy", Value: "exact", EveryApp: true}}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("got  %+v\nwant %+v", res, want)
	}
	if notes := res.Notes(); len(notes) != 1 || notes[0] != "removed the device property debug.arm32on64.accuracy=exact, which went over it in every packed app" {
		t.Errorf("notes %q", notes)
	}
	if !f.Called(`^-s emulator-5554 shell setprop debug\.arm32on64\.accuracy ''$`) {
		t.Errorf("calls %q", f.Calls())
	}
}

// TestPropertyThatStays says that the settings are saved when a property over them could not be removed.
func TestPropertyThatStays(t *testing.T) {
	rules := deviceRules(appSettingsOut + "Row: 7 name=accuracy, value=fast, source=device\n")
	adbtest.New(t, append([]adbtest.Rule{{Match: `shell setprop`, Err: "Failed to set property\n", Code: 1}}, rules...)...)
	_, err := New(Options{}).Set(context.Background(), "emulator-5554", "org.example.app", core.Settings{core.KeyAccuracy: "fast"})
	if err == nil || !strings.HasPrefix(err.Error(), "the settings are saved, but a device property goes over them and stays") {
		t.Errorf("got %v", err)
	}
}

// TestSetRefused names what set cannot do, in a sentence that says what to do instead.
func TestSetRefused(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		pkg      string
		settings core.Settings
		device   string
		want     string
	}{
		{"org.example.app", core.Settings{core.KeyRaiseTarget: "off"}, appSettingsOut, "only applies when packing"},
		{"org.example.app", core.Settings{core.KeyFrameRate: "fast"}, appSettingsOut, "framerate"},
		{"org.example.plain", core.Settings{core.KeyHUD: "on"}, appSettingsOut, "not packed"},
		{"org.example.none", core.Settings{core.KeyHUD: "on"}, appSettingsOut, "not installed"},
		// Where the device runs the app's own code, nothing would read the setting.
		{"org.example.native", core.Settings{core.KeyHUD: "on"}, appSettingsOut, "without the runtime"},
		// An app packed before set kept settings in its data takes the insert and keeps nothing.
		{"org.example.app", core.Settings{core.KeyHUD: "off"}, appSettingsOut, "run `arm32on64 refresh org.example.app` first"},
	} {
		adbtest.New(t, deviceRules(c.device)...)
		if _, err := New(Options{}).Set(ctx, "emulator-5554", c.pkg, c.settings); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %v: %v", c.pkg, c.settings, err)
		}
	}
	// The provider's own words when it refuses.
	adbtest.New(t, append([]adbtest.Rule{{Match: `content insert`, Err: refusedOut}}, deviceRules(appSettingsOut)...)...)
	_, err := New(Options{}).Set(ctx, "emulator-5554", "org.example.app", core.Settings{core.KeyFrameRate: "60"})
	if err == nil || err.Error() != "org.example.app did not take the settings: framerate cannot be fast" {
		t.Fatalf("refused: %v", err)
	}
	// A packed app that stops when it starts: packing it again would change nothing.
	adbtest.New(t, append([]adbtest.Rule{{Match: `content insert`, Err: noProviderOut}}, deviceRules(appSettingsOut)...)...)
	_, err = New(Options{}).Set(ctx, "emulator-5554", "org.example.app", core.Settings{core.KeyFrameRate: "60"})
	if err == nil || !strings.Contains(err.Error(), "arm32on64 report org.example.app") {
		t.Fatalf("no answer: %v", err)
	}
}

// TestReport reads the reports through the app's provider and leaves out e-mail
// addresses and the device's serial.
func TestReport(t *testing.T) {
	f := adbtest.New(t, append(deviceRules(appSettingsOut),
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/report$`,
			Out: "Row: 0 name=session-1.log, size=48\n"},
		adbtest.Rule{Match: `exec-out content read --user \$\(am get-current-user\) --uri 'content://org\.example\.app\.arm32on64/report/session-1\.log'$`,
			Out: "signed in as someone@example.com on emulator-5554\n"},
		adbtest.Rule{Match: `shell logcat`, Out: "12-09 21:37:44.842 10168  6998  6998 I arm32   : arm32: settings: all defaults\n"},
	)...)
	dir := t.TempDir()
	// A clock nine hours ahead of UTC: 22:03 there is 13:03 UTC, and the report goes by 22:03.
	old := now
	now = func() time.Time { return time.Date(2026, 12, 9, 22, 3, 51, 0, time.FixedZone("", 9*3600)) }
	defer func() { now = old }()
	out, err := New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", dir)
	if err != nil {
		t.Fatalf("%v\n%q", err, f.Calls())
	}
	if filepath.Base(out) != "arm32on64-report-org.example.app-20261209-220351.zip" {
		t.Errorf("the report is named %s, not by the local time", filepath.Base(out))
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	files := map[string]string{}
	for _, e := range z.File {
		r, _ := e.Open()
		data, _ := io.ReadAll(r)
		r.Close()
		files[e.Name] = string(data)
		if e.Modified.Year() < 2000 {
			t.Errorf("%s is not dated", e.Name)
		}
	}
	if got := files["logs/session-1.log"]; got != "signed in as <e-mail> on <device>\n" {
		t.Fatalf("report log %q", got)
	}
	if !strings.Contains(files["summary.txt"], "made: 2026-12-09T22:03:51+09:00 by arm32on64 0.1.0") ||
		!strings.Contains(files["summary.txt"], "engine: unity-il2cpp") ||
		!strings.Contains(files["summary.txt"], "app: org.example.app 2.1, packed by 0.1.0, runtime 0.1.0") ||
		!strings.Contains(files["summary.txt"], "settings set on the device: stats=on") ||
		!strings.Contains(files["summary.txt"], "settings it runs with: accuracy=exact, framerate=30, hud=on, stats=on") ||
		!strings.Contains(files["logcat.txt"], "all defaults") {
		t.Fatalf("summary %q, logcat %q", files["summary.txt"], files["logcat.txt"])
	}
	for name, text := range files {
		if strings.Contains(text, "emulator-5554") || strings.Contains(text, "@example.com") {
			t.Errorf("%s keeps a personal detail", name)
		}
	}
}

// TestStart opens the launcher activity, and names the device's state before the app's.
func TestStart(t *testing.T) {
	rules := append(deviceRules(appSettingsOut),
		adbtest.Rule{Match: `shell cmd package resolve-activity --brief --user \$\(am get-current-user\) -c android\.intent\.category\.LAUNCHER org\.example\.app$`,
			Out: "priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=true\norg.example.app/.MainActivity\n"},
		adbtest.Rule{Match: `shell am start -a .* -n 'org\.example\.app/\.MainActivity'$`, Out: "Starting: Intent { cmp=org.example.app/.MainActivity }\n"},
	)
	f := adbtest.New(t, rules...)
	if err := New(Options{}).Start(context.Background(), "emulator-5554", "org.example.app"); err != nil {
		t.Fatal(err)
	}
	if !f.Called(`^-s emulator-5554 shell am start -a .* -n 'org\.example\.app/\.MainActivity'$`) {
		t.Fatalf("calls %q", f.Calls())
	}
	// An app that ends at once was not started well, whatever am says.
	adbtest.New(t, append([]adbtest.Rule{{Match: `shell date `, Out: "12-13 16:30:04.000\n"},
		{Match: `shell events\(\) .*org\.example\.app`, Out: "12-13 16:30:04.324   573  1898 I am_crash: [3281,0,org.example.app,950582852,x]\n"}}, rules...)...)
	if err := New(Options{}).Start(context.Background(), "emulator-5554", "org.example.app"); err == nil || !strings.Contains(err.Error(), "stopped right after it started") {
		t.Fatalf("an app that ends at once: %v", err)
	}
	if err := New(Options{}).Start(context.Background(), "0123456789ABCDEF", "org.example.app"); err == nil || !strings.Contains(err.Error(), "allowed") {
		t.Fatalf("unauthorized: %v", err)
	}
}
