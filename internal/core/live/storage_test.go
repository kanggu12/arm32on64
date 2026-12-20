package live

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// TestInstallGivesStorage gives an app from before Android 6 the shared storage with a new
// install, whether it is packed for it or was packed earlier. An update keeps what the
// person has set since, a device may refuse, and no other permission is ever given.
func TestInstallGivesStorage(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	// The sample asks for the phone's state and for writing to the shared storage.
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	opts := Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}
	arm64 := func(output string, s core.Settings) core.PackOptions {
		return core.PackOptions{Input: app, Output: output, HostABI: "arm64-v8a", Settings: s}
	}
	packed, err := New(opts).Pack(context.Background(), arm64("", nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	const refusal = "Operation not allowed: java.lang.SecurityException: grantRuntimePermission\n"
	for _, c := range []struct {
		name        string
		pack        core.PackOptions
		there       bool   // whether the app is on the device already
		answer      string // what pm grant says; nothing when it is done
		asks, given bool
	}{
		{"new", arm64("", nil), false, "", true, true},
		{"update", arm64("", nil), true, "", false, false},
		{"refused", arm64("", nil), false, refusal, true, false},
		{"old target kept", arm64("", core.Settings{core.KeyRaiseTarget: "off"}), false, "", false, false},
		{"packed earlier", core.PackOptions{Input: packed.Output, AsIs: true}, false, "", true, true},
		{"never packed", core.PackOptions{Input: app, AsIs: true}, false, "", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			there := adbtest.Rule{Match: `pm list packages`}
			if c.there {
				there = adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.sample\n"}
			}
			f := adbtest.New(t, append(adbtest.DeviceRules(), there,
				adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: sampleOnDevice},
				adbtest.Rule{Match: `^-s emulator-5554 install`, Out: "Success\n"},
				adbtest.Rule{Match: `shell pm grant --user \$\(am get-current-user\) org\.example\.sample android\.permission\.(READ|WRITE)_EXTERNAL_STORAGE$`, Out: c.answer})...)
			res, err := New(opts).Install(context.Background(), "emulator-5554", c.pack, nil)
			if err != nil {
				t.Fatal(err)
			}
			if res.Storage != c.given || f.Called(`pm grant `) != c.asks || f.Called(`READ_PHONE_STATE`) {
				t.Fatalf("storage %v, calls %q", res.Storage, f.Calls())
			}
		})
	}
}

// TestHostABI picks what to pack for, and sends the original app to a phone that runs it.
func TestHostABI(t *testing.T) {
	for _, c := range []struct {
		d         core.Device
		abi, says string
	}{
		{d: core.Device{Serial: "a", SDK: 37, PackABI: "arm64-v8a"}, abi: "arm64-v8a"},
		{d: core.Device{Serial: "b", SDK: 24, PackABI: "arm64-v8a"}, abi: "arm64-v8a"},
		// 64-bit, but from when every phone ran both.
		{d: core.Device{Serial: "c", SDK: 23, Android: "6.0", PackABI: "arm64-v8a"}, says: "--as-is"},
		{d: core.Device{Serial: "d", SDK: 28, ABIs: []string{"armeabi-v7a", "armeabi"}}, says: "32-bit device"},
	} {
		abi, err := hostABI(c.d)
		if abi != c.abi || (c.says == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %q, %v", c.d.Serial, abi, err)
		}
	}
}
