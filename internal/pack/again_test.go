package pack

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// contents reads a packed app's entries, without what signing writes.
func contents(t *testing.T, path string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for name, e := range entries(t, path) {
		if !strings.HasPrefix(name, "META-INF/") {
			out[name] = string(content(t, e))
		}
	}
	return out
}

// sameContents fails when two packed apps differ, and names what differs.
func sameContents(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	for name, data := range want {
		if have, ok := got[name]; !ok {
			t.Errorf("%s: %s is missing", what, name)
		} else if have != data {
			t.Errorf("%s: %s differs", what, name)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s: %s is left over", what, name)
		}
	}
}

// TestPackAgain packs packed apps: whichever build the app comes from, the outcome is what packing the original gives.
func TestPackAgain(t *testing.T) {
	// The sample, packed from its original for each kind of device.
	pack := func(input, abi string, s core.Settings) (string, Result) {
		t.Helper()
		o := options(t, input)
		o.HostABI, o.Settings = abi, s
		o.Output = t.TempDir() + "/out.apk"
		res, err := Pack(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		return res.Output, res
	}
	original := sampleAPK(t, t.TempDir())
	settings := core.Settings{"hud": "on", "framerate": "30"}
	for _, abi := range []string{"arm64-v8a", "x86_64"} {
		fresh, _ := pack(original, abi, settings)
		want := contents(t, fresh)
		// The settings come along without being given again.
		again, res := pack(fresh, abi, nil)
		sameContents(t, abi+" again", contents(t, again), want)
		if !strings.HasPrefix(res.Changes[0], "renewed the runtime ") {
			t.Errorf("%s: said %q", abi, res.Changes[0])
		}
		// Nothing but the runtime changed: the rest of the list would repeat the first packing.
		for _, c := range res.Changes {
			if strings.Contains(c, "raised") {
				t.Errorf("%s: said %q of a raise made earlier", abi, c)
			}
		}
		// One given goes over the one that is there, and the others stay.
		other, _ := pack(fresh, abi, core.Settings{"HUD": "off"})
		changed, _ := pack(original, abi, core.Settings{"hud": "off", "framerate": "30"})
		sameContents(t, abi+" with a setting", contents(t, other), contents(t, changed))
	}
	// One kind of build from the other.
	phone, _ := pack(original, "arm64-v8a", nil)
	test, _ := pack(original, "x86_64", nil)
	for _, c := range []struct{ what, from, to, like string }{
		{"arm64-v8a to x86_64", phone, "x86_64", test},
		{"x86_64 to arm64-v8a", test, "arm64-v8a", phone},
	} {
		made, _ := pack(c.from, c.to, nil)
		got, want := contents(t, made), contents(t, c.like)
		// The manifest keeps what a phone's build asks for, which changes nothing in a test build.
		delete(got, "AndroidManifest.xml")
		delete(want, "AndroidManifest.xml")
		// A test build left out the 32-bit folder, and with it what is no library.
		delete(want, "lib/armeabi-v7a/gdbserver")
		sameContents(t, c.what, got, want)
	}
}

// linksVulkan is a 32-bit ARM library that links libvulkan.so and nothing else: its ELF header, a segment that loads all
// of it and its dynamic section, which names the library in its table of strings.
func linksVulkan() []byte {
	const strAt, dynAt, size = 116, 132, 164
	out := make([]byte, size)
	le := binary.LittleEndian
	copy(out, []byte{0x7f, 'E', 'L', 'F', 1, 1, 1})
	for at, v := range map[int]uint16{16: 3, 18: 40, 40: 52, 42: 32, 44: 2} {
		le.PutUint16(out[at:], v)
	}
	le.PutUint32(out[28:], 52)
	// PT_LOAD of all of it at address 0, and PT_DYNAMIC: type, offset, address twice, size twice, flags, alignment.
	for i, v := range []uint32{1, 0, 0, 0, size, size, 4, 4, 2, dynAt, dynAt, dynAt, 32, 32, 6, 4} {
		le.PutUint32(out[52+4*i:], v)
	}
	copy(out[strAt:], "\x00libvulkan.so\x00")
	// DT_NEEDED at 1 in the table, DT_STRTAB, DT_STRSZ, DT_NULL.
	for i, v := range []uint32{1, 1, 5, strAt, 10, 15, 0, 0} {
		le.PutUint32(out[dynAt+4*i:], v)
	}
	return out
}

// TestPackAgainKeepsVulkan keeps the need of Vulkan of an app's 32-bit code when it is packed again: also from a test
// build, which has those libraries in its 64-bit folder alone, under other names.
func TestPackAgainKeepsVulkan(t *testing.T) {
	input := filepath.Join(t.TempDir(), "vulkan.apk")
	writeZip(t, input, []file{
		{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
		{"resources.arsc", read(t, "../axml/testdata/sample-resources.arsc"), zipx.Store},
		{"classes.dex", []byte("dex\n035\x00app"), zipx.Deflate},
		{"lib/armeabi-v7a/libmain.so", libMain, zipx.Store},
		{"lib/armeabi-v7a/libgame.so", linksVulkan(), zipx.Deflate},
	})
	for _, abi := range []string{"arm64-v8a", "x86_64"} {
		from := input
		for _, what := range []string{"packed", "packed again"} {
			o := options(t, from)
			o.HostABI, o.Output = abi, t.TempDir()+"/out.apk"
			res, err := Pack(context.Background(), o)
			if err != nil {
				t.Fatal(err)
			}
			facts, _ := ParseSettingsFile(content(t, entries(t, res.Output)["lib/"+abi+"/"+SettingsLib]))
			if facts.Vulkan != "libgame.so links libvulkan.so" {
				t.Errorf("%s, %s: the Vulkan fact is %q", abi, what, facts.Vulkan)
			}
			from = res.Output
		}
	}
}

// TestPackAgainKeepsLowTarget leaves the target SDK low in an app that was packed that way, and raises it when asked.
func TestPackAgainKeepsLowTarget(t *testing.T) {
	target := func(input string, s core.Settings) (int, string) {
		t.Helper()
		o := options(t, input)
		o.Settings, o.Output = s, t.TempDir()+"/out.apk"
		res, err := Pack(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		return res.Info.TargetSDK, res.Output
	}
	low, packed := target(sampleAPK(t, t.TempDir()), core.Settings{"raisetarget": "off"})
	if low >= MinTargetSDK {
		t.Fatalf("raisetarget=off gave target %d", low)
	}
	if got, _ := target(packed, nil); got != low {
		t.Errorf("packed again: target %d, was %d", got, low)
	}
	if got, _ := target(packed, core.Settings{"raisetarget": "on"}); got != MinTargetSDK {
		t.Errorf("raisetarget=on: target %d", got)
	}
}

// TestPackAgainRefusesNewer leaves an app alone that a newer arm32on64 packed.
func TestPackAgainRefusesNewer(t *testing.T) {
	o := options(t, sampleAPK(t, t.TempDir()))
	o.Version, o.Output = "99.0.0", t.TempDir()+"/new.apk"
	res, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Pack(context.Background(), options(t, res.Output))
	if err == nil || !strings.Contains(err.Error(), "99.0.0, which is newer than this one") || !strings.Contains(err.Error(), "--as-is") {
		t.Fatalf("a newer one's app: %v", err)
	}
	// Built from the source of that release or after it, until the next one.
	o = options(t, res.Output)
	o.Version = "99.0.0-dev+abc1234"
	if _, err := Pack(context.Background(), o); err != nil {
		t.Fatalf("a build from the source: %v", err)
	}
}

// TestPackAgainWithoutRuntime refuses a file that says it was packed and has no runtime.
func TestPackAgainWithoutRuntime(t *testing.T) {
	in, err := apk.Open(sampleAPK(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := in.Base().Manifest.AddMetaData(apk.MarkerKey, "0.1.0"); err != nil {
		t.Fatal(err)
	}
	if in.Base().Info, err = in.Base().Manifest.Info(); err != nil {
		t.Fatal(err)
	}
	if _, err := newPlan(in, "arm64-v8a", "0.1.0"); err == nil || !strings.Contains(err.Error(), "the runtime is missing") {
		t.Fatalf("without a runtime: %v", err)
	}
}

// TestAddProviderTwice has one provider after two packings, with the values of the later one.
func TestAddProviderTwice(t *testing.T) {
	in, err := apk.Open(sampleAPK(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	d := in.Base().Manifest
	for i, permission := range []string{"one", "two"} {
		if err := d.AddProvider("a.B", "org.example", permission, int32(i)); err != nil {
			t.Fatal(err)
		}
	}
	var found int
	for _, p := range d.Children(d.First("application"), "provider") {
		if n, _ := d.String(p, axml.AttrName); n == "a.B" {
			found++
			if v, _ := d.String(p, axml.AttrPermission); v != "two" {
				t.Errorf("permission %q", v)
			}
		}
	}
	if found != 1 {
		t.Errorf("%d providers", found)
	}
}
