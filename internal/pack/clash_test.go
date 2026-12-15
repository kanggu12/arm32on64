package pack

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// TestLibraryNamedAsTheRuntimes refuses an app with a library under a name packing gives
// its own files, in a sentence of its own: the two would be one file in the packed app.
func TestLibraryNamedAsTheRuntimes(t *testing.T) {
	// libarm32.so is the runtime itself: an app that has it was packed already, which
	// newPlan says.
	for _, name := range []string{SettingsLib, "libarm32g-libmain.so", "libarm32s-libc.so"} {
		dir := t.TempDir()
		in := filepath.Join(dir, "sample.apk")
		writeZip(t, in, []file{
			{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
			{"classes.dex", []byte("dex\n035\x00app"), zipx.Deflate},
			{"lib/armeabi-v7a/libmain.so", libMain, zipx.Store},
			{"lib/armeabi-v7a/" + name, libGame, zipx.Store},
		})
		o := options(t, in)
		want := "sample.apk cannot be packed: the app has its own " + name + ", a name the runtime uses"
		if _, err := Pack(context.Background(), o); err == nil || err.Error() != want {
			t.Errorf("pack %s: %v", name, err)
		}
		// The dry run says the same.
		if _, err := Preview(context.Background(), o); err == nil || err.Error() != want {
			t.Errorf("preview %s: %v", name, err)
		}
	}
}
