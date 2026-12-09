package live

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
)

// TestMain lets this test binary play adb for the tests.
func TestMain(m *testing.M) {
	adbtest.Main()
	os.Exit(m.Run())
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
	getpropOut = "[debug.arm32on64.org.example.app.framerate]: [30]\n[debug.arm32on64.org.example.other.hud]: [on]\n" +
		"[ro.product.model]: [Example Phone]\n"
)

// deviceRules answer what List, Set and Report ask of the device.
func deviceRules() []adbtest.Rule {
	settings := string(pack.SettingsFile(pack.Facts{App: "Example App", Packer: "0.1.0", Runtime: "0.1.0"},
		core.Settings{core.KeyHUD: "on"}))
	return append(adbtest.DeviceRules(),
		adbtest.Rule{Match: `shell dumpsys package providers$`, Out: providersOut},
		adbtest.Rule{Match: `shell dumpsys package org\.example\.app$`, Out: appOut},
		adbtest.Rule{Match: `shell dumpsys package org\.example\.native$`, Out: nativeOut},
		adbtest.Rule{Match: `shell cat '/data/app/~~AbCdEf==/org\.example\.app-GhIjKl==/lib/x86_64/libarm32on64-settings\.so'`, Out: settings},
		adbtest.Rule{Match: `shell getprop$`, Out: getpropOut},
		adbtest.Rule{Match: `shell pm path org\.example\.(app|native|plain)$`, Out: "package:/data/app/base.apk\n"},
		adbtest.Rule{Match: `shell pm path`, Code: 1},
		adbtest.Rule{Match: `shell setprop`},
	)
}

// TestList finds the packed apps by their provider and reads each one's settings: the
// packed file with the device's properties over it.
func TestList(t *testing.T) {
	adbtest.New(t, deviceRules()...)
	apps, err := New(Options{}).List(context.Background(), "emulator-5554")
	if err != nil {
		t.Fatal(err)
	}
	want := []core.InstalledApp{
		{Package: "org.example.app", Label: "Example App", VersionName: "2.1", RuntimeVersion: "0.1.0",
			Settings: core.Settings{core.KeyHUD: "on", core.KeyFrameRate: "30"}},
		{Package: "org.example.native", Label: "org.example.native", VersionName: "1.0", Settings: core.Settings{}},
	}
	if !reflect.DeepEqual(apps, want) {
		t.Fatalf("list\n got %+v\nwant %+v", apps, want)
	}
	// A device that waits for USB debugging to be allowed says so.
	if _, err := New(Options{}).List(context.Background(), "0123456789ABCDEF"); err == nil || !strings.Contains(err.Error(), "allowed") {
		t.Fatalf("unauthorized: %v", err)
	}
}

// TestSet writes the settings as properties of the app, and refuses what it cannot set.
func TestSet(t *testing.T) {
	f := adbtest.New(t, deviceRules()...)
	s := New(Options{})
	ctx := context.Background()
	if err := s.Set(ctx, "emulator-5554", "org.example.app", core.Settings{core.KeyFrameRate: "60", core.KeyStats: "on"}); err != nil {
		t.Fatal(err)
	}
	if !f.Called(`^-s emulator-5554 shell setprop debug\.arm32on64\.org\.example\.app\.framerate '60' && ` +
		`setprop debug\.arm32on64\.org\.example\.app\.stats 'on'$`) {
		t.Fatalf("calls %q", f.Calls())
	}
	for _, c := range []struct {
		pkg      string
		settings core.Settings
		want     string
	}{
		{"org.example.app", core.Settings{core.KeyRaiseTarget: "off"}, "only applies when packing"},
		{"org.example.app", core.Settings{core.KeyFrameRate: "fast"}, "framerate"},
		{"org.example.plain", core.Settings{core.KeyHUD: "on"}, "not packed"},
		{"org.example.none", core.Settings{core.KeyHUD: "on"}, "not installed"},
	} {
		if err := s.Set(ctx, "emulator-5554", c.pkg, c.settings); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %v: %v", c.pkg, c.settings, err)
		}
	}
}

// TestReport reads the reports through the app's provider and leaves out e-mail
// addresses and the device's serial.
func TestReport(t *testing.T) {
	f := adbtest.New(t, append(deviceRules(),
		adbtest.Rule{Match: `shell content query --uri content://org\.example\.app\.arm32on64/report$`,
			Out: "Row: 0 name=session-1.log, size=48\n"},
		adbtest.Rule{Match: `exec-out content read --uri content://org\.example\.app\.arm32on64/report/session-1\.log$`,
			Out: "signed in as someone@example.com on emulator-5554\n"},
		adbtest.Rule{Match: `shell logcat`, Out: "12-09 21:37:44.842  6998  6998 I arm32   : arm32: settings: all defaults\n"},
	)...)
	dir := t.TempDir()
	out, err := New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", dir)
	if err != nil {
		t.Fatalf("%v\n%q", err, f.Calls())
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
	if !strings.Contains(files["summary.txt"], "app: org.example.app 2.1, packed by 0.1.0, runtime 0.1.0") ||
		!strings.Contains(files["summary.txt"], "settings on the device: framerate=30") ||
		!strings.Contains(files["logcat.txt"], "all defaults") {
		t.Fatalf("summary %q, logcat %q", files["summary.txt"], files["logcat.txt"])
	}
	for name, text := range files {
		if strings.Contains(text, "emulator-5554") || strings.Contains(text, "@example.com") {
			t.Errorf("%s keeps a personal detail", name)
		}
	}
}
