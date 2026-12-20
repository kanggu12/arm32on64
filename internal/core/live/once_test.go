package live

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// written is how many bytes this process has written so far, as Linux counts them.
func written(t *testing.T) int64 {
	t.Helper()
	data, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Skip("no /proc/self/io to count writes with")
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "wchar: "); ok {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Skip("no wchar in /proc/self/io")
	return 0
}

// TestBundleUnpackedOnce opens a bundle whose APKs are compressed once for an install:
// the check before packing, the packing and the copy of the expansion files all read the
// same unpacked APK, which can be as large as the app.
func TestBundleUnpackedOnce(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	manifest, err := os.ReadFile(filepath.Join("..", "..", "axml", "testdata", "sample-manifest.bin"))
	if err != nil {
		t.Fatal(err)
	}
	// 8 MiB that do not compress, in an APK compressed inside the bundle.
	blob := make([]byte, 8<<20)
	if _, err := rand.Read(blob); err != nil {
		t.Fatal(err)
	}
	var app bytes.Buffer
	zw := zip.NewWriter(&app)
	for _, e := range []struct {
		name string
		data []byte
	}{
		{"AndroidManifest.xml", manifest},
		{"classes.dex", []byte("dex\n035\x00app")},
		{"lib/armeabi-v7a/libmain.so", []byte("\x7fELF main")},
		{"assets/blob.bin", blob},
	} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(e.data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "sample.xapk")
	if err := os.WriteFile(input, bundle(t, map[string][]byte{"org.example.sample.apk": app.Bytes()}), 0o644); err != nil {
		t.Fatal(err)
	}
	adbtest.New(t, append(adbtest.DeviceRules(),
		adbtest.Rule{Match: `pm list packages`},
		adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: "Packages:\n"},
		adbtest.Rule{Match: `^-s emulator-5554 install`, Out: "Success\n"},
		adbtest.Rule{Match: `shell pm grant`})...)
	before := written(t)
	_, err = New(Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}).Install(
		context.Background(), "emulator-5554", core.PackOptions{Input: input, HostABI: "arm64-v8a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Once unpacked and once packed: two app sizes, with room for the small files.
	if n := written(t) - before; n > int64(len(app.Bytes()))*5/2 {
		t.Fatalf("wrote %d bytes for an app of %d", n, len(app.Bytes()))
	}
}
