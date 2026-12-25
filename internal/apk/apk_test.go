package apk

import (
	"bytes"
	"compress/flate"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// readTestdata reads a file another package's tests keep, or this package's.
func readTestdata(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// iconPNG is a 256-pixel square icon, larger than iconSize so that it gets shrunk.
func iconPNG(t *testing.T) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			img.Set(x, y, color.NRGBA{40, 120, 200, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// entry is one file to put in a test zip.
type entry struct {
	name   string
	data   []byte
	method uint16
}

// writeZip writes a zip of entries to path.
func writeZip(t *testing.T, path string, entries []entry) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zipx.NewWriter(f, flate.DefaultCompression)
	for _, e := range entries {
		if err := w.Add(e.name, e.data, e.method); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// baseEntries are a base APK with the sample manifest, its table and icon, and code.
func baseEntries(t *testing.T, libs ...string) []entry {
	es := []entry{
		{"AndroidManifest.xml", readTestdata(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
		{"resources.arsc", readTestdata(t, "../axml/testdata/sample-resources.arsc"), zipx.Store},
		{"res/mipmap-mdpi-v4/ic_launcher.png", iconPNG(t), zipx.Store},
		{"classes.dex", []byte("dex\n035\x00"), zipx.Deflate},
	}
	for _, l := range libs {
		es = append(es, entry{l, []byte("\x7fELF"), zipx.Store})
	}
	return es
}

// zipBytes returns the bytes of a zip of entries.
func zipBytes(t *testing.T, dir string, entries []entry) []byte {
	t.Helper()
	p := filepath.Join(dir, "tmp.zip")
	writeZip(t, p, entries)
	data := readTestdata(t, p)
	os.Remove(p)
	return data
}

// TestPlainAPK inspects one APK with Unity's libraries and an expansion file beside it.
func TestPlainAPK(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.apk")
	writeZip(t, p, baseEntries(t, "lib/armeabi-v7a/libunity.so", "lib/armeabi-v7a/libil2cpp.so", "lib/armeabi-v7a/libmain.so"))
	os.WriteFile(filepath.Join(dir, "main.7.org.example.sample.obb"), []byte("obb"), 0o644)
	// Another app's expansion file is not this one's.
	os.WriteFile(filepath.Join(dir, "main.7.org.example.other.obb"), []byte("obb"), 0o644)
	info, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Package != "org.example.sample" || info.Label != "Sample App" || info.VersionName != "1.2.3" || info.VersionCode != 7 {
		t.Fatalf("identity: %+v", info)
	}
	if info.MinSDK != 9 || info.TargetSDK != 19 || info.Engine != "unity-il2cpp" || info.Has64 || info.Packed {
		t.Fatalf("code: %+v", info)
	}
	if !reflect.DeepEqual(info.ABIs, []string{"armeabi-v7a"}) || !reflect.DeepEqual(info.OBBs, []string{"main.7.org.example.sample.obb"}) {
		t.Fatalf("abis %v obbs %v", info.ABIs, info.OBBs)
	}
	if info.Splits != nil {
		t.Fatalf("a plain APK has no splits: %v", info.Splits)
	}
	img, err := png.Decode(bytes.NewReader(info.IconPNG))
	if err != nil || img.Bounds().Dx() != iconSize {
		t.Fatalf("icon: %v", err)
	}
}

// TestEngine names an app's engine by the library that engine always ships, in the names
// real builds give them.
func TestEngine(t *testing.T) {
	for _, c := range []struct {
		want string
		libs []string
	}{
		{core.EngineUnityIL2CPP, []string{"libunity.so", "libil2cpp.so", "libmain.so"}},
		{core.EngineUnityMono, []string{"libunity.so", "libmonobdwgc-2.0.so"}},
		// Xamarin ships the same Mono without Unity.
		{core.EngineNative, []string{"libmonosgen-2.0.so"}},
		{core.EngineUnreal, []string{"libUE4.so"}},
		{core.EngineGodot, []string{"libgodot_android.so"}},
		{core.EngineCocos, []string{"libcocos2dcpp.so"}},
		{core.EngineLibGDX, []string{"libgdx.so", "libgdx-freetype.so"}},
		{core.EngineFlutter, []string{"libapp.so", "libflutter.so"}},
		// Qt puts the ABI in the name from 5.14 on.
		{core.EngineQt, []string{"libQt5Core_armeabi-v7a.so"}},
		{core.EngineQt, []string{"libQt5Core.so", "libgnustl_shared.so"}},
		{core.EngineSDL, []string{"libSDL2.so", "libmain.so"}},
		{core.EngineSDL, []string{"libsdl-1.2.so", "libapplication.so"}},
		// An engine over SDL is named, not SDL.
		{core.EngineCocos, []string{"libSDL2.so", "libcocos2djs.so"}},
		{core.EngineNative, []string{"libgame.so"}},
		{"", nil},
	} {
		p := filepath.Join(t.TempDir(), "sample.apk")
		libs := make([]string, 0, len(c.libs))
		for _, l := range c.libs {
			libs = append(libs, "lib/armeabi-v7a/"+l)
		}
		writeZip(t, p, baseEntries(t, libs...))
		info, err := Inspect(p)
		if err != nil || info.Engine != c.want {
			t.Errorf("%v: engine %q, want %q (%v)", c.libs, info.Engine, c.want, err)
		}
	}
}

// TestEngineApportable names an app made with Apportable by its meta-data, before the engine of a library it carries, and
// only where it has native code.
func TestEngineApportable(t *testing.T) {
	app := func(meta map[string]string, libs ...string) *Input {
		return &Input{APKs: []*APK{{Info: axml.Info{MetaData: meta}, Libs: map[string][]string{"armeabi-v7a": libs}}}}
	}
	for _, c := range []struct {
		in   *Input
		want string
	}{
		{app(map[string]string{"apportable.abi_list": "armv7a", "android.app.lib_name": "Application"}, "libv.so", "libApplication.so"), core.EngineApportable},
		{app(map[string]string{"apportable.abi_list": "armv7a"}, "libcocos2dcpp.so"), core.EngineApportable},
		{app(map[string]string{"android.app.lib_name": "Application"}, "libv.so"), core.EngineNative},
		{app(map[string]string{"apportable.abi_list": "armv7a"}), ""},
	} {
		if got := c.in.Engine(); got != c.want {
			t.Errorf("%v %v: %q, want %q", c.in.Base().Info.MetaData, c.in.Base().Libs, got, c.want)
		}
	}
}

// TestBundle inspects a bundle with a deflated split and an expansion file inside, as
// .xapk files have them.
func TestBundle(t *testing.T) {
	dir := t.TempDir()
	base := zipBytes(t, dir, baseEntries(t))
	split := zipBytes(t, dir, []entry{
		{"AndroidManifest.xml", readTestdata(t, "testdata/split-manifest.bin"), zipx.Deflate},
		{"lib/armeabi-v7a/libgame.so", []byte("\x7fELF"), zipx.Store},
	})
	p := filepath.Join(dir, "sample.xapk")
	writeZip(t, p, []entry{
		{"manifest.json", []byte("{}"), zipx.Deflate},
		// The split first and deflated: order and compression must not matter.
		{"config.armeabi_v7a.apk", split, zipx.Deflate},
		{"org.example.sample.apk", base, zipx.Store},
		{"Android/obb/org.example.sample/main.7.org.example.sample.obb", []byte("obb"), zipx.Store},
	})
	in, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	info := in.Info()
	if !reflect.DeepEqual(info.Splits, []string{"org.example.sample.apk", "config.armeabi_v7a.apk"}) {
		t.Fatalf("splits %v", info.Splits)
	}
	if in.GuestABI() != "armeabi-v7a" || info.Engine != "native" || info.Label != "Sample App" {
		t.Fatalf("%+v", info)
	}
	if len(info.OBBs) != 1 || len(info.IconPNG) == 0 {
		t.Fatalf("obbs %v icon %d", info.OBBs, len(info.IconPNG))
	}
}

// TestNotAnApp refuses files that are not apps.
func TestNotAnApp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.zip")
	writeZip(t, p, []entry{{"readme.txt", []byte("hi"), zipx.Deflate}})
	if _, err := Inspect(p); err == nil {
		t.Fatal("a zip without an app was read as one")
	}
	os.WriteFile(filepath.Join(dir, "x.apk"), []byte("not a zip"), 0o644)
	if _, err := Inspect(filepath.Join(dir, "x.apk")); err == nil {
		t.Fatal("a non-zip was read as an app")
	}
	// Splits without their base.
	split := zipBytes(t, dir, []entry{{"AndroidManifest.xml", readTestdata(t, "testdata/split-manifest.bin"), zipx.Deflate}})
	writeZip(t, p, []entry{{"config.armeabi_v7a.apk", split, zipx.Store}})
	if _, err := Inspect(p); err == nil {
		t.Fatal("a bundle without a base was read")
	}
}
