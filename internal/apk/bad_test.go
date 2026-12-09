package apk

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBadFiles says in one sentence what is wrong with a file that is not a readable app,
// and what to do about it.
func TestBadFiles(t *testing.T) {
	dir := t.TempDir()
	// A real app's bytes, as a store would send them.
	var good bytes.Buffer
	w := zip.NewWriter(&good)
	e, _ := w.CreateHeader(&zip.FileHeader{Name: "AndroidManifest.xml", Method: zip.Store})
	e.Write(readTestdata(t, filepath.Join("..", "axml", "testdata", "sample-manifest.bin")))
	w.Close()
	whole := good.Bytes()
	// The same with one byte of the manifest changed: its checksum no longer matches.
	damaged := bytes.Clone(whole)
	damaged[len("PK\x03\x04")+26+len("AndroidManifest.xml")+40] ^= 0xff
	files := map[string][]byte{
		"empty.apk":     nil,
		"cut.apk":       whole[:len(whole)/2],
		"notes.apk":     []byte("these are not an app"),
		"damaged.apk":   damaged,
		"whole.apk":     whole,
		"cut-xapk.xapk": whole[:40],
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, want string }{
		{"empty.apk", "empty.apk is empty: download it again"},
		{"cut.apk", "cut.apk is cut short or damaged"},
		{"cut-xapk.xapk", "cut-xapk.xapk is cut short or damaged"},
		{"notes.apk", "notes.apk is not an app file: arm32on64 takes .apk, .xapk, .apks and .apkm files"},
		{"damaged.apk", "damaged.apk is damaged (reading AndroidManifest.xml: zip: checksum error): download it again"},
		{"missing.apk", "there is no file " + filepath.Join(dir, "missing.apk") + ": check its name and folder"},
		{"", "is a folder: give the app file in it"},
	} {
		in, err := Open(filepath.Join(dir, tc.name))
		if err == nil {
			in.Close()
			t.Errorf("%s opened", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	// The whole one opens: the test's own files are right.
	in, err := Open(filepath.Join(dir, "whole.apk"))
	if err != nil {
		t.Fatal(err)
	}
	in.Close()
}
