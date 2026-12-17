// Package backup reads and writes backup files: an app, its expansion files and its data in one zip.
//
//	arm32on64-backup.json   what the backup is (core.Saved), and the format's number
//	app/<name>.apk          the app's APKs as they are on the phone, the original's or a packed app's
//	obb/<name>.obb          its expansion files
//	data/<area>/<path>      its data, by area: the names Android's own backups have for them (Areas)
//	storage/<folder>/<path> folders of the shared storage outside of Android/
//
// An app file reader takes it for a bundle of APKs (package apk).
package backup

import (
	"archive/zip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kanggu12/arm32on64/internal/core"
)

// MetaName is the entry that makes a zip a backup.
const MetaName = "arm32on64-backup.json"

// Format is the format's number. One that an older version cannot read gets the next.
const Format = 1

// The folders in a backup.
const (
	AppDir     = "app/"
	OBBDir     = "obb/"
	dataDir    = "data/"
	storageDir = "storage/"
)

// Areas are the parts of an app's data, as its folders on the phone: files, databases, shared_prefs, the rest of its
// data folder, its files in the shared storage, and the rest of its folder there.
var Areas = []string{"f", "db", "sp", "r", "ef", "er"}

// notData reports whether a name at the top of an area is no part of the app's data: the caches, what Android puts there,
// the areas of their own, and what arm32on64 keeps in a packed app. The app has the same list (AppData.java).
func notData(area, top string) bool {
	switch top {
	case "arm32on64", "arm32on64.xml", "arm32on64.xml.bak":
		return true
	case "files", "cache", "arm32on64-restore":
		return area == "r" || area == "er"
	case "databases", "shared_prefs", "code_cache", "no_backup", "lib":
		return area == "r"
	}
	return false
}

// endName is the last entry of the zip the app takes and gives (bootstrap/src/arm32on64/AppData.java): the files that
// could not be read, a line each.
const endName = "end"

// extraID is the number of the extra field the app writes and reads: one byte, 1 for a program, and the time of the last
// change in milliseconds.
const extraID = 0xA432

// meta is the content of MetaName.
type meta struct {
	Format int `json:"format"`
	core.Saved
}

// attributes is an entry's extra field.
func attributes(changed time.Time, program bool) []byte {
	out := binary.LittleEndian.AppendUint16(nil, extraID)
	out = binary.LittleEndian.AppendUint16(out, 9)
	if program {
		out = append(out, 1)
	} else {
		out = append(out, 0)
	}
	return binary.LittleEndian.AppendUint64(out, uint64(changed.UnixMilli()))
}

// readAttributes finds that field among an entry's extra fields; false when it has none.
func readAttributes(extra []byte) (changed time.Time, program, ok bool) {
	for len(extra) >= 4 {
		id, size := binary.LittleEndian.Uint16(extra), int(binary.LittleEndian.Uint16(extra[2:]))
		extra = extra[4:]
		if size > len(extra) {
			break
		}
		if id == extraID && size >= 9 {
			return time.UnixMilli(int64(binary.LittleEndian.Uint64(extra[1:]))), extra[0] == 1, true
		}
		extra = extra[size:]
	}
	return time.Time{}, false, false
}

// Writer writes a backup file.
type Writer struct {
	path  string
	file  *os.File
	zip   *zip.Writer
	has   map[string]bool // the entries so far: a name twice would be read as one of the two
	Files int64           // how many files of data were written, the shared storage's folders among them
	Bytes int64           // their size
}

// Create begins a backup file. It is written under another name beside path and gets that name once it is whole.
func Create(file string) (*Writer, error) {
	dir := filepath.Dir(file)
	// Private to this user: an app's data may hold a person's.
	f, err := os.CreateTemp(dir, ".arm32on64-*.part")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no folder %s: make it first, or give another file", dir)
	}
	if err != nil {
		return nil, fmt.Errorf("nothing can be written in %s: %w", dir, err)
	}
	return &Writer{path: file, file: f, zip: zip.NewWriter(f), has: map[string]bool{}}, nil
}

// Discard removes a backup that is not finished. After Finish it does nothing.
func (w *Writer) Discard() {
	if w.file == nil {
		return
	}
	w.file.Close()
	os.Remove(w.file.Name())
	w.file = nil
}

// Finish writes what the backup is, and gives the file its name. Another backup may have got that name meanwhile: the
// error is fs.ErrExist then, and FinishAs gives it another.
func (w *Writer) Finish(s core.Saved) error {
	s.Files, s.Bytes = w.Files, w.Bytes
	data, err := json.MarshalIndent(meta{Format, s}, "", "  ")
	if err != nil {
		return err
	}
	e, err := w.zip.CreateHeader(&zip.FileHeader{Name: MetaName, Method: zip.Deflate, Modified: s.Created})
	if err != nil {
		return err
	}
	if _, err := e.Write(data); err != nil {
		return err
	}
	if err := w.zip.Close(); err != nil {
		return err
	}
	// On the disk before it has its name: the file a person sees is whole.
	if err := w.file.Sync(); err != nil {
		return err
	}
	if err := w.file.Close(); err != nil {
		return err
	}
	return w.FinishAs(w.path)
}

// FinishAs gives a backup that is whole a name that nothing has.
func (w *Writer) FinishAs(path string) error {
	if err := nameIt(w.file.Name(), path); err != nil {
		return err
	}
	w.file = nil
	return nil
}

// nameIt gives a file a name that nothing has: a rename would replace what is there.
func nameIt(file, path string) error {
	err := os.Link(file, path)
	if err == nil {
		// Two names for one file now.
		os.Remove(file)
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return err
	}
	// A disk that gives a file one name only, such as a memory card.
	if _, err := os.Lstat(path); err == nil {
		return &fs.PathError{Op: "write", Path: path, Err: fs.ErrExist}
	}
	return os.Rename(file, path)
}

// add writes one entry from r, and returns its size.
func (w *Writer) add(h *zip.FileHeader, r io.Reader) (int64, error) {
	if w.has[h.Name] {
		return 0, fmt.Errorf("%s is there twice", h.Name)
	}
	w.has[h.Name] = true
	e, err := w.zip.CreateHeader(h)
	if err != nil || r == nil {
		return 0, err
	}
	return io.Copy(e, r)
}

// App writes one of the app's APKs, or an expansion file, under its file name. They are compressed inside.
func (w *Writer) App(dir, name string, changed time.Time, r io.Reader) error {
	_, err := w.add(&zip.FileHeader{Name: dir + name, Method: zip.Store, Modified: changed}, r)
	return err
}

// Data writes a file of the app's data, or a folder when r is nil. name is its path in the area. What belongs to the phone
// and not to the app is left out: a restore would not take it.
func (w *Writer) Data(area, name string, changed time.Time, program bool, r io.Reader) error {
	if top, _, _ := strings.Cut(name, "/"); notData(area, top) {
		return nil
	}
	return w.data(dataDir+area+"/"+name, changed, program, r)
}

// Storage writes a file of a folder of the shared storage, or a folder when r is nil. name is its path from the top.
func (w *Writer) Storage(name string, changed time.Time, r io.Reader) error {
	return w.data(storageDir+name, changed, false, r)
}

func (w *Writer) data(name string, changed time.Time, program bool, r io.Reader) error {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: changed, Extra: attributes(changed, program)}
	if r == nil {
		// A folder's name ends in a slash; the area itself has no more than that.
		if !strings.HasSuffix(name, "/") {
			h.Name += "/"
		}
		h.Method = zip.Store
		// Named by a file in it already.
		if w.has[h.Name] {
			return nil
		}
	}
	n, err := w.add(h, r)
	if r != nil && err == nil {
		w.Files++
		w.Bytes += n
	}
	return err
}

// FromApp writes the data a packed app gave as a zip, and returns the names of the files it could not read.
func (w *Writer) FromApp(file string, done func(int64)) ([]string, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return nil, errCut
	}
	defer z.Close()
	var unread []string
	end := false
	for _, f := range z.File {
		if f.Name == endName {
			end = true
			text, err := readAll(f)
			if err != nil {
				return nil, err
			}
			unread = strings.FieldsFunc(string(text), func(r rune) bool { return r == '\n' })
			continue
		}
		area, name, ok := strings.Cut(f.Name, "/")
		if !ok || !slices.Contains(Areas, area) || !Local(name) {
			return nil, fmt.Errorf("the app gave a file named %q, which is none of its data", f.Name)
		}
		changed, program, _ := readAttributes(f.Extra)
		if strings.HasSuffix(f.Name, "/") {
			err = w.Data(area, name, changed, false, nil)
		} else {
			err = func() error {
				r, err := f.Open()
				if err != nil {
					return err
				}
				defer r.Close()
				return w.Data(area, name, changed, program, r)
			}()
		}
		if err != nil {
			return nil, err
		}
		done(w.Bytes)
	}
	if !end {
		return nil, errCut
	}
	return unread, nil
}

// errCut is data that did not come whole.
var errCut = errors.New("the app's data did not arrive whole")

// readAll reads a small entry.
func readAll(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, 1<<20))
}

// Local reports whether a path in a backup stays in the folder it is in: no ".." and nothing absolute. An empty one is the
// folder itself. A backslash is a letter like any other on a phone, and some apps have it in a file's name.
func Local(name string) bool {
	name = strings.TrimSuffix(name, "/")
	return name == "" || path.Clean(name) == name && !path.IsAbs(name) && name != "." && name != ".." &&
		!strings.HasPrefix(name, "../") && !strings.Contains(name, "\x00")
}

// File is an opened backup.
type File struct {
	core.Saved
	zip  *zip.Reader
	file *os.File // what Open opened
}

// Open opens a backup file.
func Open(file string) (*File, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	b, err := func() (*File, error) {
		st, err := f.Stat()
		if err != nil {
			return nil, err
		}
		z, err := zip.NewReader(f, st.Size())
		if err != nil || !Is(z) {
			return nil, errors.New("it is not a backup of arm32on64, or it did not arrive whole")
		}
		return Read(z)
	}()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	b.file = f
	return b, nil
}

// Close closes the file Open opened.
func (b *File) Close() error { return b.file.Close() }

// Is reports whether a zip is a backup.
func Is(z *zip.Reader) bool {
	return slices.ContainsFunc(z.File, func(f *zip.File) bool { return f.Name == MetaName })
}

// Read reads what a backup says of itself, and checks the names in it.
func Read(z *zip.Reader) (*File, error) {
	b := &File{zip: z}
	found := false
	seen := map[string]bool{}
	for _, f := range z.File {
		if seen[f.Name] {
			return nil, fmt.Errorf("it has %s twice", f.Name)
		}
		seen[f.Name] = true
		if !Local(f.Name) {
			return nil, fmt.Errorf("it has a file named %q, which no backup has", f.Name)
		}
		if f.Name != MetaName {
			continue
		}
		data, err := readAll(f)
		if err != nil {
			return nil, err
		}
		var m meta
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("%s cannot be read: %w", MetaName, err)
		}
		if m.Format > Format {
			return nil, fmt.Errorf("it was made by arm32on64 %s, which is newer than this one: update arm32on64", m.MadeWith)
		}
		b.Saved, found = m.Saved, true
	}
	if !found {
		return nil, errors.New("it is not a backup of arm32on64")
	}
	return b, nil
}

// entries lists the entries in one of the backup's folders, with their names in it.
func (b *File) entries(dir string) []entry {
	var out []entry
	for _, f := range b.zip.File {
		if name, ok := strings.CutPrefix(f.Name, dir); ok && name != "" {
			out = append(out, entry{f, name})
		}
	}
	return out
}

// entry is an entry under another name.
type entry struct {
	*zip.File
	name string
}

// HasData reports whether there is data for inside the app, files or the word that there are none.
func (b *File) HasData() bool { return len(b.entries(dataDir)) > 0 }

// DataSize is how many files of data go into the app, their bytes, and how many bytes they are on their way.
func (b *File) DataSize() (files, bytes, sent int64) {
	for _, e := range b.entries(dataDir) {
		if !strings.HasSuffix(e.name, "/") {
			files++
			bytes += int64(e.UncompressedSize64)
			sent += int64(e.CompressedSize64)
		}
	}
	return files, bytes, sent
}

// WriteData writes the zip of data that the app takes: each file as it is compressed already.
func (b *File) WriteData(to io.Writer) error {
	z := zip.NewWriter(to)
	for _, e := range b.entries(dataDir) {
		if err := copyRaw(z, e.File, e.name); err != nil {
			return err
		}
	}
	// Compressed, though it is empty: Android reads no stored entry whose size comes after it.
	if _, err := z.CreateHeader(&zip.FileHeader{Name: endName, Method: zip.Deflate}); err != nil {
		return err
	}
	return z.Close()
}

// copyRaw copies an entry's bytes as they are, under another name.
func copyRaw(z *zip.Writer, f *zip.File, name string) error {
	h := f.FileHeader
	h.Name = name
	// Its size after it, as the writer keeps no room before it for that of a file over 4 GB.
	if !strings.HasSuffix(name, "/") {
		h.Flags |= 0x8
	}
	w, err := z.CreateRaw(&h)
	if err != nil {
		return err
	}
	r, err := f.OpenRaw()
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

// ExtractStorage unpacks the folders of the shared storage into dir on this computer, but for what skip says to leave out
// by its path. done is told the bytes.
func (b *File) ExtractStorage(dir string, skip func(name string) bool, done func(int64)) error {
	var sum int64
	for _, e := range b.entries(storageDir) {
		if skip(e.name) {
			continue
		}
		// Read checked the names; a name that this system reads otherwise goes no further either.
		local := filepath.FromSlash(strings.TrimSuffix(e.name, "/"))
		if !filepath.IsLocal(local) || filepath.Separator != '/' && strings.ContainsRune(e.name, filepath.Separator) {
			return fmt.Errorf("this computer cannot write a file named %q", e.name)
		}
		local = filepath.Join(dir, local)
		if strings.HasSuffix(e.name, "/") {
			if err := os.MkdirAll(local, 0o700); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(local), 0o700); err != nil {
			return err
		}
		n, err := extract(e.File, local)
		if err != nil {
			return err
		}
		sum += n
		done(sum)
	}
	return nil
}

// extract writes one entry to a file, with its time.
func extract(f *zip.File, local string) (int64, error) {
	r, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	out, err := os.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, r)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if changed, _, ok := readAttributes(f.Extra); ok && err == nil {
		os.Chtimes(local, changed, changed)
	}
	return n, err
}
