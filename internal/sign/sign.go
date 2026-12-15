package sign

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kanggu12/arm32on64/internal/stopio"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// File signs the APK at in and writes the signed APK to out: any old signature goes,
// stored entries are aligned, and v1, v2 and v3 signatures are added. minSDK is the
// app's minimum SDK, which decides the v1 digest. in and out may not be the same file.
// When ctx ends, File stops with its error; what out holds then is no APK.
func File(ctx context.Context, in, out string, k *Key, minSDK int) error {
	r, err := zip.OpenReader(in)
	if err != nil {
		return fmt.Errorf("reading %s: %w", in, err)
	}
	defer r.Close()
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	w := NewWriter(ctx, f, k, minSDK)
	for _, e := range r.File {
		// The old signature is replaced.
		if isV1File(e.Name) {
			continue
		}
		if err := w.Copy(e, e.Name); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	// Close's error is a write error too: a signed APK cut short must not pass as done.
	return f.Close()
}

// Writer writes a signed APK in one pass: the entries as they are given, the JAR
// signature's files after them, then the APK Signing Block, the central directory and its
// end record. The digests are taken on the way, and the v2 and v3 digest from the file as
// written, so no unsigned copy of the APK is ever on the disk.
type Writer struct {
	ctx     context.Context
	f       *os.File      // the APK being written, read back for the v2 and v3 digest
	zip     *zipx.Writer  // the archive's entries, aligned as zipalign would
	key     *Key          // what it is signed with
	minSDK  int           // the app's minimum SDK, which decides the v1 digest and v3's range
	d       v1Digest      // SHA-1 or SHA-256 for the JAR signature
	digests []entryDigest // one per entry, in archive order, for the JAR manifest
	closed  bool          // set by Close
}

// NewWriter returns a writer of a signed APK to f, which must be open for reading too and
// empty. Close finishes the APK; f is the caller's to close.
func NewWriter(ctx context.Context, f *os.File, k *Key, minSDK int) *Writer {
	return &Writer{
		ctx:    ctx,
		f:      f,
		zip:    zipx.NewWriter(stopio.Writer(ctx, f), flate.DefaultCompression),
		key:    k,
		minSDK: minSDK,
		d:      digestFor(minSDK),
	}
}

// Has reports whether an entry of that name has been written.
func (w *Writer) Has(name string) bool { return w.zip.Has(name) }

// Copy writes the entry e of another archive under name, keeping its compressed bytes,
// and takes the digest of its data.
func (w *Writer) Copy(e *zip.File, name string) error {
	if err := w.zip.Copy(e, name); err != nil {
		return err
	}
	// Folders are in the archive but not in the JAR manifest.
	if strings.HasSuffix(name, "/") {
		return nil
	}
	// Read once more for the digest, of the uncompressed bytes; this also checks the CRC.
	sum, err := digestOf(w.ctx, e, w.d)
	if err != nil {
		return err
	}
	w.digests = append(w.digests, entryDigest{name: name, digest: sum})
	return nil
}

// Add writes data as a new entry, compressed with method, and takes its digest.
func (w *Writer) Add(name string, data []byte, method uint16) error {
	if err := w.zip.Add(name, data, method); err != nil {
		return err
	}
	h := w.d.new()
	h.Write(data)
	w.digests = append(w.digests, entryDigest{name: name, digest: h.Sum(nil)})
	return nil
}

// Close adds the JAR signature, then the signing block with the v2 and v3 signatures,
// the central directory and its end record. It does not close the file.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	mf, sf, sig, err := v1Files(w.digests, w.d, w.key)
	if err != nil {
		return fmt.Errorf("making the v1 signature: %w", err)
	}
	// The JAR signature's three files, in the order jarsigner writes them: manifest first.
	for _, add := range []struct {
		name string
		data []byte
	}{
		{"META-INF/MANIFEST.MF", mf},
		{"META-INF/" + v1Name + ".SF", sf},
		{"META-INF/" + v1Name + ".RSA", sig},
	} {
		if err := w.zip.Add(add.name, add.data, zipx.Deflate); err != nil {
			return err
		}
	}
	// The directory and its end record stay in memory: the block goes before them.
	dir, start, err := w.zip.Finish()
	if err != nil {
		return err
	}
	// An APK has no zip64 records and no comment: the end record is the last 22 bytes.
	if len(dir) < 22 {
		return errors.New("the archive has no end record")
	}
	cdSize := int64(len(dir) - 22)
	// The digest covers the entries as written, the directory and the end record, in 1 MiB
	// chunks, as v2 defines it.
	digest, err := chunkedDigest(w.ctx, io.NewSectionReader(w.f, 0, int64(start)),
		io.NewSectionReader(bytes.NewReader(dir), 0, cdSize), io.NewSectionReader(bytes.NewReader(dir), cdSize, 22))
	if err != nil {
		return fmt.Errorf("digesting the APK: %w", err)
	}
	// v2 and v3 sign the same digest; one block carries both.
	block, err := signingBlock(w.key, digest, w.minSDK)
	if err != nil {
		return fmt.Errorf("making the v2 and v3 signatures: %w", err)
	}
	// The central directory moved by the block's size.
	binary.LittleEndian.PutUint32(dir[cdSize+16:], uint32(start+uint64(len(block))))
	o := stopio.Writer(w.ctx, w.f)
	if _, err := o.Write(block); err != nil {
		return err
	}
	_, err = o.Write(dir)
	return err
}

// digestOf returns the digest of an entry's uncompressed data.
func digestOf(ctx context.Context, e *zip.File, d v1Digest) ([]byte, error) {
	// The data as an app reads it: the digest is of the uncompressed bytes.
	rc, err := e.Open()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", e.Name, err)
	}
	defer rc.Close()
	h := d.new()
	// Reading to the end also checks the entry's CRC.
	if _, err := io.Copy(h, stopio.Reader(ctx, rc)); err != nil {
		return nil, fmt.Errorf("reading %s: %w", e.Name, err)
	}
	return h.Sum(nil), nil
}
