package apk

import (
	"path/filepath"
	"testing"
)

// TestInfoIsWorkedOutOnce gives the same picture each time, not one read, shrunk and written again: packing asks for the
// app's name several times, and a large icon took longer than a small app.
func TestInfoIsWorkedOutOnce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sample.apk")
	writeZip(t, p, baseEntries(t, "lib/armeabi-v7a/libmain.so"))
	in, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	first, again := in.Info(), in.Info()
	if len(first.IconPNG) == 0 {
		t.Fatal("the sample has no icon")
	}
	if &first.IconPNG[0] != &again.IconPNG[0] {
		t.Error("the icon was made twice")
	}
}
