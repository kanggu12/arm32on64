package pack

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// TestLeavesOtherFilesAlone removes nothing but its own files: one beside the output with a name packing might take for
// its own is somebody's all the same.
func TestLeavesOtherFilesAlone(t *testing.T) {
	dir := t.TempDir()
	for _, in := range []string{sampleAPK(t, dir), sampleBundle(t, dir)} {
		o := options(t, in)
		// The APKs kept too, which writes a plain app by a copy.
		o.WorkDir = t.TempDir()
		o.Output = filepath.Join(t.TempDir(), "packed"+filepath.Ext(DefaultOutput(in, "arm64-v8a", !strings.HasSuffix(in, ".apk"))))
		mine := o.Output + ".part"
		if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Pack(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(mine); string(data) != "mine" {
			t.Errorf("%s: %q %v", filepath.Base(mine), data, err)
		}
		// The packed app and that file: nothing of packing's own is left.
		if left, _ := os.ReadDir(filepath.Dir(o.Output)); len(left) != 2 {
			t.Errorf("left: %v", left)
		}
	}
}

// TestPacksOfOneBundleAtOnce has several packs of one bundle to one output end well, whichever puts its file there last.
func TestPacksOfOneBundleAtOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows replaces no file that another pack is reading back")
	}
	o := options(t, sampleBundle(t, t.TempDir()))
	var packs sync.WaitGroup
	for range 4 {
		packs.Go(func() {
			// A copy of the options each, as two commands have.
			if _, err := Pack(context.Background(), o); err != nil {
				t.Error(err)
			}
		})
	}
	packs.Wait()
}
