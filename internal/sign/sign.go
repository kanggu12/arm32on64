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
	"path"
	"slices"
	"strings"

	"github.com/kanggu12/arm32on64/internal/stopio"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// File signs the APK at in and writes the signed APK to out: any old signature goes,
// stored entries are aligned, and v2 and v3 signatures are added. minSDK is the app's
// minimum SDK, from which the v3 one counts. in and out may not be the same file.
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
		if SignatureFile(e.Name) {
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

// SignatureFile reports whether an entry is part of a JAR signature (v1), which a copy of
// the app leaves out: it counts for the entries as they were, and a new signature takes its
// place.
func SignatureFile(name string) bool {
	base, ok := strings.CutPrefix(name, "META-INF/")
	// Only files directly in META-INF count; META-INF/services/... are app data.
	if !ok || strings.Contains(base, "/") {
		return false
	}
	upper := strings.ToUpper(base)
	if upper == "MANIFEST.MF" || strings.HasPrefix(upper, "SIG-") {
		return true
	}
	return slices.Contains([]string{".SF", ".RSA", ".DSA", ".EC"}, path.Ext(upper))
}

// Writer writes a signed APK in one pass: the entries as they are given, then the APK
// Signing Block, the central directory and its end record. The digest both signatures
// sign is of the file as written, so no unsigned copy of the APK is ever on the disk.
type Writer struct {
	ctx    context.Context
	f      *os.File           // the APK being written, read back for the digest
	zip    *zipx.Writer       // the archive's entries, aligned as zipalign would
	key    *Key               // what it is signed with
	minSDK int                // the app's minimum SDK, from which the v3 signature counts
	whole  map[*zip.File]bool // the entries copied whose bytes matched their CRC
	closed bool               // set by Close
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
		whole:  map[*zip.File]bool{},
	}
}

// Has reports whether an entry of that name has been written.
func (w *Writer) Has(name string) bool { return w.zip.Has(name) }

// Copy writes the entry e of another archive under name, keeping its compressed bytes. An
// entry whose bytes do not match its CRC is refused: the packed app would carry the damage
// under a signature that says all is well.
func (w *Writer) Copy(e *zip.File, name string) error {
	if err := w.zip.Copy(e, name); err != nil {
		return err
	}
	// A 32-bit library goes in twice, and is read for this once.
	if w.whole[e] {
		return nil
	}
	if err := check(w.ctx, e); err != nil {
		return err
	}
	w.whole[e] = true
	return nil
}

// Add writes data as a new entry, compressed with method.
func (w *Writer) Add(name string, data []byte, method uint16) error {
	return w.zip.Add(name, data, method)
}

// Close adds the signing block with the v2 and v3 signatures, the central directory and
// its end record. It does not close the file.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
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
		return fmt.Errorf("making the signatures: %w", err)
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

// check reads an entry to its end, as an app does: the reader compares its bytes with the
// CRC there.
func check(ctx context.Context, e *zip.File) error {
	rc, err := e.Open()
	if err != nil {
		return fmt.Errorf("reading %s: %w", e.Name, err)
	}
	defer rc.Close()
	if _, err := io.Copy(io.Discard, stopio.Reader(ctx, rc)); err != nil {
		return fmt.Errorf("reading %s: %w", e.Name, err)
	}
	return nil
}
