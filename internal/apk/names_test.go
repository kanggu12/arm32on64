package apk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// splitAPK is a split with the sample app's 32-bit library.
func splitAPK(t *testing.T, dir string) []byte {
	return zipBytes(t, dir, []entry{
		{"AndroidManifest.xml", readTestdata(t, "testdata/split-manifest.bin"), zipx.Deflate},
		{"lib/armeabi-v7a/libgame.so", []byte("\x7fELF"), zipx.Store},
	})
}

// openBundleOf opens a bundle of the entries, closed when the test ends.
func openBundleOf(t *testing.T, name string, entries []entry) (*Input, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	writeZip(t, p, entries)
	in, err := Open(p)
	if err == nil {
		t.Cleanup(func() { in.Close() })
	}
	return in, err
}

// names lists the APKs of an input, in order.
func names(in *Input) string {
	var out []string
	for _, a := range in.APKs {
		out = append(out, a.Name)
	}
	return strings.Join(out, " ")
}

// TestNamesInBundle holds that no name in a bundle leads out of the folder its APKs are
// written to, on any system, or makes two of them one file.
func TestNamesInBundle(t *testing.T) {
	dir := t.TempDir()
	base, split := zipBytes(t, dir, baseEntries(t)), splitAPK(t, dir)
	for _, c := range []struct {
		name, base, split, want string
	}{
		{"folders with backslashes", `apks\base.apk`, `..\..\..\evil.apk`, "base.apk evil.apk"},
		{"what Windows keeps for itself", "C:base.apk", "a\nb?.apk", "C_base.apk a_b_.apk"},
		{"one name in two folders", "a/master.apk", "b/Master.apk", "master.apk Master-2.apk"},
	} {
		in, err := openBundleOf(t, "sample.apks", []entry{{c.base, base, zipx.Store}, {c.split, split, zipx.Store}})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := names(in); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		// Written out, each is a file right in the folder.
		out := t.TempDir()
		files, err := in.APKFiles(out)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		for _, f := range files {
			if filepath.Dir(f) != out {
				t.Errorf("%s: %s is outside %s", c.name, f, out)
			}
		}
	}
}

// TestExpansionFileNames refuses a bundle whose expansion file has a name the packed app would not take, before
// anything is packed, and takes every name it would.
func TestExpansionFileNames(t *testing.T) {
	base := zipBytes(t, t.TempDir(), baseEntries(t, "lib/armeabi-v7a/libgame.so"))
	for name, ok := range map[string]bool{
		"main.7.org.example.sample.obb":                        true,
		`Android\obb\org.example.sample\patch.7.sample.obb`:    true,
		"main.1.org.example.sample.obb;id>x;.obb":              false,
		"main.$(id).org.example.sample.obb":                    false,
		"Android/obb/org.example.sample/main 7.sample.obb":     true,
		"Android/obb/org.example.sample/data.obb":              true,
		"Android/obb/org.example.sample/데이터.OBB":               true,
		"Android/obb/org.example.sample/-rf.obb":               false,
		"Android/obb/org.example.sample/main.7.sample\x1b.obb": false,
	} {
		in, err := openBundleOf(t, "sample.xapk", []entry{{"base.apk", base, zipx.Store}, {name, []byte("obb"), zipx.Store}})
		if ok != (err == nil) {
			t.Errorf("%q: %v", name, err)
			continue
		}
		if ok && (len(in.OBBs) != 1 || strings.ContainsAny(in.OBBs[0].Name, `/\`)) {
			t.Errorf("%q: %+v", name, in.OBBs)
		}
		if !ok && !strings.Contains(err.Error(), "rename it to main.") {
			t.Errorf("%q: %v", name, err)
		}
	}
}

// TestBundleLayouts reads bundles as macOS and bundletool write them.
func TestBundleLayouts(t *testing.T) {
	dir := t.TempDir()
	base, split := zipBytes(t, dir, baseEntries(t)), splitAPK(t, dir)
	// Zipped again on a Mac: each file has a twin that is no app file.
	in, err := openBundleOf(t, "sample.xapk", []entry{
		{"base.apk", base, zipx.Store}, {"config.apk", split, zipx.Store},
		{"__MACOSX/._base.apk", []byte("\x00\x05\x16\x07"), zipx.Store}, {"._config.apk", []byte("\x00\x05\x16\x07"), zipx.Store},
		{"__MACOSX/Android/obb/._main.7.org.example.sample.obb", []byte("\x00"), zipx.Store},
	})
	if err != nil {
		t.Fatal(err)
	}
	if names(in) != "base.apk config.apk" || len(in.OBBs) != 0 {
		t.Errorf("from a Mac: %s, %d expansion files", names(in), len(in.OBBs))
	}
	// bundletool's: the splits for two ranges of Android versions, and whole APKs for old ones.
	in, err = openBundleOf(t, "sample.apks", []entry{
		{"toc.pb", []byte("x"), zipx.Store},
		{"splits/base-master_2.apk", base, zipx.Store}, {"splits/base-armeabi_v7a_2.apk", split, zipx.Store},
		{"splits/base-master.apk", base, zipx.Store}, {"splits/base-armeabi_v7a.apk", split, zipx.Store},
		{"standalones/standalone-armeabi_v7a.apk", base, zipx.Store},
	})
	if err != nil {
		t.Fatal(err)
	}
	if names(in) != "base-master.apk base-armeabi_v7a.apk" {
		t.Errorf("from bundletool: %s", names(in))
	}
	// An asset pack is a split of its own, and the app looks for its files.
	in, err = openBundleOf(t, "sample.apks", []entry{
		{"splits/base-master.apk", base, zipx.Store}, {"asset-slices/pack-master.apk", split, zipx.Store},
	})
	if err != nil {
		t.Fatal(err)
	}
	if names(in) != "base-master.apk pack-master.apk" {
		t.Errorf("with an asset pack: %s", names(in))
	}
}

// TestExpansionFilesBeside finds the expansion files next to an APK whatever the folder is
// called, and no file that only looks like one.
func TestExpansionFilesBeside(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Games [2012]")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "sample.apk")
	writeZip(t, p, baseEntries(t, "lib/armeabi-v7a/libgame.so"))
	for _, n := range []string{"patch.8.org.example.sample.obb", "main.7.org.example.sample.obb", "main.7;id.org.example.sample.obb", "main.7.org.example.other.obb"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("obb"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	in, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if len(in.OBBs) != 2 || in.OBBs[0].Name != "main.7.org.example.sample.obb" || in.OBBs[1].Name != "patch.8.org.example.sample.obb" {
		t.Fatalf("%+v", in.OBBs)
	}
}

// TestAPKFilesForADB gives adb a file that ends in .apk, the only kind it installs.
func TestAPKFilesForADB(t *testing.T) {
	dir := t.TempDir()
	for name, copied := range map[string]bool{"sample.apk": false, "SAMPLE.APK": false, "sample.apk.1": true, "sample": true} {
		p := filepath.Join(dir, name)
		writeZip(t, p, baseEntries(t))
		in, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		files, err := in.APKFiles(t.TempDir())
		if err != nil || len(files) != 1 || !strings.EqualFold(filepath.Ext(files[0]), ".apk") || (files[0] != p) != copied {
			t.Errorf("%s: %v %v", name, files, err)
		}
		in.Close()
	}
}
