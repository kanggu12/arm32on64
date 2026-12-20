package live

import (
	"context"
	"path/filepath"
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
