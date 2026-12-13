package sign

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/binary"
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
	// The v1-signed archive comes first; the v2 and v3 block goes into it after.
	v1 := out + ".v1"
	defer os.Remove(v1)
	if err := writeV1(ctx, in, v1, k, minSDK); err != nil {
		return err
	}
	return writeBlock(ctx, v1, out, k, minSDK)
}

// writeV1 copies the entries of in to tmp, without an old signature, and adds the JAR
// signature files.
func writeV1(ctx context.Context, in, tmp string, k *Key, minSDK int) error {
	r, err := zip.OpenReader(in)
	if err != nil {
		return fmt.Errorf("reading %s: %w", in, err)
	}
	defer r.Close()
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	// zipx keeps copied entries byte for byte and aligns the stored ones, as zipalign would.
	w := zipx.NewWriter(stopio.Writer(ctx, f), flate.DefaultCompression)
	// SHA-1 for Android before 4.3, which knows no other; SHA-256 after.
	d := digestFor(minSDK)
	// One digest per entry, in archive order, for the JAR manifest.
	var digests []entryDigest
	for _, e := range r.File {
		// The old signature is replaced.
		if isV1File(e.Name) {
			continue
		}
		if err := w.Copy(e, e.Name); err != nil {
			return err
		}
		// Folders are in the archive but not in the JAR manifest.
		if strings.HasSuffix(e.Name, "/") {
			continue
		}
		sum, err := digestOf(ctx, e, d)
		if err != nil {
			return err
		}
		digests = append(digests, entryDigest{name: e.Name, digest: sum})
	}
	mf, sf, sig, err := v1Files(digests, d, k)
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
		if err := w.Add(add.name, add.data, zipx.Deflate); err != nil {
			return err
		}
	}
	// Close writes the central directory; the file's own Close reports a full disk.
	if err := w.Close(); err != nil {
		return err
	}
	return f.Close()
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

// writeBlock writes in to out with an APK Signing Block before its central directory.
func writeBlock(ctx context.Context, in, out string, k *Key, minSDK int) error {
	f, err := os.Open(in)
	if err != nil {
		return err
	}
	defer f.Close()
	// Where the entries end and the central directory starts: the block goes between.
	l, err := findLayout(f)
	if err != nil {
		return err
	}
	// The digest covers the archive as it will be, in 1 MiB chunks, as v2 defines it.
	digest, err := chunkedDigest(ctx, f, l)
	if err != nil {
		return fmt.Errorf("digesting the APK: %w", err)
	}
	// v2 and v3 sign the same digest; one block carries both.
	block, err := signingBlock(k, digest, minSDK)
	if err != nil {
		return fmt.Errorf("making the v2 and v3 signatures: %w", err)
	}
	file, err := os.Create(out)
	if err != nil {
		return err
	}
	defer file.Close()
	o := stopio.Writer(ctx, file)
	// The entries as they are, then the block, the central directory and the end record.
	if _, err := io.Copy(o, io.NewSectionReader(f, 0, l.cdOffset)); err != nil {
		return err
	}
	if _, err := o.Write(block); err != nil {
		return err
	}
	if _, err := io.Copy(o, io.NewSectionReader(f, l.cdOffset, l.cdSize)); err != nil {
		return err
	}
	// The end record, comment and all, to change one field of.
	end := make([]byte, l.size-l.eocd)
	if _, err := f.ReadAt(end, l.eocd); err != nil {
		return err
	}
	// The central directory moved by the block's size.
	binary.LittleEndian.PutUint32(end[16:], uint32(l.cdOffset+int64(len(block))))
	if _, err := o.Write(end); err != nil {
		return err
	}
	// Close's error is a write error too: a signed APK cut short must not pass as done.
	return file.Close()
}
