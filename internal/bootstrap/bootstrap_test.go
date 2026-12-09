package bootstrap

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/sdktest"
)

// TestDexHasProvider checks the embedded dex is a dex with the provider class.
func TestDexHasProvider(t *testing.T) {
	if !bytes.HasPrefix(Dex, []byte("dex\n035\x00")) {
		t.Fatalf("not a version 035 dex: % x", Dex[:8])
	}
	// The class name as a dex type descriptor.
	if !bytes.Contains(Dex, []byte("L"+strings.ReplaceAll(Class, ".", "/")+";")) {
		t.Fatal("the provider class is not in the dex")
	}
}

// TestDexdump has Android's own tool read it, when the build tools are installed.
func TestDexdump(t *testing.T) {
	dexdump := sdktest.Tool(t, "dexdump")
	f := t.TempDir() + "/b.dex"
	if err := os.WriteFile(f, Dex, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(dexdump, "-f", f).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Larm32on64/Bootstrap;") {
		t.Fatalf("dexdump: %v\n%s", err, out)
	}
}
