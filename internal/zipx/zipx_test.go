package zipx

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWriteReadAlign writes stored and deflated entries and reads them back with the
// standard library, checking the alignment of every stored entry.
func TestWriteReadAlign(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, flate.DefaultCompression)
	files := []struct {
		name   string
		data   []byte
		method uint16
	}{
		{"AndroidManifest.xml", bytes.Repeat([]byte("manifest"), 100), Deflate},
		{"resources.arsc", []byte("odd-sized table"), Store},
		{"lib/arm64-v8a/liba.so", bytes.Repeat([]byte{1, 2, 3}, 1000), Store},
		{"lib/arm64-v8a/libb.so", bytes.Repeat([]byte{7}, 5000), Deflate},
		{"lib/arm64-v8a/libc.so", bytes.Repeat([]byte{7}, 5000), Deflate},
		{"assets/ünïcode.txt", []byte("name in UTF-8"), Deflate},
	}
	for _, f := range files {
		if err := w.Add(f.name, f.data, f.method); err != nil {
			t.Fatal(err)
		}
	}
	// A second entry of one name is refused.
	if err := w.Add("resources.arsc", nil, Store); err == nil {
		t.Fatal("want an error for a repeated name")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != len(files) {
		t.Fatalf("%d entries, want %d", len(r.File), len(files))
	}
	for i, f := range r.File {
		if f.Name != files[i].name || f.Method != files[i].method {
			t.Fatalf("entry %d is %s/%d, want %s/%d", i, f.Name, f.Method, files[i].name, files[i].method)
		}
		got, err := ReadAll(f, 1<<20)
		if err != nil || !bytes.Equal(got, files[i].data) {
			t.Fatalf("%s: %v, data differs", f.Name, err)
		}
		off, err := f.DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		if a := Align(f.Name, f.Method); a > 0 && off%int64(a) != 0 {
			t.Fatalf("%s starts at %d, not a multiple of %d", f.Name, off, a)
		}
	}
}

// TestCopyKeepsBytes copies every entry of one archive into another under the same
// and new names and checks the compressed bytes did not change.
func TestCopyKeepsBytes(t *testing.T) {
	var src bytes.Buffer
	w := NewWriter(&src, flate.BestSpeed)
	_ = w.Add("classes.dex", bytes.Repeat([]byte("dex"), 3000), Deflate)
	_ = w.Add("lib/armeabi-v7a/libgame.so", bytes.Repeat([]byte{9, 8}, 3000), Store)
	_ = w.Close()
	r, _ := zip.NewReader(bytes.NewReader(src.Bytes()), int64(src.Len()))

	var dst bytes.Buffer
	w = NewWriter(&dst, flate.DefaultCompression)
	// A one-byte entry first, so that the copies land on offsets that need padding.
	_ = w.Add("x", []byte{1}, Store)
	for _, f := range r.File {
		if err := w.Copy(f, f.Name); err != nil {
			t.Fatal(err)
		}
	}
	// The same library under a second name, as the packer carries 32-bit libraries.
	if err := w.Copy(r.File[1], "lib/arm64-v8a/libarm32g-libgame.so"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := zip.NewReader(bytes.NewReader(dst.Bytes()), int64(dst.Len()))
	if err != nil {
		t.Fatal(err)
	}
	raw := func(f *zip.File) []byte {
		rr, _ := f.OpenRaw()
		b, _ := io.ReadAll(rr)
		return b
	}
	for i, f := range r.File {
		if !bytes.Equal(raw(f), raw(out.File[i+1])) {
			t.Fatalf("%s: compressed bytes changed", f.Name)
		}
	}
	for _, f := range out.File {
		off, _ := f.DataOffset()
		if a := Align(f.Name, f.Method); a > 0 && off%int64(a) != 0 {
			t.Fatalf("%s at %d is not aligned to %d", f.Name, off, a)
		}
		if _, err := ReadAll(f, 1<<20); err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
	}
}

// TestReadAllLimit checks that an entry larger than the limit, or encrypted, is refused.
func TestReadAllLimit(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, flate.DefaultCompression)
	_ = w.Add("big", bytes.Repeat([]byte{0}, 4096), Deflate)
	_ = w.Close()
	r, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if _, err := ReadAll(r.File[0], 100); err == nil {
		t.Fatal("want an error over the limit")
	}
	// An encrypted one is named as that, not as a damaged one.
	r.File[0].Flags |= 1
	if _, err := ReadAll(r.File[0], 1<<20); err == nil || !strings.Contains(err.Error(), "big is encrypted") {
		t.Fatalf("encrypted: %v", err)
	}
}

// TestAddFile streams a file in as a stored entry.
func TestAddFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "big.bin")
	data := bytes.Repeat([]byte("0123456789"), 100000)
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := NewWriter(&out, flate.DefaultCompression)
	if err := w.AddFile("inner/big.bin", src); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadAll(r.File[0], 1<<30)
	if err != nil || !bytes.Equal(got, data) || r.File[0].Method != Store {
		t.Fatalf("read back: %v", err)
	}
}
