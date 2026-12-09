// Package runtimetest makes runtime bundles with placeholder files for tests.
package runtimetest

import (
	"os"
	"path/filepath"
	"testing"
)

// Write writes a small runtime bundle with placeholder files to dir.
func Write(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"bundle.json":                `{"version": "1.2.3-test", "abis": ["arm64-v8a", "x86_64"]}`,
		"arm64-v8a/libarm32.so":      "runtime-a64",
		"arm64-v8a/libarm32proxy.so": "proxy-a64",
		"x86_64/libarm32.so":         "runtime-x64",
		"x86_64/libarm32proxy.so":    "proxy-x64",
		"sysroot/bin/linker":         "linker",
		"sysroot/lib/libc.so":        "libc",
		"sysroot/lib/libm.so":        "libm",
		"sysroot/lib/README":         "not a library",
		"arm32-agent":                "agent",
		"notices/NOTICES.txt":        "licenses",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
