package pack

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
	"github.com/kanggu12/arm32on64/internal/sdktest"
	"github.com/kanggu12/arm32on64/internal/sign"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// The key is made once: an RSA key takes a moment.
var (
	keyOnce sync.Once
	testKey *sign.Key
)

// options returns pack options with a placeholder runtime and the test key.
func options(t *testing.T, input string) Options {
	t.Helper()
	keyOnce.Do(func() {
		k, err := sign.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		testKey = k
	})
	dir := t.TempDir()
	runtimetest.Write(t, dir)
	b, err := runtime.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Options{PackOptions: core.PackOptions{Input: input}, Runtime: b, Key: testKey, Version: "0.0.1-test"}
}

// file is one entry of a test archive.
type file struct {
	name   string
	data   []byte
	method uint16
}

// writeZip writes a zip of files.
func writeZip(t *testing.T, path string, files []file) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zipx.NewWriter(f, flate.DefaultCompression)
	for _, e := range files {
		if err := w.Add(e.name, e.data, e.method); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// read reads a test data file.
func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// libMain and libGame stand for the app's 32-bit libraries.
var (
	libMain = bytes.Repeat([]byte("\x7fELF main "), 5000)
	libGame = bytes.Repeat([]byte("\x7fELF game "), 3000)
)

// sampleAPK writes a 32-bit app: the sample manifest (minimum SDK 9, target 19), two
// libraries, a dex file and an old signature.
func sampleAPK(t *testing.T, dir string) string {
	p := filepath.Join(dir, "sample.apk")
	writeZip(t, p, []file{
		{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
		{"resources.arsc", read(t, "../axml/testdata/sample-resources.arsc"), zipx.Store},
		{"classes.dex", []byte("dex\n035\x00app"), zipx.Deflate},
		{"lib/armeabi-v7a/libmain.so", libMain, zipx.Store},
		{"lib/armeabi-v7a/libgame.so", libGame, zipx.Deflate},
		{"lib/armeabi-v7a/gdbserver", []byte("not a library"), zipx.Deflate},
		{"lib/x86/libmain.so", []byte("x86"), zipx.Deflate},
		{"META-INF/MANIFEST.MF", []byte("old"), zipx.Deflate},
		{"META-INF/OLD.SF", []byte("old"), zipx.Deflate},
		{"META-INF/OLD.RSA", []byte("old"), zipx.Deflate},
	})
	return p
}

// entries returns the archive's entries by name.
func entries(t *testing.T, path string) map[string]*zip.File {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	out := map[string]*zip.File{}
	for _, e := range r.File {
		out[e.Name] = e
	}
	return out
}

// content reads an entry.
func content(t *testing.T, e *zip.File) []byte {
	t.Helper()
	if e == nil {
		t.Fatal("missing entry")
	}
	data, err := zipx.ReadAll(e, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// manifestOf reads what the manifest among the entries says.
func manifestOf(t *testing.T, es map[string]*zip.File) axml.Info {
	t.Helper()
	d, err := axml.Parse(content(t, es["AndroidManifest.xml"]))
	if err != nil {
		t.Fatal(err)
	}
	info, err := d.Info()
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// TestPackPlain packs one APK for phones and checks every part of the layout.
func TestPackPlain(t *testing.T) {
	dir := t.TempDir()
	in := sampleAPK(t, dir)
	o := options(t, in)
	o.Settings = core.Settings{core.KeyFrameRate: "60", core.KeyHUD: "on"}
	var steps []string
	o.Progress = func(s core.Step) { steps = append(steps, s.Name) }
	res, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != filepath.Join(dir, "sample-arm32on64.apk") || len(res.Files) != 1 {
		t.Fatalf("output %s files %v", res.Output, res.Files)
	}
	if !res.Info.Packed || res.Info.Has64 || res.Info.TargetSDK != 24 || res.Info.MinSDK != 24 {
		t.Fatalf("info %+v", res.Info)
	}
	joined := strings.Join(res.Changes, "\n")
	for _, want := range []string{"to run 2 libraries of 32-bit code", "target SDK 19 raised to 24", "minimum SDK 9 raised to 24", "signed with the key"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("changes lack %q:\n%s", want, joined)
		}
	}
	if len(steps) == 0 {
		t.Fatal("no progress")
	}
	es := entries(t, res.Output)
	// The 64-bit side: runtime, proxies, guests, guest system, settings.
	if string(content(t, es["lib/arm64-v8a/libarm32.so"])) != "runtime-a64" {
		t.Fatal("runtime")
	}
	for _, lib := range []string{"libmain.so", "libgame.so"} {
		// Each says at its end which library it stands for.
		if string(content(t, es["lib/arm64-v8a/"+lib])) != "proxy-a64\narm32on64 proxy for "+lib {
			t.Fatalf("proxy for %s", lib)
		}
	}
	// A guest is the library's own bytes, and keeps its compression.
	if g := es["lib/arm64-v8a/libarm32g-libmain.so"]; !bytes.Equal(content(t, g), libMain) || g.Method != zip.Store {
		t.Fatal("guest libmain")
	}
	if !bytes.Equal(content(t, es["lib/arm64-v8a/libarm32g-libgame.so"]), libGame) {
		t.Fatal("guest libgame")
	}
	if es["lib/arm64-v8a/gdbserver"] != nil || es["lib/arm64-v8a/libarm32g-gdbserver"] != nil {
		t.Fatal("a file that is not a library was taken for one")
	}
	for _, name := range []string{"libarm32s-linker.so", "libarm32s-libc.so", "libarm32s-libEGL.so", "libarm32s-arm32-agent.so"} {
		if es["lib/arm64-v8a/"+name] == nil {
			t.Fatalf("guest system file %s missing", name)
		}
	}
	facts, s := ParseSettingsFile(content(t, es["lib/arm64-v8a/"+SettingsLib]))
	// The test runtime serves a libvulkan.so: the file says that it reads vulkan.
	if facts.App != "Sample App" || facts.Packer != "0.0.1-test" || facts.Runtime != "1.2.3-test" || facts.Reads != "vulkan" ||
		s[core.KeyFrameRate] != "60" || s[core.KeyHUD] != "on" || len(s) != 2 {
		t.Fatalf("settings file: %+v %v", facts, s)
	}
	// The 32-bit side stays as it was, and other folders too.
	if !bytes.Equal(content(t, es["lib/armeabi-v7a/libmain.so"]), libMain) || es["lib/x86/libmain.so"] == nil {
		t.Fatal("the app's own folders changed")
	}
	if !bytes.Equal(content(t, es["classes2.dex"]), bootstrap.Dex) || string(content(t, es["classes.dex"])) != "dex\n035\x00app" {
		t.Fatal("dex files")
	}
	if string(content(t, es[NoticesDir+"NOTICES.txt"])) != "licenses" {
		t.Fatal("notices")
	}
	for name := range es {
		if strings.HasPrefix(name, "META-INF/OLD") {
			t.Fatalf("old signature file %s kept", name)
		}
	}
	// Stored libraries start on a 16 KiB boundary.
	for name, e := range es {
		if e.Method == zip.Store && strings.HasSuffix(name, ".so") {
			off, _ := e.DataOffset()
			if off%zipx.LibraryAlign != 0 {
				t.Fatalf("%s at %d", name, off)
			}
		}
	}
	// The manifest: flags, provider and marker.
	m := content(t, es["AndroidManifest.xml"])
	d, err := axml.Parse(m)
	if err != nil {
		t.Fatal(err)
	}
	app := d.First("application")
	for _, id := range []uint32{axml.AttrMultiArch, axml.AttrUse32bitAbi, axml.AttrExtractNativeLibs} {
		if v, ok := d.Int(app, id); !ok || v == 0 {
			t.Fatalf("flag %08x not set", id)
		}
	}
	info, _ := d.Info()
	if info.MetaData[apk.MarkerKey] != "0.0.1-test" || info.MetaData[apk.TargetKey] != "19" {
		t.Fatalf("meta-data %v", info.MetaData)
	}
	// The bootstrap's provider and the owner's, by their names.
	auths := map[string]string{}
	for _, p := range d.Children(app, "provider") {
		name, _ := d.String(p, axml.AttrName)
		auths[name], _ = d.String(p, axml.AttrAuthorities)
	}
	if len(auths) != 2 || auths["arm32on64.Bootstrap"] != "org.example.sample.arm32on64" || auths["arm32on64.Owner"] != "org.example.sample.arm32on64.owner" {
		t.Fatalf("providers %v", auths)
	}
	// aapt2 names the 64-bit folder first and the others as alternatives.
	checkWithSDK(t, res.Output, "native-code: 'arm64-v8a'", "alt-native-code: 'armeabi-v7a' 'x86'")
}

// checkWithSDK has apksigner verify the APK and aapt2 read it, when the SDK is there.
func checkWithSDK(t *testing.T, path string, nativeCode ...string) {
	t.Helper()
	aapt2 := sdktest.Tool(t, "aapt2")
	out, err := exec.Command(aapt2, "dump", "badging", path).CombinedOutput()
	if err != nil {
		t.Fatalf("aapt2: %v\n%s", err, out)
	}
	// The minimum SDK's line is sdkVersion up to build-tools 34 and minSdkVersion from 35 on. On Windows it ends in CRLF.
	if !regexp.MustCompile(`(?m)^(sdkVersion|minSdkVersion):'24'\r?$`).Match(out) {
		t.Fatalf("badging lacks a minimum SDK of 24:\n%s", out)
	}
	for _, want := range append([]string{"targetSdkVersion:'24'"}, nativeCode...) {
		if !strings.Contains(string(out), want) {
			t.Fatalf("badging lacks %s:\n%s", want, out)
		}
	}
	apksigner := sdktest.Tool(t, "apksigner")
	out, err = exec.Command(apksigner, "verify", "--verbose", path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Verified using v2 scheme (APK Signature Scheme v2): true") {
		t.Fatalf("apksigner: %v\n%s", err, out)
	}
}

// TestPackHostOnly packs for an x86_64 emulator: the 32-bit folders go, and the
// manifest asks for no 32-bit preference.
func TestPackHostOnly(t *testing.T) {
	dir := t.TempDir()
	o := options(t, sampleAPK(t, dir))
	o.HostABI = "x86_64"
	res, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Output) != "sample-arm32on64-x86_64.apk" {
		t.Fatal(res.Output)
	}
	es := entries(t, res.Output)
	for name := range es {
		if strings.HasPrefix(name, "lib/armeabi-v7a/") {
			t.Fatalf("%s kept", name)
		}
	}
	if string(content(t, es["lib/x86_64/libarm32.so"])) != "runtime-x64" || !bytes.Equal(content(t, es["lib/x86_64/libarm32g-libmain.so"]), libMain) {
		t.Fatal("x86_64 side")
	}
	d, _ := axml.Parse(content(t, es["AndroidManifest.xml"]))
	if _, ok := d.Int(d.First("application"), axml.AttrUse32bitAbi); ok {
		t.Fatal("use32bitAbi set in a test build")
	}
	checkWithSDK(t, res.Output, "native-code: 'x86' 'x86_64'")
}

// TestPackBundle packs a bundle: the runtime goes into the split with the libraries,
// the bootstrap into the base, and the expansion file along.
func TestPackBundle(t *testing.T) {
	dir := t.TempDir()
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
		{"Android/obb/org.example.sample/main.7.org.example.sample.obb", []byte("expansion"), zipx.Store},
	})
	o := options(t, in)
	o.WorkDir = t.TempDir()
	res, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(res.Output) != ".apks" || len(res.APKs) != 2 {
		t.Fatalf("%s %v", res.Output, res.APKs)
	}
	if strings.Join(res.Info.Splits, ",") != "org.example.sample.apk,config.armeabi_v7a.apk" || len(res.Info.OBBs) != 1 {
		t.Fatalf("read back: %+v", res.Info)
	}
	baseEs, splitEs := entries(t, res.APKs[0]), entries(t, res.APKs[1])
	if baseEs["classes2.dex"] == nil || baseEs["lib/arm64-v8a/libarm32.so"] != nil {
		t.Fatal("base: the bootstrap goes here, the runtime does not")
	}
	if splitEs["lib/arm64-v8a/libarm32.so"] == nil || splitEs["lib/arm64-v8a/libmain.so"] == nil || splitEs["lib/arm64-v8a/"+SettingsLib] == nil {
		t.Fatal("split: the runtime goes with the libraries")
	}
	// For an install, the same APKs and the same account of the app, with no file written.
	only := options(t, in)
	only.WorkDir, only.APKsOnly = t.TempDir(), true
	var steps []string
	only.Progress = func(s core.Step) { steps = append(steps, s.Name) }
	got, err := Pack(context.Background(), only)
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(only.WorkDir); len(got.APKs) != 2 || len(left) != 2 || got.Output != "" || slices.Contains(steps, "Writing") {
		t.Fatalf("APKs %v among %v, output %q, steps %v", got.APKs, left, got.Output, steps)
	}
	want := res.Info
	want.Path = ""
	if !reflect.DeepEqual(got.Info, want) {
		t.Fatalf("read back %+v\nwant %+v", got.Info, want)
	}
	if _, err := os.Stat(DefaultOutput(in, "arm64-v8a", true)); err != nil {
		t.Fatalf("the first pack's output: %v", err)
	}
	apksigner := sdktest.Tool(t, "apksigner")
	for _, p := range res.APKs {
		if out, err := exec.Command(apksigner, "verify", p).CombinedOutput(); err != nil {
			t.Fatalf("apksigner %s: %v\n%s", p, err, out)
		}
	}
}

// TestDataNamedAsLibrary keeps a data file that an app names as a library, to have the
// installer unpack it, where the app looks for it: no proxy takes its place.
func TestDataNamedAsLibrary(t *testing.T) {
	p := filepath.Join(t.TempDir(), "data.apk")
	data, short := []byte("\x1f\x8b a compressed archive"), []byte("no")
	writeZip(t, p, []file{
		{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
		{"lib/armeabi-v7a/libmain.so", libMain, zipx.Store},
		{"lib/armeabi-v7a/libbundle.so", data, zipx.Deflate},
		{"lib/armeabi-v7a/libshort.so", short, zipx.Store},
	})
	o := options(t, p)
	plan, err := Preview(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	es := entries(t, res.Output)
	if !bytes.Equal(content(t, es["lib/arm64-v8a/libbundle.so"]), data) || !bytes.Equal(content(t, es["lib/arm64-v8a/libshort.so"]), short) ||
		es["lib/arm64-v8a/libarm32g-libbundle.so"] != nil || es["lib/arm64-v8a/libarm32g-libmain.so"] == nil {
		t.Errorf("entries %v", es)
	}
	// Counted as what it is, before packing and after.
	for _, changes := range [][]string{plan.Changes, res.Changes} {
		if !strings.Contains(strings.Join(changes, "\n"), "to run 1 library of 32-bit code") {
			t.Errorf("changes %q", changes)
		}
	}
}

// TestOutputFolder says what is wrong with the folder the packed app should go to.
func TestOutputFolder(t *testing.T) {
	dir := t.TempDir()
	o := options(t, sampleAPK(t, dir))
	o.Output = filepath.Join(dir, "none", "out.apk")
	if _, err := Pack(context.Background(), o); err == nil || err.Error() != "there is no folder "+filepath.Join(dir, "none")+": make it first, or give a file in another folder with -o" {
		t.Errorf("a missing folder: %v", err)
	}
	// A folder in the packed file's place, found before the work is done.
	o.Output = dir
	if _, err := Pack(context.Background(), o); err == nil || !strings.HasPrefix(err.Error(), dir+" is a folder: give the file to write, such as "+dir) {
		t.Errorf("a folder as the output: %v", err)
	}
	// A folder that is not for writing; root writes everywhere, and Windows keeps no such bit.
	if os.Getuid() > 0 {
		ro := filepath.Join(dir, "ro")
		if err := os.Mkdir(ro, 0o555); err != nil {
			t.Fatal(err)
		}
		o.Output = filepath.Join(ro, "out.apk")
		if _, err := Pack(context.Background(), o); err == nil || !strings.HasPrefix(err.Error(), "nothing can be written in "+ro+" (permission denied)") {
			t.Errorf("a read-only folder: %v", err)
		}
	}
}

// TestPackRefuses names what cannot be packed.
func TestPackRefuses(t *testing.T) {
	dir := t.TempDir()
	manifest := read(t, "../axml/testdata/sample-manifest.bin")
	// The base of an app in several APKs, as bundletool marks one.
	d, err := axml.Parse(manifest)
	if err != nil {
		t.Fatal(err)
	}
	mark := d.NewElement("meta-data")
	d.SetString(mark, axml.AttrName, "com.android.vending.splits.required")
	d.SetBool(mark, axml.AttrValue, true)
	if err := d.AddChild(d.First("application"), mark); err != nil {
		t.Fatal(err)
	}
	base, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string][]file{
		"give them all as one": {{"AndroidManifest.xml", base, zipx.Deflate}},
		"no native code":       {{"AndroidManifest.xml", manifest, zipx.Deflate}},
		"no ARM code (only x86), and packing cannot make it run": {{"AndroidManifest.xml", manifest, zipx.Deflate}, {"lib/x86/liba.so", []byte("x"), zipx.Deflate}},
		"already has arm64": {{"AndroidManifest.xml", manifest, zipx.Deflate}, {"lib/armeabi-v7a/liba.so", []byte("x"), zipx.Deflate}, {"lib/arm64-v8a/liba.so", []byte("x"), zipx.Deflate}},
		// An ordinary app of today runs as it is too, and the command to install it is one to paste.
		"already has arm64-v8a code and needs no packing: install it as it is with `arm32on64 install --as-is \"": {
			{"AndroidManifest.xml", manifest, zipx.Deflate}, {"lib/arm64-v8a/liba.so", []byte("x"), zipx.Deflate}},
	}
	for want, files := range cases {
		p := filepath.Join(dir, "sample app.apk")
		writeZip(t, p, files)
		if _, err := Pack(context.Background(), options(t, p)); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", want, err)
		}
	}
	// A bad setting is refused before anything is read.
	o := options(t, filepath.Join(dir, "missing.apk"))
	o.Settings = core.Settings{"framerate": "fast"}
	if _, err := Pack(context.Background(), o); err == nil || !strings.Contains(err.Error(), "framerate") {
		t.Fatalf("bad setting: %v", err)
	}
}

// TestRaiseTargetOff keeps the target the app had, though its minimum is raised past it.
func TestRaiseTargetOff(t *testing.T) {
	dir := t.TempDir()
	o := options(t, sampleAPK(t, dir))
	o.Settings = core.Settings{core.KeyRaiseTarget: "off"}
	res, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Info.TargetSDK != 19 || res.Info.MinSDK != 24 {
		t.Fatalf("target %d, minimum %d", res.Info.TargetSDK, res.Info.MinSDK)
	}
	for _, change := range res.Changes {
		if strings.Contains(change, "target SDK") {
			t.Fatalf("changes %q", res.Changes)
		}
	}
	es := entries(t, res.Output)
	info := manifestOf(t, es)
	if _, ok := info.MetaData[apk.TargetKey]; ok {
		t.Fatal("a target that was not raised is marked as raised")
	}
}

// TestDamagedInput says the app file is damaged when an entry's data does not match its
// checksum, and leaves nothing behind.
func TestDamagedInput(t *testing.T) {
	dir := t.TempDir()
	in := sampleAPK(t, dir)
	data := read(t, in)
	// libmain.so is stored: change a byte of its data, and its checksum no longer matches.
	i := bytes.Index(data, libMain[:20])
	if i < 0 {
		t.Fatal("no stored library in the sample")
	}
	data[i+100] ^= 0xff
	if err := os.WriteFile(in, data, 0o600); err != nil {
		t.Fatal(err)
	}
	o := options(t, in)
	o.Output = filepath.Join(dir, "out.apk")
	_, err := Pack(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "sample.apk is damaged (") || !strings.HasSuffix(err.Error(), "download it again") {
		t.Fatalf("%v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
}
