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

// TestBundleOfManyManifests refuses a bundle whose splits' manifests come to more than any app's, each within what one
// manifest may be, before it reads past what it allows: a bundle of a few MB took gigabytes, a split at a time.
func TestBundleOfManyManifests(t *testing.T) {
	dir := t.TempDir()
	base := zipBytes(t, dir, baseEntries(t))
	// A split whose manifest is 12 MB: a real one, and zeros after it, which deflate to almost nothing and which a reader
	// of binary XML passes over, as Android does.
	manifest := append(readTestdata(t, "testdata/split-manifest.bin"), make([]byte, 12<<20)...)
	split := zipBytes(t, dir, []entry{{"AndroidManifest.xml", manifest, zipx.Deflate}})
	entries := []entry{{"splits/base-master.apk", base, zipx.Store}}
	for _, name := range []string{"a", "b", "c", "d"} {
		entries = append(entries, entry{"splits/base-" + name + ".apk", split, zipx.Store})
	}
	// Two of them are read, and the third is refused by what it says, before it is read.
	if _, err := openBundleOf(t, "many.apks", entries); err == nil ||
		!strings.Contains(err.Error(), "many.apks: its APKs' manifests come to more than 32 MB together, which no app's do") {
		t.Errorf("%v", err)
	}
	// Two of them are an app's.
	if _, err := openBundleOf(t, "two.apks", entries[:3]); err != nil {
		t.Errorf("two of them: %v", err)
	}
}
