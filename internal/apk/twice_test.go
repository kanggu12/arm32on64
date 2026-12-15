package apk

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// zipWithTwice is a zip of entries in which the standard writer lets a name come twice,
// as some tools that make app files do.
func zipWithTwice(t *testing.T, entries []entry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		f, err := w.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		f.Write(e.data)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestEntryTwice refuses an app file with an entry of one name twice when it is opened,
// naming the file and the entry: Android refuses such an app, and packing could not say
// which copy it took.
func TestEntryTwice(t *testing.T) {
	dir := t.TempDir()
	twice := append(baseEntries(t, "lib/armeabi-v7a/libgame.so"), entry{"lib/armeabi-v7a/libgame.so", []byte("\x7fELF other"), zip.Store})
	plain := filepath.Join(dir, "game.apk")
	if err := os.WriteFile(plain, zipWithTwice(t, twice), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(plain); err == nil || err.Error() != "game.apk has lib/armeabi-v7a/libgame.so twice, which Android does not install: get the app file again" {
		t.Errorf("plain: %v", err)
	}
	// Inside a bundle, the APK it is in is named too.
	bundle := filepath.Join(dir, "game.xapk")
	inner := zipWithTwice(t, twice)
	if err := os.WriteFile(bundle, zipWithTwice(t, []entry{{"base.apk", inner, zip.Store}}), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bundle); err == nil || err.Error() != "base.apk inside game.xapk has lib/armeabi-v7a/libgame.so twice, which Android does not install: get the app file again" {
		t.Errorf("bundle: %v", err)
	}
	// And the bundle itself may have a name twice.
	if err := os.WriteFile(bundle, zipWithTwice(t, []entry{{"base.apk", zipBytes(t, dir, baseEntries(t)), zip.Store}, {"base.apk", inner, zip.Store}}), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bundle); err == nil || err.Error() != "game.xapk has base.apk twice: make the bundle again" {
		t.Errorf("bundle twice: %v", err)
	}
}
