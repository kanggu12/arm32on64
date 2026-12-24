// Package runtimetest makes runtime bundles with placeholder files for tests.
package runtimetest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// files are the placeholder files and where bundle.json says they go: one of every role
// the packer handles, for both host ABIs, with bodies that name what they stand for so a
// test can tell which file landed where.
var files = []struct{ path, role, installAs, body string }{
	{"arm32-agent", "guest-agent", "lib/{abi}/libarm32s-arm32-agent.so", "agent"},
	{"arm64-v8a/libarm32.so", "runtime", "lib/arm64-v8a/libarm32.so", "runtime-a64"},
	{"arm64-v8a/libarm32proxy.so", "proxy", "lib/arm64-v8a/{name}", "proxy-a64"},
	{"notices/NOTICES.txt", "notice", "assets/arm32on64/NOTICES.txt", "licenses"},
	{"sysroot/bin/linker", "guest-linker", "lib/{abi}/libarm32s-linker.so", "linker"},
	{"sysroot/lib/libEGL.so", "guest-stub", "lib/{abi}/libarm32s-libEGL.so", "egl"},
	{"sysroot/lib/libc.so", "guest-system", "lib/{abi}/libarm32s-libc.so", "libc"},
	// The Vulkan library the runtime serves, which says that it reads vulkan (runtime.Bundle.Reads).
	{"sysroot/lib/libvulkan.so", "guest-stub", "lib/{abi}/libarm32s-libvulkan.so", "vulkan"},
	{"x86_64/libarm32.so", "runtime", "lib/x86_64/libarm32.so", "runtime-x64"},
	{"x86_64/libarm32proxy.so", "proxy", "lib/x86_64/{name}", "proxy-x64"},
}

// Write writes a small runtime bundle with placeholder files to dir, with a bundle.json
// in the format the runtime's build writes.
func Write(t *testing.T, dir string) {
	// Failures point at the test that called Write, not at this file.
	t.Helper()
	// One entry of bundle.json's file list, with the field names the runtime's build uses.
	type file struct {
		Path      string `json:"path"`
		Role      string `json:"role"`
		InstallAs string `json:"install_as"`
		Size      int    `json:"size"`
		SHA256    string `json:"sha256"`
	}
	var list []file
	for _, f := range files {
		// bundle.json's paths use /, whatever the system.
		p := filepath.Join(dir, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.body), 0o644); err != nil {
			t.Fatal(err)
		}
		// The real size and digest: the packer checks both before it uses a file.
		sum := sha256.Sum256([]byte(f.body))
		list = append(list, file{f.path, f.role, f.installAs, len(f.body), hex.EncodeToString(sum[:])})
	}
	// Sorted by path, as the runtime's build writes the list.
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	// A version no release carries, so a test cannot mistake it for a real bundle.
	m := map[string]any{
		"format":          1,
		"runtime_version": "1.2.3-test",
		"host_abis":       []string{"arm64-v8a", "x86_64"},
		"guest_abi":       "armeabi-v7a",
		// Where the packer puts the app's own files: its 32-bit libraries and the settings.
		"app_files": map[string]string{
			"guest_library": "lib/{abi}/libarm32g-{name}",
			"settings":      "lib/{abi}/libarm32on64-settings.so",
		},
		"files": list,
	}
	// Indented, as the real file is, so a failing test's bundle can be read.
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bundle.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}
