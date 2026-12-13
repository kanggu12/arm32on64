package zipx

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
	"testing"
)

// sparse is an archive of gigabytes in little memory: only blocks that are not all zeros
// are kept.
type sparse struct {
	size   int64
	blocks map[int64][]byte
}

// blockSize is how much one block of a sparse archive holds.
const blockSize = 1 << 16

// zeros is an empty block.
var zeros [blockSize]byte

// Write appends p.
func (s *sparse) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		at := s.size % blockSize
		m := min(int64(len(p)), blockSize-at)
		if part := p[:m]; !bytes.Equal(part, zeros[:m]) {
			b := s.blocks[s.size/blockSize]
			if b == nil {
				b = make([]byte, blockSize)
				s.blocks[s.size/blockSize] = b
			}
			copy(b[at:], part)
		}
		s.size += m
		p = p[m:]
	}
	return n, nil
}

// ReadAt reads len(p) bytes at off.
func (s *sparse) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) && off < s.size {
		at := off % blockSize
		m := min(int64(len(p)-n), blockSize-at, s.size-off)
		b := s.blocks[off/blockSize]
		if b == nil {
			b = zeros[:]
		}
		copy(p[n:], b[at:at+m])
		n += int(m)
		off += m
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// zeroReader gives n zeros.
func zeroReader(n int64) io.Reader { return io.LimitReader(endless{}, n) }

// endless gives zeros without end.
type endless struct{}

// Read fills p with zeros.
func (endless) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// TestZip64 writes a bundle past 4 GiB, with an entry that is itself past it, and reads it
// back; without Zip64, as for an APK, it is refused.
func TestZip64(t *testing.T) {
	if testing.Short() {
		t.Skip("reads and writes gigabytes of zeros")
	}
	const size = 1<<32 + 5
	h := crc32.NewIEEE()
	if _, err := io.Copy(h, zeroReader(size)); err != nil {
		t.Fatal(err)
	}
	big := entry{name: "Android/obb/big.obb", method: Store, modDate: dosEpoch, crc: h.Sum32(), compressed: size, uncompressed: size}
	out := &sparse{blocks: map[int64][]byte{}}
	w := NewWriter(out, flate.NoCompression)
	w.Zip64 = true
	if err := w.Add("first.apk", []byte("first"), Store); err != nil {
		t.Fatal(err)
	}
	if err := w.write(big, zeroReader(size)); err != nil {
		t.Fatal(err)
	}
	// Small, and starting past 4 GiB.
	if err := w.Add("last.apk", []byte("last"), Store); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(out, out.size)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != 3 || r.File[1].UncompressedSize64 != size || r.File[1].CompressedSize64 != size {
		t.Fatalf("read back %+v", r.File)
	}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		// To the end: the checksum is checked there.
		n, err := io.Copy(io.Discard, rc)
		if err != nil || n != int64(f.UncompressedSize64) {
			t.Errorf("%s: %d bytes, %v", f.Name, n, err)
		}
		if at, err := f.DataOffset(); err != nil || at%DefaultAlign != 0 {
			t.Errorf("%s starts at %d, %v", f.Name, at, err)
		}
	}
	// An APK of that size is none.
	w = NewWriter(io.Discard, flate.NoCompression)
	if err := w.write(big, zeroReader(size)); err == nil || !strings.Contains(err.Error(), "Android does not install") {
		t.Errorf("an APK past 4 GiB: %v", err)
	}
}

// TestZip64Count writes more entries than the old end record can count.
func TestZip64Count(t *testing.T) {
	const n = 1<<16 + 3
	for _, zip64 := range []bool{true, false} {
		out := &sparse{blocks: map[int64][]byte{}}
		w := NewWriter(out, flate.NoCompression)
		w.Zip64 = zip64
		for i := range n {
			if err := w.Add(fmt.Sprintf("f%05d", i), nil, Store); err != nil {
				t.Fatal(err)
			}
		}
		err := w.Close()
		if !zip64 {
			if err == nil || !strings.Contains(err.Error(), "Android does not install") {
				t.Errorf("an APK of %d files: %v", n, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if r, err := zip.NewReader(out, out.size); err != nil || len(r.File) != n {
			t.Errorf("read back: %v", err)
		}
	}
}
