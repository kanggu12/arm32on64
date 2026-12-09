package runtime

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// TestLoadFolder reads a bundle folder.
func TestLoadFolder(t *testing.T) {
	dir := t.TempDir()
	runtimetest.Write(t, dir)
	b, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.Version != "1.2.3-test" || !reflect.DeepEqual(b.ABIs, []string{"arm64-v8a", "x86_64"}) {
		t.Fatalf("%+v", b)
	}
	rt, proxy, err := b.HostFiles("x86_64")
	if err != nil || string(rt) != "runtime-x64" || string(proxy) != "proxy-x64" {
		t.Fatalf("host files: %v", err)
	}
	if _, _, err := b.HostFiles("riscv64"); err == nil {
		t.Fatal("a missing ABI was found")
	}
	guest, err := b.GuestFiles()
	if err != nil {
		t.Fatal(err)
	}
	want := []GuestFile{
		{"libarm32s-linker.so", "sysroot/bin/linker"},
		{"libarm32s-libc.so", "sysroot/lib/libc.so"},
		{"libarm32s-libm.so", "sysroot/lib/libm.so"},
		{"libarm32s-arm32-agent.so", "arm32-agent"},
	}
	if !reflect.DeepEqual(guest, want) {
		t.Fatalf("guest files %v", guest)
	}
	if !reflect.DeepEqual(b.Notices(), []string{"NOTICES.txt"}) {
		t.Fatalf("notices %v", b.Notices())
	}
}

// TestLoadBroken refuses folders that are not bundles.
func TestLoadBroken(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(dir); err == nil {
		t.Fatal("an empty folder loaded")
	}
	runtimetest.Write(t, dir)
	os.Remove(filepath.Join(dir, "arm32-agent"))
	if _, err := Load(dir); err == nil {
		t.Fatal("a bundle without its agent loaded")
	}
	if _, err := Load(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a missing folder loaded")
	}
}
