package live

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// TestInstalledWithAnotherKey says what is in the way when Android refuses an update for
// its key: the original app, which only goes by uninstalling it, or one packed with
// another key, which the key it was packed with also updates.
func TestInstalledWithAnotherKey(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	opts := Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}
	const refused = "adb: failed to install x.apk: Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: Package org.example.sample " +
		"signatures do not match previously installed version; ignoring!]"
	for _, c := range []struct {
		name      string
		providers string // what dumpsys lists: the bootstrap's provider when the installed app is packed
		says      string
		never     string
	}{
		{"original", "Published content providers (by class):\n", "the original app is installed", "key import"},
		{"packed", "Published content providers (by class):\n  org.example.sample/" + bootstrap.Class + " (pid=1)\n",
			"arm32on64 key import", "original"},
	} {
		t.Run(c.name, func(t *testing.T) {
			adbtest.New(t, append(adbtest.DeviceRules(),
				adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.sample\n"},
				adbtest.Rule{Match: `shell dumpsys package providers$`, Out: c.providers},
				adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: sampleOnDevice},
				adbtest.Rule{Match: `^-s emulator-5554 install`, Err: refused, Code: 1})...)
			_, err := New(opts).Install(context.Background(), "emulator-5554",
				core.PackOptions{Input: app, HostABI: "arm64-v8a"}, nil)
			if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), c.never) {
				t.Fatalf("%v", err)
			}
		})
	}
}

// sampleOnDevice is what dumpsys says of the sample app installed, signed with a certificate of someone else's.
const sampleOnDevice = `Packages:
  Package [org.example.sample] (1):
    codePath=/data/app/~~a==/org.example.sample-b==
    primaryCpuAbi=arm64-v8a
    versionCode=7 minSdk=24 targetSdk=24
    versionName=1.2.3
    signatures=PackageSignatures{1 version:3, signatures:[12345678], past signatures:[]}
`

// TestAnotherAppHasTheProvidersName has another app hold the name of the packed app's own content provider, which any app
// may give one of its own first: the error names that app, also where Android does not, and another conflict stays in
// Android's words.
func TestAnotherAppHasTheProvidersName(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	opts := Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}
	const taken = "ContentProvider Authorities:\n  [org.example.sample.arm32on64]:\n    Provider{6768d29 org.example.squatter/org.example.squatter.Squat}\n" +
		"      applicationInfo=ApplicationInfo{47fdc07 org.example.squatter}\n  [org.example.files]:\n    Provider{1a2b3c org.example.sister/.Files}\n"
	for _, c := range []struct {
		name, said, providers, want string
	}{
		{"named by Android", "is already used by org.example.squatter", taken, "org.example.squatter on the device has a content provider named " +
			"org.example.sample.arm32on64, which is the name of the packed app's own: uninstall org.example.squatter first (its data goes with it)"},
		{"not named", "is already used by ?", taken, "org.example.squatter on the device has a content provider named org.example.sample.arm32on64"},
		{"the owner's", "is already used by org.example.squatter",
			"ContentProvider Authorities:\n  [org.example.sample.arm32on64.owner]:\n    Provider{6768d29 org.example.squatter/.Squat}\n",
			"org.example.squatter on the device has a content provider named org.example.sample.arm32on64.owner, which is the name of the packed app's own"},
		{"another provider", "provider name org.example.files (in package org.example.sample) is already used by org.example.sister",
			"ContentProvider Authorities:\n  [org.example.files]:\n    Provider{1a2b3c org.example.sister/.Files}\n",
			"org.example.sister on the device has a content provider of the same name: uninstall it first"},
	} {
		t.Run(c.name, func(t *testing.T) {
			adbtest.New(t, append(adbtest.DeviceRules(),
				adbtest.Rule{Match: `pm list packages`},
				// Not installed: nothing to keep the signer of.
				adbtest.Rule{Match: `shell dumpsys package org.example.sample$`},
				adbtest.Rule{Match: `shell dumpsys package providers$`, Out: c.providers},
				adbtest.Rule{Match: `^-s emulator-5554 install`, Err: "adb: failed to install x.apk: Failure [INSTALL_FAILED_CONFLICTING_PROVIDER: Scanning Failed.: " +
					"Can't install because provider name org.example.sample.arm32on64 (in package org.example.sample) " + c.said + "]", Code: 1})...)
			_, err := New(opts).Install(context.Background(), "emulator-5554", core.PackOptions{Input: app, HostABI: "arm64-v8a"}, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%v", err)
			}
		})
	}
}

// TestInstallSaysWhatTheDeviceGoesOverWith installs a setting into an app whose device has a value of its own for it, saved
// in the app or as a property: the result says that the app runs with that one, and says nothing of one it runs with.
func TestInstallSaysWhatTheDeviceGoesOverWith(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	opts := Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}
	const saved = "Row: 0 name=runtime, value=0.4.0, source=about\nRow: 1 name=hud, value=on, source=device\nRow: 2 name=framerate, value=30, source=device\n"
	for _, c := range []struct {
		name, installed, props, settings string
		want                             []core.Shadowed
	}{
		{"saved", "package:org.example.sample\n", "", saved, []core.Shadowed{{Key: "hud", Packed: "off", Runs: "on", Source: core.SourceDevice}}},
		{"a property", "", "[debug.arm32on64.hud]: [On]\n", "Row: 0 name=runtime, value=0.4.0, source=about\n",
			[]core.Shadowed{{Key: "hud", Packed: "off", Runs: "on", Source: core.SourceProperty}}},
		{"nothing", "", "[ro.product.model]: [Example]\n", saved, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := adbtest.New(t, append(adbtest.DeviceRules(),
				adbtest.Rule{Match: `pm list packages`, Out: c.installed},
				adbtest.Rule{Match: `^-s emulator-5554 install`, Out: "Success\n"},
				adbtest.Rule{Match: `shell getprop$`, Out: c.props},
				adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: "    versionName=1.0\n    primaryCpuAbi=arm64-v8a\n"},
				adbtest.Rule{Match: `shell content query .*org\.example\.sample\.arm32on64/settings$`, Out: c.settings})...)
			res, err := New(opts).Install(context.Background(), "emulator-5554",
				core.PackOptions{Input: app, HostABI: "arm64-v8a", Settings: core.Settings{"hud": "off", "framerate": "30", "raisetarget": "on"}}, nil)
			if err != nil || !reflect.DeepEqual(res.Shadowed, c.want) {
				t.Errorf("%+v, %v", res.Shadowed, err)
			}
			// A new app is not started to be asked.
			if c.installed == "" && c.props == "[ro.product.model]: [Example]\n" && f.Called(`content query`) {
				t.Errorf("the new app was asked")
			}
		})
	}
}
