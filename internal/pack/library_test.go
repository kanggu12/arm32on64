package pack

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// TestPacksTheFolderWithTheLibraries packs the libraries of the folder that has some, whatever other files lie in the
// folders for newer phones.
func TestPacksTheFolderWithTheLibraries(t *testing.T) {
	for _, odd := range []string{"lib/armeabi-v7a/readme.txt", "lib/arm64-v8a/readme.txt"} {
		in := filepath.Join(t.TempDir(), "sample.apk")
		writeZip(t, in, []file{
			{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
			{"lib/armeabi/libmain.so", libMain, zipx.Store},
			{odd, []byte("no library"), zipx.Deflate},
		})
		res, err := Pack(context.Background(), options(t, in))
		if err != nil {
			t.Errorf("with %s: %v", odd, err)
			continue
		}
		if es := entries(t, res.Output); es["lib/arm64-v8a/libarm32g-libmain.so"] == nil || !strings.Contains(strings.Join(res.Changes, "\n"), "to run 1 library of") {
			t.Errorf("with %s: %q", odd, res.Changes)
		}
	}
}

// TestRefusesAnAppWithNoLibraryToRun says that there is nothing to run where the 32-bit folder holds only data under
// libraries' names: a packed app with no library would be reported as done and run nothing.
func TestRefusesAnAppWithNoLibraryToRun(t *testing.T) {
	in := filepath.Join(t.TempDir(), "sample.apk")
	writeZip(t, in, []file{
		{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
		{"lib/armeabi-v7a/libbundle.so", []byte("\x1f\x8b a compressed archive"), zipx.Deflate},
	})
	const want = "sample.apk has no 32-bit code to run: its lib/armeabi-v7a folder holds only data files named as libraries"
	if _, err := Pack(context.Background(), options(t, in)); err == nil || err.Error() != want {
		t.Errorf("pack: %v", err)
	}
	// The plan says the same.
	if _, err := Preview(context.Background(), options(t, in)); err == nil || err.Error() != want {
		t.Errorf("preview: %v", err)
	}
}
