package runtime

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// TestLoadFolder reads a bundle folder and places its files as bundle.json says.
func TestLoadFolder(t *testing.T) {
	dir := t.TempDir()
	runtimetest.Write(t, dir)
	b, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.Version != "1.2.3-test" || b.GuestABI != "armeabi-v7a" || !reflect.DeepEqual(b.ABIs, []string{"arm64-v8a", "x86_64"}) {
		t.Fatalf("%+v", b)
	}
	rt, proxy, err := b.HostFiles("x86_64")
	if err != nil || string(rt) != "runtime-x64" || string(proxy) != "proxy-x64" {
		t.Fatalf("host files: %q %q %v", rt, proxy, err)
	}
	if _, _, err := b.HostFiles("riscv64"); err == nil {
		t.Fatal("a missing ABI was found")
	}
	// bundle.json's order, which is by path in the bundle.
	want := []GuestFile{
		{"libarm32s-arm32-agent.so", "arm32-agent"},
		{"libarm32s-linker.so", "sysroot/bin/linker"},
		{"libarm32s-libEGL.so", "sysroot/lib/libEGL.so"},
		{"libarm32s-libc.so", "sysroot/lib/libc.so"},
		{"libarm32s-libvulkan.so", "sysroot/lib/libvulkan.so"},
	}
	if got := b.GuestFiles("arm64-v8a"); !reflect.DeepEqual(got, want) {
		t.Fatalf("guest files %v", got)
	}
	// Its runtime serves the guest a libvulkan.so, so it reads vulkan, whatever its version says.
	if got := b.Reads(); !reflect.DeepEqual(got, []string{"vulkan"}) {
		t.Fatalf("reads %v", got)
	}
	if got := b.Notices(); !reflect.DeepEqual(got, []GuestFile{{"arm32on64/NOTICES.txt", "notices/NOTICES.txt"}}) {
		t.Fatalf("notices %v", got)
	}
}

// TestLoadBroken refuses folders that are not whole bundles of the known format.
func TestLoadBroken(t *testing.T) {
	cases := map[string]func(dir string){
		"an empty folder": func(dir string) { os.Remove(filepath.Join(dir, "bundle.json")) },
		"a file left out": func(dir string) { os.Remove(filepath.Join(dir, "arm32-agent")) },
		"a file changed": func(dir string) {
			os.WriteFile(filepath.Join(dir, "sysroot/lib/libc.so"), []byte("libC"), 0o644)
		},
		"a newer format":      func(dir string) { edit(dir, `"format": 1`, `"format": 2`) },
		"an unknown role":     func(dir string) { edit(dir, `"guest-stub"`, `"guest-new"`) },
		"other app files":     func(dir string) { edit(dir, `libarm32g-{name}`, `libguest-{name}`) },
		"a path out of it":    func(dir string) { edit(dir, `"path": "arm32-agent"`, `"path": "../arm32-agent"`) },
		"a runtime left out":  func(dir string) { edit(dir, `"x86_64"`+"\n  ]", `"x86_64",`+"\n    \"riscv64\"\n  ]") },
		"no json":             func(dir string) { os.WriteFile(filepath.Join(dir, "bundle.json"), []byte("{"), 0o644) },
		"a library elsewhere": func(dir string) { edit(dir, `"lib/{abi}/libarm32s-libc.so"`, `"bin/libc.so"`) },
	}
	for name, breakIt := range cases {
		dir := t.TempDir()
		runtimetest.Write(t, dir)
		breakIt(dir)
		if _, err := Load(dir); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing folder loaded")
	}
}

// TestReadsWithoutVulkan finds nothing more read in a bundle whose runtime serves no libvulkan.so, as one before 0.7.0.
func TestReadsWithoutVulkan(t *testing.T) {
	dir := t.TempDir()
	runtimetest.Write(t, dir)
	// The same file under another name: the bundle stays whole.
	edit(dir, `"path": "sysroot/lib/libvulkan.so"`, `"path": "sysroot/lib/libother.so"`)
	if err := os.Rename(filepath.Join(dir, "sysroot/lib/libvulkan.so"), filepath.Join(dir, "sysroot/lib/libother.so")); err != nil {
		t.Fatal(err)
	}
	b, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Reads(); got != nil {
		t.Fatalf("reads %v", got)
	}
}

// edit replaces text in a bundle's bundle.json, which must contain it.
func edit(dir, old, new string) {
	p := filepath.Join(dir, "bundle.json")
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), old) {
		panic("bundle.json has no " + old)
	}
	os.WriteFile(p, []byte(strings.Replace(string(data), old, new, 1)), 0o644)
}
