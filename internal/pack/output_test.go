package pack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// sampleBundle writes a bundle of a base and a split with the 32-bit library.
func sampleBundle(t *testing.T, dir string) string {
	base := filepath.Join(dir, "base.apk")
	writeZip(t, base, []file{
		{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
		{"resources.arsc", read(t, "../axml/testdata/sample-resources.arsc"), zipx.Store},
		{"classes.dex", []byte("dex\n035\x00app"), zipx.Deflate},
	})
	split := filepath.Join(dir, "split.apk")
	writeZip(t, split, []file{
		{"AndroidManifest.xml", read(t, "../apk/testdata/split-manifest.bin"), zipx.Deflate},
		{"lib/armeabi-v7a/libmain.so", libMain, zipx.Store},
	})
	in := filepath.Join(dir, "sample.xapk")
	writeZip(t, in, []file{
		{"org.example.sample.apk", read(t, base), zipx.Store},
		{"config.armeabi_v7a.apk", read(t, split), zipx.Deflate},
	})
	return in
}

// TestOutputExtension refuses an output whose name says another kind of file than the one
// written: one APK goes to an .apk, a bundle to an .apks.
func TestOutputExtension(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		input, output, says string
	}{
		{sampleAPK(t, dir), "out.apks", "ends in .apk"},
		{sampleBundle(t, dir), "out.apk", "ends in .apks"},
		{sampleBundle(t, dir), "out.zip", "ends in .apks"},
	} {
		o := options(t, c.input)
		o.Output = filepath.Join(dir, c.output)
		_, err := Pack(context.Background(), o)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.output, err)
		}
		if _, serr := os.Stat(o.Output); !os.IsNotExist(serr) {
			t.Errorf("%s was written", c.output)
		}
	}
	// Upper case is the same name to a person.
	o := options(t, sampleAPK(t, dir))
	o.Output = filepath.Join(dir, "OUT.APK")
	if _, err := Pack(context.Background(), o); err != nil {
		t.Errorf("OUT.APK: %v", err)
	}
}

// TestOutputReplacesOnlyAPackedApp replaces an earlier packed file of that name, and says
// so, but refuses to write over any other file.
func TestOutputReplacesOnlyAPackedApp(t *testing.T) {
	dir := t.TempDir()
	o := options(t, sampleAPK(t, dir))
	o.Output = filepath.Join(dir, "out.apk")
	res, err := Pack(context.Background(), o)
	if err != nil || res.Replaced {
		t.Fatalf("first: replaced %v, %v", res.Replaced, err)
	}
	res, err = Pack(context.Background(), o)
	if err != nil || !res.Replaced {
		t.Fatalf("again: replaced %v, %v", res.Replaced, err)
	}
	// The original app under that name, and a file that is no app at all.
	other := filepath.Join(dir, "other.apk")
	for name, data := range map[string][]byte{"an app": read(t, o.Input), "a text": []byte("notes\n")} {
		if err := os.WriteFile(other, data, 0o644); err != nil {
			t.Fatal(err)
		}
		o.Output = other
		_, err := Pack(context.Background(), o)
		if err == nil || err.Error() != other+" exists and is not a packed app: remove it or choose another name" {
			t.Errorf("%s: %v", name, err)
		}
		if got := read(t, other); string(got) != string(data) {
			t.Errorf("%s was changed", name)
		}
	}
}
