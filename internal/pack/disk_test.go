package pack

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// written is how many bytes this process has written so far, as Linux counts them: every
// write to a file, whatever file it is.
func written(t *testing.T) int64 {
	t.Helper()
	data, err := os.ReadFile("/proc/self/io")
	if err != nil {
		t.Skip("no /proc/self/io to count writes with")
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "wchar: "); ok {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Skip("no wchar in /proc/self/io")
	return 0
}

// TestPackWritesTheAppOnce writes a large app about once: the signature is made while the
// packed APK is written, with no unsigned or half-signed copy of it on the disk. Copies
// would need twice or three times the app's size free, and as long again to write.
func TestPackWritesTheAppOnce(t *testing.T) {
	dir := t.TempDir()
	// 8 MiB that do not compress, beside the sample's own entries.
	blob := make([]byte, 8<<20)
	if _, err := rand.Read(blob); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "large.apk")
	writeZip(t, in, []file{
		{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
		{"classes.dex", []byte("dex\n035\x00app"), zipx.Deflate},
		{"lib/armeabi-v7a/libmain.so", libMain, zipx.Store},
		{"assets/blob.bin", blob, zipx.Store},
		{"assets/text.txt", bytes.Repeat([]byte("words "), 1<<18), zipx.Deflate},
	})
	o := options(t, in)
	o.Output = filepath.Join(dir, "out.apk")
	before := written(t)
	if _, err := Pack(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	n := written(t) - before
	st, err := os.Stat(o.Output)
	if err != nil {
		t.Fatal(err)
	}
	// Once, with room for the small files around it.
	if n > st.Size()*3/2 {
		t.Fatalf("wrote %d bytes for an app of %d", n, st.Size())
	}
	checkWithSDK(t, o.Output)
}
