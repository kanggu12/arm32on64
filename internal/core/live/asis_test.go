package live

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
)

// TestInstallAsIs installs a plain app file by the very path it was given: nothing is
// packed, no key is made, and an app that was there counts as updated.
func TestInstallAsIs(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "sample.apk")
	sampleAPK(t, input)
	key := filepath.Join(dir, "config", "signing-key.pem")
	f := adbtest.New(t, append(adbtest.DeviceRules(),
		adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.sample\n"},
		adbtest.Rule{Match: `^-s emulator-5554 install -r -t `, Out: "Performing Streamed Install\nSuccess\n"},
	)...)
	res, err := New(Options{KeyPath: key}).Install(context.Background(), "emulator-5554", core.PackOptions{Input: input, AsIs: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || res.Pack.Info.Package != "org.example.sample" || res.Pack.Output != "" || res.Pack.NewKey != "" {
		t.Fatalf("result %+v", res)
	}
	// The file itself, not a copy of it: adb is given the path as it came.
	if !f.Called(`^-s emulator-5554 install -r -t ` + regexp.QuoteMeta(input) + `$`) {
		t.Fatalf("calls %q", f.Calls())
	}
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Fatalf("a key was made though nothing was signed: %v", err)
	}
}

// TestInstallAsIsBundle installs the APKs inside a bundle together, base first, from a
// work folder that is gone afterwards, and names the file that stays behind: the app asks
// for it as a packed one does.
func TestInstallAsIsBundle(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.apk")
	sampleAPK(t, base)
	data, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	split, err := os.ReadFile(filepath.Join("..", "..", "apk", "testdata", "split-manifest.bin"))
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "sample.xapk")
	out, err := os.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	// The split comes first in the file, to show that the order is made right.
	w, _ := zw.Create("config.armeabi_v7a.apk")
	inner := zip.NewWriter(w)
	iw, _ := inner.Create("AndroidManifest.xml")
	iw.Write(split)
	inner.Close()
	w, _ = zw.Create("org.example.sample.apk")
	w.Write(data)
	// A file for the phone's storage, which no install puts there.
	w, _ = zw.Create("Android/data/org.example.sample/files/levels.dat")
	w.Write([]byte("levels"))
	zw.Close()
	out.Close()
	f := adbtest.New(t, append(adbtest.DeviceRules(),
		adbtest.Rule{Match: `pm list packages`},
		adbtest.Rule{Match: `install-multiple -r -t `, Out: "Success\n"},
	)...)
	res, err := New(Options{}).Install(context.Background(), "emulator-5554", core.PackOptions{Input: input, AsIs: true}, nil)
	if err != nil || res.Updated {
		t.Fatalf("result %+v: %v", res, err)
	}
	const left = "not carried: Android/data/org.example.sample/files/levels.dat, which the bundle has for the phone's storage"
	if !slices.Contains(res.Pack.Changes, left) {
		t.Errorf("says %q, want also %q", res.Pack.Changes, left)
	}
	// Both parts in one install, since Android takes a bundle whole or not at all.
	var files []string
	for _, c := range f.Calls() {
		if _, rest, ok := strings.Cut(c, "install-multiple -r -t "); ok {
			// Cut after each .apk, not at each space: the folder's name may have one.
			for _, name := range strings.SplitAfter(rest, ".apk") {
				if name = strings.TrimSpace(name); name != "" {
					files = append(files, name)
				}
			}
		}
	}
	if len(files) != 2 || !strings.HasSuffix(files[0], "org.example.sample.apk") || !strings.HasSuffix(files[1], "config.armeabi_v7a.apk") {
		t.Fatalf("installed %q", files)
	}
	if _, err := os.Stat(filepath.Dir(files[0])); !os.IsNotExist(err) {
		t.Fatalf("the work folder is still there: %v", err)
	}
}

// TestInstallTellsWhatTheDeviceAsks says, while the install waits, that Google Play Protect asks the person on the device,
// once, and nothing of the kind where nothing is asked.
func TestInstallTellsWhatTheDeviceAsks(t *testing.T) {
	for _, asks := range []bool{true, false} {
		dir := t.TempDir()
		input := filepath.Join(dir, "sample.apk")
		sampleAPK(t, input)
		// The window in front, as a phone with the Play Store's question over the home screen says it.
		front := "  mCurrentFocus=Window{42948f4 u0 com.sec.android.app.launcher/com.sec.android.app.launcher.Launcher}\n"
		if asks {
			front = "  mCurrentFocus=Window{42948f4 u0 com.android.vending/com.google.android.finsky.protectdialogs.activity.PlayProtectDialogsActivity}\n"
		}
		adbtest.New(t, append(adbtest.DeviceRules(),
			adbtest.Rule{Match: `pm list packages`},
			adbtest.Rule{Match: `shell dumpsys window \| grep mCurrentFocus$`, Out: front},
			// Long enough for two looks.
			adbtest.Rule{Match: `^-s emulator-5554 install -r -t `, Out: "Performing Streamed Install\nSuccess\n", Wait: 5000},
		)...)
		var told []string
		progress := func(s core.Step) {
			if s.Asks != "" {
				told = append(told, s.Asks)
			}
		}
		if _, err := New(Options{}).Install(context.Background(), "emulator-5554", core.PackOptions{Input: input, AsIs: true}, progress); err != nil {
			t.Fatal(err)
		}
		if asks && (len(told) != 1 || !strings.Contains(told[0], "Google Play Protect asks about the app on the device")) {
			t.Fatalf("told %q", told)
		}
		if !asks && len(told) != 0 {
			t.Fatalf("told %q with nothing asked", told)
		}
	}
}
