package apk

import (
	"bytes"
	"image"
	"image/png"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// allocated is how many bytes fn allocates, all of them, freed or not.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestManifestThatFillsMemory refuses an app whose manifest's strings would come to terabytes, with words that say so, and
// without taking more memory than a few times the manifest.
func TestManifestThatFillsMemory(t *testing.T) {
	var err error
	used := allocated(func() { _, err = Inspect("testdata/pool-bomb.apk") })
	if err == nil || !strings.Contains(err.Error(), "pool-bomb.apk: the manifest cannot be read: its strings would come to far more than the room they take") {
		t.Errorf("%v", err)
	}
	// The manifest is 16 MB, read once and then parsed: about 100 MB in all, more with the race detector. Before, it took
	// all there was.
	if used > 256<<20 {
		t.Errorf("%d MB taken", used>>20)
	}
}

// TestIconTooLargeToBeOne leaves an app without an icon whose picture says more pixels than any icon has, before it is
// decoded: a few MB of PNG can say 40000 a side.
func TestIconTooLargeToBeOne(t *testing.T) {
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, iconMost+1, 1))); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "wide.apk")
	entries := baseEntries(t, "lib/armeabi-v7a/libgame.so")
	for i, e := range entries {
		if e.name == "res/mipmap-mdpi-v4/ic_launcher.png" {
			entries[i] = entry{e.name, wide.Bytes(), zipx.Store}
		}
	}
	writeZip(t, p, entries)
	info, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.IconPNG != nil || info.Label != "Sample App" {
		t.Errorf("icon of %d bytes, label %q", len(info.IconPNG), info.Label)
	}
	// One as large as stores take is an icon.
	wide.Reset()
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 1024, 1024))); err != nil {
		t.Fatal(err)
	}
	for i, e := range entries {
		if e.name == "res/mipmap-mdpi-v4/ic_launcher.png" {
			entries[i] = entry{e.name, wide.Bytes(), zipx.Store}
		}
	}
	p = filepath.Join(dir, "icon.apk")
	writeZip(t, p, entries)
	if info, err = Inspect(p); err != nil || info.IconPNG == nil {
		t.Errorf("no icon: %v", err)
	}
}
