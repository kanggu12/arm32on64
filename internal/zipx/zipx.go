// Package zipx writes the zip archives an APK is: entries in the order given, an
// entry copied from another archive keeps its compressed bytes as they were, and the
// data of a stored entry starts where Android needs it to, so the system can map it
// straight from the file.
//
// Reading is the standard library's archive/zip. Writing is done here because the
// standard writer decides the extra fields itself and cannot say where an entry's
// data will start.
package zipx

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// The compression methods an APK uses.
const (
	Store   = zip.Store   // the bytes as they are: needed for anything Android maps
	Deflate = zip.Deflate // compressed: everything else
)

// The data alignments, as zipalign makes them. Android maps stored native libraries
// page by page, and 16 KiB covers phones with 16 KiB pages as well as 4 KiB ones; other
// stored entries (resources.arsc above all) only need four bytes.
const (
	LibraryAlign = 16384
	DefaultAlign = 4
)

// alignmentExtraID is the extra field zipalign pads with: two bytes of alignment, then
// zeros. Android's tools read it to keep the alignment when they rewrite an archive.
const alignmentExtraID = 0xD935

// dosEpoch is the DOS date of 1 January 1981, written on every new entry, so that the
// same input always gives the same bytes.
const dosEpoch = (1981-1980)<<9 | 1<<5 | 1

// Align returns the alignment a stored entry's data needs; deflated data needs none.
func Align(name string, method uint16) int {
	// Only stored data is ever mapped.
	if method != Store {
		return 0
	}
	// Native libraries are mapped by pages.
	if strings.HasSuffix(name, ".so") {
		return LibraryAlign
	}
	return DefaultAlign
}

// entry is what the central directory says about one written entry.
type entry struct {
	name             string // the entry's path in the archive
	flags            uint16 // general purpose bits: only UTF-8 names (bit 11) are ever set
	method           uint16 // Store or Deflate
	modTime, modDate uint16 // DOS time and date
	crc              uint32 // CRC-32 of the uncompressed data
	compressed       uint64 // size of the data as stored
	uncompressed     uint64 // size of the data once inflated
	offset           uint64 // where its local header starts
}

// Writer writes an archive entry by entry. Close writes the central directory.
type Writer struct {
	w      io.Writer         // where the archive goes
	off    uint64            // bytes written so far, which is where the next entry starts
	dir    []entry           // the entries written, for the central directory
	names  map[string]bool   // the names written, to refuse a second entry of one name
	closed bool              // set by Close, after which nothing more may be written
	level  int               // the deflate level for new entries
	fw     *flate.Writer     // reused deflate state, which is costly to set up
	buf    bytes.Buffer      // reused buffer for compressed data
	crcTab *crc32.Table      // the IEEE table, as zip uses
	cache  map[string][]byte // compressed bytes of data seen before, by content, for repeated files
}

// NewWriter returns a writer that compresses new entries at the given flate level
// (flate.DefaultCompression is a good balance for an install that runs on a phone).
func NewWriter(w io.Writer, level int) *Writer {
	return &Writer{w: w, names: map[string]bool{}, level: level, crcTab: crc32.IEEETable, cache: map[string][]byte{}}
}

// Has reports whether an entry of that name has been written.
func (w *Writer) Has(name string) bool { return w.names[name] }

// Copy writes the entry f of another archive under name, keeping its compressed bytes:
// nothing is inflated or compressed again, and the data is the same byte for byte.
func (w *Writer) Copy(f *zip.File, name string) error {
	// Encrypted entries have no place in an APK and cannot be copied as plain data.
	if f.Flags&0x1 != 0 {
		return fmt.Errorf("%s is encrypted", f.Name)
	}
	// Only the two methods Android reads.
	if f.Method != Store && f.Method != Deflate {
		return fmt.Errorf("%s uses compression method %d, which Android does not read", f.Name, f.Method)
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return fmt.Errorf("reading %s: %w", f.Name, err)
	}
	e := entry{
		name:         name,
		method:       f.Method,
		modTime:      f.ModifiedTime,
		modDate:      f.ModifiedDate,
		crc:          f.CRC32,
		compressed:   f.CompressedSize64,
		uncompressed: f.UncompressedSize64,
	}
	return w.write(e, raw)
}

// Add writes data as a new entry, compressed with method.
func (w *Writer) Add(name string, data []byte, method uint16) error {
	e := entry{
		name:         name,
		method:       method,
		modDate:      dosEpoch,
		crc:          crc32.Checksum(data, w.crcTab),
		uncompressed: uint64(len(data)),
	}
	// Stored data goes as it is.
	if method == Store {
		e.compressed = uint64(len(data))
		return w.write(e, bytes.NewReader(data))
	}
	if method != Deflate {
		return fmt.Errorf("%s: compression method %d is not one Android reads", name, method)
	}
	// The same bytes under several names (one proxy library for every 32-bit library)
	// are compressed once. The key is the data itself, exact at the cost of one copy,
	// so only small files are remembered: large ones are rarely repeated.
	small := len(data) <= 1<<20
	key := ""
	if small {
		key = string(data)
		if c, ok := w.cache[key]; ok {
			e.compressed = uint64(len(c))
			return w.write(e, bytes.NewReader(c))
		}
	}
	w.buf.Reset()
	// One deflate writer for the whole archive: its tables cost more to make than a
	// small file costs to compress.
	if w.fw == nil {
		fw, err := flate.NewWriter(&w.buf, w.level)
		if err != nil {
			return err
		}
		w.fw = fw
	} else {
		w.fw.Reset(&w.buf)
	}
	if _, err := w.fw.Write(data); err != nil {
		return err
	}
	if err := w.fw.Close(); err != nil {
		return err
	}
	c := append([]byte(nil), w.buf.Bytes()...)
	// Remembered for the next entry with the same bytes.
	if small {
		w.cache[key] = c
	}
	e.compressed = uint64(len(c))
	return w.write(e, bytes.NewReader(c))
}

// AddFile writes a file as a stored entry, streaming it: the file is read once for its
// CRC and once to copy it, so a file of any size never sits in memory.
func (w *Writer) AddFile(name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := crc32.New(w.crcTab)
	size, err := io.Copy(h, f)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	e := entry{name: name, method: Store, modDate: dosEpoch, crc: h.Sum32(),
		compressed: uint64(size), uncompressed: uint64(size)}
	return w.write(e, f)
}

// write writes one entry's local header and data, aligned as Align says.
func (w *Writer) write(e entry, data io.Reader) error {
	if w.closed {
		return errors.New("zipx: write after Close")
	}
	// Two entries of one name make an archive Android refuses.
	if w.names[e.name] {
		return fmt.Errorf("the archive has %s twice", e.name)
	}
	// Sizes and offsets past 4 GiB need zip64, which no APK needs.
	if e.compressed >= 0xFFFFFFFF || e.uncompressed >= 0xFFFFFFFF || w.off >= 0xFFFFFFFF {
		return fmt.Errorf("%s: the archive would pass 4 GiB", e.name)
	}
	// Names that are not plain ASCII are marked as UTF-8, as the zip spec asks.
	if !isASCII(e.name) {
		if !utf8.ValidString(e.name) {
			return fmt.Errorf("the name %q is not UTF-8", e.name)
		}
		e.flags |= 1 << 11
	}
	e.offset = w.off
	// The padding that makes the data start at a multiple of the alignment.
	var extra []byte
	if a := Align(e.name, e.method); a > 0 {
		// Where the data would start with a bare alignment field (6 bytes: id, size, alignment).
		start := w.off + 30 + uint64(len(e.name)) + 6
		pad := (uint64(a) - start%uint64(a)) % uint64(a)
		extra = make([]byte, 6+pad)
		binary.LittleEndian.PutUint16(extra[0:], alignmentExtraID)
		binary.LittleEndian.PutUint16(extra[2:], uint16(2+pad))
		binary.LittleEndian.PutUint16(extra[4:], uint16(a))
	}
	// The local file header, version 2.0 as Android's tools write it.
	var h [30]byte
	binary.LittleEndian.PutUint32(h[0:], 0x04034b50)
	binary.LittleEndian.PutUint16(h[4:], 20)
	binary.LittleEndian.PutUint16(h[6:], e.flags)
	binary.LittleEndian.PutUint16(h[8:], e.method)
	binary.LittleEndian.PutUint16(h[10:], e.modTime)
	binary.LittleEndian.PutUint16(h[12:], e.modDate)
	binary.LittleEndian.PutUint32(h[14:], e.crc)
	binary.LittleEndian.PutUint32(h[18:], uint32(e.compressed))
	binary.LittleEndian.PutUint32(h[22:], uint32(e.uncompressed))
	binary.LittleEndian.PutUint16(h[26:], uint16(len(e.name)))
	binary.LittleEndian.PutUint16(h[28:], uint16(len(extra)))
	if err := w.put(h[:]); err != nil {
		return err
	}
	if err := w.put([]byte(e.name)); err != nil {
		return err
	}
	if err := w.put(extra); err != nil {
		return err
	}
	// The data, counted, so that a short copy is caught here and not by the installer.
	n, err := io.Copy(w.w, data)
	w.off += uint64(n)
	if err != nil {
		return fmt.Errorf("writing %s: %w", e.name, err)
	}
	if uint64(n) != e.compressed {
		return fmt.Errorf("writing %s: %d bytes of data, the header says %d", e.name, n, e.compressed)
	}
	w.dir = append(w.dir, e)
	w.names[e.name] = true
	return nil
}

// Close writes the central directory and its end record. The archive has no comment.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	start := w.off
	for _, e := range w.dir {
		// The central directory header: made by and needed are both 2.0.
		var h [46]byte
		binary.LittleEndian.PutUint32(h[0:], 0x02014b50)
		binary.LittleEndian.PutUint16(h[4:], 20)
		binary.LittleEndian.PutUint16(h[6:], 20)
		binary.LittleEndian.PutUint16(h[8:], e.flags)
		binary.LittleEndian.PutUint16(h[10:], e.method)
		binary.LittleEndian.PutUint16(h[12:], e.modTime)
		binary.LittleEndian.PutUint16(h[14:], e.modDate)
		binary.LittleEndian.PutUint32(h[16:], e.crc)
		binary.LittleEndian.PutUint32(h[20:], uint32(e.compressed))
		binary.LittleEndian.PutUint32(h[24:], uint32(e.uncompressed))
		binary.LittleEndian.PutUint16(h[28:], uint16(len(e.name)))
		// No extra field, comment, disk number or attributes in the directory.
		binary.LittleEndian.PutUint32(h[42:], uint32(e.offset))
		if err := w.put(h[:]); err != nil {
			return err
		}
		if err := w.put([]byte(e.name)); err != nil {
			return err
		}
	}
	size := w.off - start
	// The directory itself must also stay under 4 GiB and 65535 entries without zip64.
	if len(w.dir) > 0xFFFF || w.off >= 0xFFFFFFFF {
		return errors.New("the archive needs zip64, which no APK needs")
	}
	var end [22]byte
	binary.LittleEndian.PutUint32(end[0:], 0x06054b50)
	binary.LittleEndian.PutUint16(end[8:], uint16(len(w.dir)))
	binary.LittleEndian.PutUint16(end[10:], uint16(len(w.dir)))
	binary.LittleEndian.PutUint32(end[12:], uint32(size))
	binary.LittleEndian.PutUint32(end[16:], uint32(start))
	return w.put(end[:])
}

// put writes b and counts it.
func (w *Writer) put(b []byte) error {
	n, err := w.w.Write(b)
	w.off += uint64(n)
	return err
}

// isASCII reports whether s is plain ASCII.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// ReadAll returns the inflated bytes of an entry, refusing more than limit bytes (a
// guard against an archive that claims a small file and inflates to a huge one).
func ReadAll(f *zip.File, limit int64) ([]byte, error) {
	// The header's own size is checked first: a liar is caught below as well.
	if int64(f.UncompressedSize64) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", f.Name, limit)
	}
	r, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", f.Name, err)
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", f.Name, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", f.Name, limit)
	}
	return data, nil
}

// Find returns the entry of that name, or nil.
func Find(r *zip.Reader, name string) *zip.File {
	for _, f := range r.File {
		if f.Name == name {
			return f
		}
	}
	return nil
}
