package apk

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// smallInner lets an APK inside a bundle come to 1 MiB beyond 32 times its compressed size, for the rest of the test.
func smallInner(t *testing.T) {
	slack := innerSlack
	innerSlack = 1 << 20
	t.Cleanup(func() { innerSlack = slack })
}

// zeros is an APK that is mostly zeros: a split whose entry deflates to almost nothing.
func zeros(t *testing.T, dir string, size int) []byte {
	return zipBytes(t, dir, []entry{
		{"AndroidManifest.xml", readTestdata(t, "testdata/split-manifest.bin"), zipx.Deflate},
		{"assets/zeros", make([]byte, size), zipx.Store},
	})
}

// TestBundleThatFillsTheDisk refuses a bundle whose compressed APKs would unpack to far more than any app, one alone or all
// of them together, before it writes them, and says the file is not right rather than that the disk is full.
func TestBundleThatFillsTheDisk(t *testing.T) {
	smallInner(t)
	dir := t.TempDir()
	base := zipBytes(t, dir, baseEntries(t))
	// One split of 40 MiB of zeros, a few KB once deflated.
	in, err := openBundleOf(t, "bomb.apks", []entry{{"splits/base-master.apk", base, zipx.Store},
		{"splits/base-armeabi_v7a.apk", zeros(t, dir, 40<<20), zipx.Deflate}})
	if err == nil {
		t.Fatalf("opened, with %d APKs", len(in.APKs))
	}
	want := "splits/base-armeabi_v7a.apk inside bomb.apks would unpack to 40.0 MB from "
	if !strings.Contains(err.Error(), want) || !strings.HasSuffix(err.Error(), ", which no app does: the file is damaged, or made to fill the disk") ||
		strings.Contains(err.Error(), "space") {
		t.Errorf("%v", err)
	}
	// Three of 900 KB each fit one by one, and not together.
	entries := []entry{{"splits/base-master.apk", base, zipx.Store}}
	for _, name := range []string{"a", "b", "c"} {
		entries = append(entries, entry{"asset-slices/" + name + ".apk", zeros(t, dir, 900<<10), zipx.Deflate})
	}
	if _, err := openBundleOf(t, "many.apks", entries); err == nil || !strings.Contains(err.Error(), "which no app does") {
		t.Errorf("three together: %v", err)
	}
	// One of them alone is an app's.
	if _, err := openBundleOf(t, "one.apks", entries[:2]); err != nil {
		t.Errorf("one alone: %v", err)
	}
	// Nothing was left in the temporary folder by those it refused.
	left, _ := filepath.Glob(filepath.Join(os.TempDir(), "arm32on64-in-*", "*"))
	for _, f := range left {
		if st, err := os.Stat(f); err == nil && st.Size() > 1<<20 {
			t.Errorf("%s was left, %d bytes", f, st.Size())
		}
	}
}

// TestBundleThatSaysLessThanItHas stops at the size an APK inside a bundle says it has, and calls the file damaged.
func TestBundleThatSaysLessThanItHas(t *testing.T) {
	dir := t.TempDir()
	base := zipBytes(t, dir, baseEntries(t))
	split := zeros(t, dir, 4<<20)
	p := filepath.Join(dir, "lies.apks")
	writeZip(t, p, []entry{{"splits/base-master.apk", base, zipx.Store}, {"splits/base-armeabi_v7a.apk", split, zipx.Deflate}})
	data := readTestdata(t, p)
	// The split's size, as its local header and the directory both say it, made 1 MiB.
	name := []byte("splits/base-armeabi_v7a.apk")
	var size [4]byte
	size[0], size[1], size[2], size[3] = byte(len(split)), byte(len(split)>>8), byte(len(split)>>16), byte(len(split)>>24)
	changed := 0
	for at := 0; ; {
		i := bytes.Index(data[at:], name)
		if i < 0 {
			break
		}
		at += i + len(name)
		// The uncompressed size is 4 bytes after the compressed one, which ends 2 or 4 fields before the name.
		for back := 4; back <= 30; back++ {
			if bytes.Equal(data[at-len(name)-back:at-len(name)-back+4], size[:]) {
				copy(data[at-len(name)-back:], []byte{0, 0, 0x10, 0})
				changed++
				break
			}
		}
	}
	if changed != 2 {
		t.Fatalf("the size was found %d times", changed)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if in, err := Open(p); err == nil {
		in.Close()
		t.Fatal("opened")
	} else if !strings.Contains(err.Error(), "lies.apks is damaged") {
		t.Errorf("%v", err)
	}
}
