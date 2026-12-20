package live

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// sampleAPK writes a small 32-bit app to path: the axml package's sample manifest and
// resources, a dex file and one 32-bit library.
func sampleAPK(t *testing.T, path string) {
	t.Helper()
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join("..", "..", "axml", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for _, e := range []struct {
		name string
		data []byte
	}{
		{"AndroidManifest.xml", read("sample-manifest.bin")},
		{"resources.arsc", read("sample-resources.arsc")},
		{"classes.dex", []byte("dex\n035\x00app")},
		{"lib/armeabi-v7a/libmain.so", []byte("\x7fELF main")},
	} {
		ew, err := w.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		ew.Write(e.data)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestNewKeyReportedOnce makes the key with the first app packed and says where it is,
// then never again; a file that is not an app makes no key. The folders have spaces and
// letters outside ASCII in their names, as home folders often do.
func TestNewKeyReportedOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Données de test", "설정 폴더")
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	key := filepath.Join(dir, "config", "arm32on64", "signing-key.pem")
	s := New(Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: key})
	ctx := context.Background()
	// Not an app: refused before any key is made, so the key is announced with a real pack.
	bad := filepath.Join(dir, "not an app.apk")
	if err := os.WriteFile(bad, []byte("PK\x03\x04 cut short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pack(ctx, core.PackOptions{Input: bad}, nil); err == nil {
		t.Fatal("packed a file that is not an app")
	}
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Fatalf("a key was made for a file that is not an app: %v", err)
	}
	app := filepath.Join(dir, "My Game 한글.apk")
	sampleAPK(t, app)
	first, err := s.Pack(ctx, core.PackOptions{Input: app, HostABI: "arm64-v8a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.NewKey != key {
		t.Fatalf("the first pack reported the key as %q", first.NewKey)
	}
	if _, err := os.Stat(first.Output); err != nil || filepath.Dir(first.Output) != dir {
		t.Fatalf("output %q: %v", first.Output, err)
	}
	again, err := s.Pack(ctx, core.PackOptions{Input: app, HostABI: "arm64-v8a", Output: filepath.Join(dir, "again.apk")}, nil)
	if err != nil || again.NewKey != "" {
		t.Fatalf("the second pack: %q, %v", again.NewKey, err)
	}
}

// TestNoKeyForARefusal makes no key, and speaks of none, when there is nothing to sign: the first words of a first use
// would be about a key to keep a copy of, for an app that was not packed.
func TestNoKeyForARefusal(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	key := filepath.Join(dir, "config", "signing-key.pem")
	s := New(Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: key})
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	// The same app with 64-bit code beside: it needs no packing.
	both := filepath.Join(dir, "both.apk")
	addEntry(t, app, both, "lib/arm64-v8a/libmain.so")
	for name, o := range map[string]core.PackOptions{
		"64-bit code":         {Input: both, HostABI: "arm64-v8a"},
		"no folder for it":    {Input: app, HostABI: "arm64-v8a", Output: filepath.Join(dir, "none", "packed.apk")},
		"a wrong output name": {Input: app, HostABI: "arm64-v8a", Output: filepath.Join(dir, "packed.zip")},
	} {
		res, err := s.Pack(context.Background(), o, nil)
		if err == nil || res.NewKey != "" {
			t.Errorf("%s: key %q, %v", name, res.NewKey, err)
		}
		if _, err := os.Stat(key); !os.IsNotExist(err) {
			t.Fatalf("%s: a key was made: %v", name, err)
		}
	}
}

// addEntry copies a zip with one more entry.
func addEntry(t *testing.T, from, to, name string) {
	t.Helper()
	r, err := zip.OpenReader(from)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	f, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for _, e := range r.File {
		if err := w.Copy(e); err != nil {
			t.Fatal(err)
		}
	}
	e, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	e.Write([]byte("\x7fELF"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestInstallSaysWhatRoomItLacks has a full phone refuse the install, in the words of Android 15, which has no code for it:
// the error says how much to free, by the app's size and what Android keeps free.
func TestInstallSaysWhatRoomItLacks(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	for df, want := range map[string]string{
		// 9.5 GB, of which 195 MB are free: 5% of it, 488 MB, stays free.
		"Filesystem       1K-blocks    Used Available Use% Mounted on\n/dev/block/dm-45  10000000 9800000 200000 98% /data/user/0\n": `^install failed: the device is out of storage: the app takes about [1-9] MB there, and Android keeps 489 MB of it free: free 29[0-9] MB more, then install again \(not enough space\)$`,
		// 100 GB with 2 GB free: 500 MB stays free, and by the numbers the app fits.
		"Filesystem 1K-blocks Used Available Use% Mounted on\n/dev/block/dm-4 104857600 102760448 2097152 98% /data\n": `^install failed: the device is out of storage, with 2048 MB free: free some more, then install again \(not enough space\)$`,
		// No word of the room: what Android said.
		"": `^install failed: the device is out of storage \(not enough space\)$`,
	} {
		adbtest.New(t, append(adbtest.DeviceRules(),
			adbtest.Rule{Match: `pm list packages`},
			// Not installed: nothing to keep the signer of.
			adbtest.Rule{Match: `shell dumpsys package org.example.sample$`},
			adbtest.Rule{Match: `^-s emulator-5554 install`, Err: "adb: failed to install x.apk: \nException occurred while executing 'install':\n" +
				"android.os.ParcelableException: java.io.IOException: Requested internal only, but not enough space\n", Code: 1},
			adbtest.Rule{Match: `^-s emulator-5554 shell df -k /data$`, Out: df},
		)...)
		_, err := New(Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}).Install(context.Background(), "emulator-5554",
			core.PackOptions{Input: app, HostABI: "arm64-v8a"}, nil)
		if err == nil || !regexp.MustCompile(want).MatchString(err.Error()) {
			t.Errorf("with %q: %v", df, err)
		}
	}
}

// TestNewKeyToldWithFailure says where the key made on the way is when the install after it
// fails: no later pack makes one to tell about.
func TestNewKeyToldWithFailure(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	adbtest.New(t, append(adbtest.DeviceRules(),
		adbtest.Rule{Match: `pm list packages`},
		adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: "Packages:\n"},
		adbtest.Rule{Match: `^-s emulator-5554 install`, Err: "adb: failed to install x.apk: Failure [INSTALL_FAILED_INSUFFICIENT_STORAGE]", Code: 1},
	)...)
	key := filepath.Join(dir, "signing-key.pem")
	var steps []core.Step
	res, err := New(Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: key}).Install(context.Background(), "emulator-5554",
		core.PackOptions{Input: app, HostABI: "arm64-v8a"}, func(s core.Step) { steps = append(steps, s) })
	if err == nil || res.Pack.NewKey != key {
		t.Fatalf("key %q, %v", res.Pack.NewKey, err)
	}
	if _, err := os.Stat(key); err != nil {
		t.Fatal(err)
	}
	// adb does not say how far an install is: no share of it is claimed.
	if last := steps[len(steps)-1]; last.Name != "Installing" || last.Total != 0 {
		t.Errorf("the last step is %+v", last)
	}
}
