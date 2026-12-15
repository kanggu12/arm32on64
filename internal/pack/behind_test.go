package pack

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// changesOf packs the app and gives the result's lines, after checking that the plan has the same ones.
func changesOf(t *testing.T, o Options, what string) string {
	t.Helper()
	plan, err := Preview(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	says := func(lines []string) bool {
		return slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, what) })
	}
	if says(plan.Changes) != says(res.Changes) {
		t.Errorf("the plan has %q\npacking made %q", plan.Changes, res.Changes)
	}
	return strings.Join(res.Changes, "\n")
}

// TestSaysWhatStaysBehind names an expansion file beside the APK that the packed app in another folder will not have:
// install finds it beside the app it installs, and nowhere else.
func TestSaysWhatStaysBehind(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	o := options(t, sampleAPK(t, dir))
	const obb = "main.7.org.example.sample.obb"
	if err := os.WriteFile(filepath.Join(dir, obb), []byte("level data"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Beside the input it is beside the packed app too.
	if c := changesOf(t, o, obb); strings.Contains(c, obb) {
		t.Errorf("in the same folder: %s", c)
	}
	o.Output = filepath.Join(other, "packed.apk")
	want := obb + " stays in " + dir + ": install finds it only beside the packed app"
	if c := changesOf(t, o, obb); !strings.Contains(c, want) {
		t.Errorf("in another folder: %s\nwant %s", c, want)
	}
	// Copied there since.
	if err := os.WriteFile(filepath.Join(other, obb), []byte("level data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := changesOf(t, o, obb); strings.Contains(c, obb) {
		t.Errorf("copied there: %s", c)
	}
}

// TestSaysWhatIsNotCarried names the files a bundle has for the phone's storage, which go nowhere: an app that lacks
// its data would look like one that packing broke.
func TestSaysWhatIsNotCarried(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "sample.xapk")
	writeZip(t, in, []file{
		{"base.apk", read(t, sampleAPK(t, dir)), zipx.Store},
		{"manifest.json", []byte("{}"), zipx.Deflate},
		{"icon.png", []byte("png"), zipx.Store},
		{"Android/obb/org.example.sample/data.obb", []byte("obb"), zipx.Store},
		{"Android/data/org.example.sample/files/level1.dat", []byte("one"), zipx.Store},
		{"Android/data/org.example.sample/files/level2.dat", []byte("two"), zipx.Store},
	})
	const want = "not carried: Android/data/org.example.sample/files/level1.dat and 1 more, which the bundle has for the phone's storage"
	if c := changesOf(t, options(t, in), "not carried"); !strings.Contains(c, want) || strings.Contains(c, "data.obb") || strings.Contains(c, "icon") {
		t.Errorf("%s\nwant %s", c, want)
	}
}
