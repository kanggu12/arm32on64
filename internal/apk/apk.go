// Package apk opens an app file, a plain .apk or a bundle of split APKs (.apks, .xapk,
// .apkm), and says what is in it: the app's identity, its native code and engine, its
// expansion files and whether it was packed already.
package apk

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/kanggu12/arm32on64/internal/apksig"
	"github.com/kanggu12/arm32on64/internal/arsc"
	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/backup"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// MarkerKey is the <meta-data> name packing adds to the manifest, with the packing tool's
// version as its value. Finding it means the app was packed already.
const MarkerKey = "arm32on64.version"

// TargetKey is the <meta-data> packing adds when it raised the target SDK, with the
// target the app had. The bootstrap reads it to make up for the raise.
const TargetKey = "arm32on64.target"

// RuntimeLib is the runtime's library name, in the 64-bit library folder of a packed app.
const RuntimeLib = "libarm32.so"

// The 32-bit ARM library folders, in the order Android prefers them.
var ARM32ABIs = []string{"armeabi-v7a", "armeabi"}

// APK is one APK of an app file.
type APK struct {
	Name     string              // its name in the bundle, or the file name of a plain APK
	Zip      *zip.Reader         // its entries
	Size     int64               // its size in bytes
	Manifest *axml.Document      // its parsed AndroidManifest.xml
	Info     axml.Info           // what the manifest says
	Libs     map[string][]string // library file names by ABI folder (Library), sorted
	src      io.ReaderAt         // its bytes, for WriteAPKs
}

// Certificate is the certificate the APK is signed with by the APK signature schemes, unchecked
// (apksig.Certificate).
func (a *APK) Certificate() ([]byte, error) { return apksig.Certificate(a.src, a.Size) }

// Signer checks the signature of every APK of the app, as Android does, and says who signed the app: the base's signers,
// which every split must have too. The answer is kept: every byte of the app is read for it.
func (in *Input) Signer(ctx context.Context) (apksig.Signer, error) {
	if in.signer != nil {
		return in.signer.s, in.signer.err
	}
	var out apksig.Signer
	var err error
	for i, a := range in.APKs {
		var s apksig.Signer
		s, err = apksig.Verify(ctx, a.src, a.Size)
		// Stopped, or a file that could not be read: nothing is known, and nothing is kept.
		if ctx.Err() != nil {
			return apksig.Signer{}, ctx.Err()
		}
		if err != nil {
			break
		}
		if i == 0 {
			out = s
			continue
		}
		// Android installs the splits of an app only with the base's signers.
		if !slices.Equal(s.Record().Certs, out.Record().Certs) {
			err = &apksig.BrokenError{Why: a.Name + " is signed by another publisher than the base APK"}
			break
		}
	}
	if err != nil {
		out = apksig.Signer{}
	}
	in.signer = &signed{out, err}
	return out, err
}

// signed is what Signer found.
type signed struct {
	s   apksig.Signer
	err error
}

// OBB is one expansion file that comes with the app.
type OBB struct {
	Name  string                        // its file name, such as main.12.org.example.app.obb
	Size  int64                         // its size in bytes
	Open  func() (io.ReadCloser, error) // reads it
	Entry *zip.File                     // its entry, when it is inside a bundle
	Path  string                        // its file, when it lies next to a plain APK
}

// Input is an opened app file.
type Input struct {
	Path   string // the file that was opened
	Bundle bool   // whether it is a bundle of split APKs
	APKs   []*APK // every APK, the base first
	OBBs   []OBB  // its expansion files
	// NotCarried are a bundle's other files for the phone's storage (Android/data/...), by their names in it.
	NotCarried []string
	// Backup is what the file says of itself when it is a backup with the app in it.
	Backup  *core.Saved
	closers []io.Closer
	tmp     string // a folder for inner APKs that had to be unpacked, removed by Close
	// unpacked is what the inner APKs that had to be unpacked said they come to, together.
	unpacked uint64
	signer   *signed // what Signer found, once it was asked for
	// manifests is what the manifests read so far say they come to, together.
	manifests uint64
	info      *core.ApkInfo // what Info gives, once it was asked for
	parsed    []*arsc.Table // what tables gives, once it was asked for
}

// Base returns the base APK, the one without a split name.
func (in *Input) Base() *APK { return in.APKs[0] }

// Close releases the files the input holds open.
func (in *Input) Close() error {
	var first error
	for i := len(in.closers) - 1; i >= 0; i-- {
		if err := in.closers[i].Close(); err != nil && first == nil {
			first = err
		}
	}
	in.closers = nil
	if in.tmp != "" {
		os.RemoveAll(in.tmp)
		in.tmp = ""
	}
	return first
}

// Open reads an app file: a plain APK, or a bundle of split APKs. Whether a zip is an APK
// or a bundle goes by what is in it, not by its file name. One APK of an app that comes as
// several is refused: Android does not install it, and what it lacks is not known.
func Open(file string) (*Input, error) {
	in, err := OpenPart(file)
	if err != nil {
		return nil, err
	}
	if a := in.Base(); !in.Bundle && (a.Info.Split != "" || a.Info.NeedsSplits) {
		in.Close()
		return nil, fmt.Errorf("%s is one part of an app that comes as several APKs: give them all as one .apks, .xapk or .apkm file", filepath.Base(file))
	}
	return in, nil
}

// OpenPart is Open for any APK, one part of an app included.
func OpenPart(file string) (*Input, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, openError(file, err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, openError(file, err)
	}
	if st.IsDir() {
		f.Close()
		return nil, fmt.Errorf("%s is a folder: give the app file in it", file)
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		defer f.Close()
		return nil, notZip(f, file, st.Size(), err)
	}
	in := &Input{Path: file, closers: []io.Closer{f}}
	// A plain APK has its manifest at the top.
	if zipx.Find(z, "AndroidManifest.xml") != nil {
		// Said when it is opened, with the name: packing would stop on it later, unnamed.
		if name := twice(z); name != "" {
			in.Close()
			return nil, fmt.Errorf("%s has %s twice, which Android does not install: get the app file again", filepath.Base(file), name)
		}
		a, err := in.readAPK(filepath.Base(file), z, st.Size())
		if err != nil {
			in.Close()
			return nil, Damaged(file, err)
		}
		a.src = f
		in.APKs = []*APK{a}
		in.OBBs = obbsBeside(file, a.Info.Package)
		return in, nil
	}
	if err := in.openBundle(f, z); err != nil {
		in.Close()
		return nil, Damaged(file, err)
	}
	return in, nil
}

// openError says in one sentence why an app file cannot be opened, and what to do.
func openError(file string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("there is no file %s: check its name and folder", file)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("%s may not be read by this user: make it readable, or copy it somewhere you can read", file)
	}
	return fmt.Errorf("%s cannot be read (%v): copy it somewhere else and try again", file, cause(err))
}

// cause is the reason inside a file error, without the operation and path the message
// names in its own words.
func cause(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// notZip says what a file that is not a readable zip is: empty, a zip cut short or
// damaged (a download that stopped, mostly), or something else than an app file.
func notZip(f *os.File, file string, size int64, err error) error {
	name := filepath.Base(file)
	if size == 0 {
		return fmt.Errorf("%s is empty: download it again", name)
	}
	// A zip starts with a file header; one that has it but no directory at its end was
	// cut short.
	head := make([]byte, 4)
	if _, rerr := f.ReadAt(head, 0); rerr == nil && bytes.Equal(head, []byte("PK\x03\x04")) {
		return fmt.Errorf("%s is cut short or damaged (%v): download it again", name, err)
	}
	return fmt.Errorf("%s is not an app file: arm32on64 takes .apk, .xapk, .apks and .apkm files", name)
}

// Damaged gives an error from reading an app file's contents, a checksum or data that
// cannot be unpacked, in words that say the file is damaged, and passes others through.
func Damaged(file string, err error) error {
	var corrupt flate.CorruptInputError
	if errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrAlgorithm) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &corrupt) {
		name := filepath.Base(file)
		// The file's name once, though the reader that failed may have named it too.
		return fmt.Errorf("%s is damaged (%s): download it again", name, strings.TrimPrefix(err.Error(), name+": "))
	}
	return err
}

// twice returns the first entry name that comes twice in a zip, or "".
func twice(z *zip.Reader) string {
	seen := make(map[string]bool, len(z.File))
	for _, e := range z.File {
		if seen[e.Name] {
			return e.Name
		}
		seen[e.Name] = true
	}
	return ""
}

// manifestsMost is the most that all the manifests of one app may come to: an app's base has one of a few MB at the most,
// and its splits small ones.
const manifestsMost = 32 << 20

// readAPK reads one APK's manifest and native library list.
func (in *Input) readAPK(name string, z *zip.Reader, size int64) (*APK, error) {
	e := zipx.Find(z, "AndroidManifest.xml")
	if e == nil {
		return nil, fmt.Errorf("%s has no AndroidManifest.xml", name)
	}
	// All of an app's manifests together, by the sizes they say, which is all the zip reader gives of them: each is read
	// whole and kept, and a bundle of many made to be large would take the memory of whoever reads it.
	in.manifests += e.UncompressedSize64
	if in.manifests > manifestsMost {
		return nil, fmt.Errorf("%s: its APKs' manifests come to more than %d MB together, which no app's do: the file is damaged, or made to fill the memory",
			filepath.Base(in.Path), manifestsMost>>20)
	}
	data, err := zipx.ReadAll(e, 16<<20)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	doc, err := axml.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: the manifest cannot be read: %w", name, err)
	}
	info, err := doc.Info()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	a := &APK{Name: name, Zip: z, Size: size, Manifest: doc, Info: info, Libs: map[string][]string{}}
	for _, e := range z.File {
		if abi, lib, ok := Library(e.Name); ok {
			a.Libs[abi] = append(a.Libs[abi], lib)
		}
	}
	for _, libs := range a.Libs {
		sort.Strings(libs)
	}
	return a, nil
}

// Library gives the ABI folder and the file name of an entry that Android's installer takes for a native library:
// lib/<abi>/lib*.so. Any other file in a library folder, such as a text or a debugger's program, is none: it neither
// picks the code an app runs nor is it unpacked.
func Library(entry string) (abi, file string, ok bool) {
	parts := strings.Split(entry, "/")
	// Right in an ABI's folder: the installer looks no deeper.
	if len(parts) != 3 || parts[0] != "lib" || parts[1] == "" {
		return "", "", false
	}
	if !strings.HasPrefix(parts[2], "lib") || !strings.HasSuffix(parts[2], ".so") {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// entryPath is an entry's name with forward slashes: some Windows tools write the folders
// of a zip with backslashes.
func entryPath(name string) string { return strings.ReplaceAll(name, `\`, "/") }

// fileName is the last part of an entry's name, as a name any system takes for a file: a
// bundle comes from anywhere, and its names become files here.
func fileName(entry string) string {
	return strings.Map(func(r rune) rune {
		// What Windows keeps for itself, and what would not show or would move a cursor.
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`:*?"<>|`, r) {
			return '_'
		}
		return r
	}, path.Base(entryPath(entry)))
}

// leftover reports whether an entry is what macOS adds to a zip for its own use: a twin of
// each file, with the file's name and none of its contents.
func leftover(name string) bool {
	return strings.HasPrefix(name, "__MACOSX/") || strings.HasPrefix(path.Base(name), "._")
}

// openBundle reads the split APKs and expansion files of a bundle.
func (in *Input) openBundle(f *os.File, z *zip.Reader) error {
	in.Bundle = true
	// Which of two files of one name is meant is not known.
	if name := twice(z); name != "" {
		return fmt.Errorf("%s has %s twice: make the bundle again", filepath.Base(in.Path), name)
	}
	// A backup has the app in a folder of its own: an APK among the app's data is data.
	inBackup := backup.Is(z)
	if inBackup {
		b, err := backup.Read(z)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(in.Path), err)
		}
		if !b.App {
			return &DataOnlyError{filepath.Base(in.Path), b.Saved}
		}
		in.Backup = &b.Saved
	}
	var names []*zip.File
	hasSplits := false
	for _, e := range z.File {
		if strings.HasPrefix(entryPath(e.Name), "splits/") && strings.HasSuffix(e.Name, ".apk") {
			hasSplits = true
		}
	}
	for _, e := range z.File {
		name := entryPath(e.Name)
		lower := strings.ToLower(name)
		switch {
		case leftover(name) || inBackup && !strings.HasPrefix(name, backup.AppDir) && !strings.HasPrefix(name, backup.OBBDir):
			continue
		case strings.HasSuffix(lower, ".obb"):
			e := e
			obb := path.Base(name)
			if !bootstrap.TakesOBB(obb) {
				return fmt.Errorf("%s holds an expansion file named %q, and only letters, digits, spaces and . - _ can be in such a name: "+
					"rename it to main.<version>.<package>.obb and make the bundle again", filepath.Base(in.Path), obb)
			}
			in.OBBs = append(in.OBBs, OBB{Name: obb, Size: int64(e.UncompressedSize64), Open: e.Open, Entry: e})
		case strings.HasPrefix(lower, "android/") && !strings.HasSuffix(lower, "/"):
			in.NotCarried = append(in.NotCarried, name)
		case strings.HasSuffix(lower, ".apk"):
			// bundletool's .apks also carries whole APKs for old Android beside the
			// splits: the splits are what an install takes, with the app's asset packs,
			// which are splits of their own.
			if hasSplits && !strings.HasPrefix(name, "splits/") && !strings.HasPrefix(name, "asset-slices/") {
				continue
			}
			names = append(names, e)
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("%s has no AndroidManifest.xml and no APKs inside: it is not an app file", filepath.Base(in.Path))
	}
	for _, e := range names {
		if e.Flags&0x1 != 0 {
			return fmt.Errorf("%s inside %s is encrypted: unpack the bundle with the app that made it first",
				e.Name, filepath.Base(in.Path))
		}
		r, size, err := in.innerReader(f, e)
		if err != nil {
			return err
		}
		iz, err := zip.NewReader(r, size)
		if err != nil {
			return fmt.Errorf("%s inside %s is not an APK: %w", e.Name, filepath.Base(in.Path), err)
		}
		if name := twice(iz); name != "" {
			return fmt.Errorf("%s inside %s has %s twice, which Android does not install: get the app file again", e.Name, filepath.Base(in.Path), name)
		}
		a, err := in.readAPK(fileName(e.Name), iz, size)
		if err != nil {
			return err
		}
		a.src = r
		in.APKs = append(in.APKs, a)
	}
	// bundletool writes its splits once per range of Android versions: base-master.apk for
	// the oldest, base-master_2.apk for a later one. Every device takes the oldest's, whose
	// names are the shortest.
	if hasSplits {
		in.APKs = oneEach(in.APKs)
	}
	return in.assemble()
}

// DataOnlyError is a backup without the app in it, which no install takes.
type DataOnlyError struct {
	name  string
	Saved core.Saved
}

func (e *DataOnlyError) Error() string {
	return fmt.Sprintf("%s holds the data of %s, and not the app: `arm32on64 restore --no-app` puts it into the app on a device", e.name, e.Saved.Label)
}

// assemble puts the APKs of an app in order and checks that they are one app.
func (in *Input) assemble() error {
	in.nameApart()
	// The base first, then the splits by name, as an install lists them.
	sort.SliceStable(in.APKs, func(i, j int) bool {
		bi, bj := in.APKs[i].Info.Split == "", in.APKs[j].Info.Split == ""
		if bi != bj {
			return bi
		}
		return in.APKs[i].Info.Split < in.APKs[j].Info.Split
	})
	if in.APKs[0].Info.Split != "" {
		return fmt.Errorf("%s has split APKs but no base APK", filepath.Base(in.Path))
	}
	// Every split must belong to the base: one bundle, one app.
	pkg := in.APKs[0].Info.Package
	for _, a := range in.APKs[1:] {
		if a.Info.Split == "" {
			return fmt.Errorf("%s has two base APKs (%s and %s)", filepath.Base(in.Path), in.APKs[0].Name, a.Name)
		}
		if a.Info.Package != pkg {
			return fmt.Errorf("%s holds APKs of two apps (%s and %s)", filepath.Base(in.Path), pkg, a.Info.Package)
		}
	}
	return nil
}

// Part is one APK of an app that is not in a file here, such as one on a device.
type Part struct {
	Name string      // its file name
	R    io.ReaderAt // its bytes
	Size int64       // how many there are
}

// OpenParts reads an app from its APKs. name is what the app is called in errors.
func OpenParts(name string, parts []Part) (*Input, error) {
	in := &Input{Path: name, Bundle: len(parts) > 1}
	for _, p := range parts {
		z, err := zip.NewReader(p.R, p.Size)
		if err != nil {
			return nil, fmt.Errorf("%s of %s is not an APK: %w", p.Name, name, err)
		}
		a, err := in.readAPK(p.Name, z, p.Size)
		if err != nil {
			return nil, err
		}
		a.src = p.R
		in.APKs = append(in.APKs, a)
	}
	if len(in.APKs) == 0 {
		return nil, fmt.Errorf("%s has no APKs", name)
	}
	if err := in.assemble(); err != nil {
		return nil, err
	}
	return in, nil
}

// OpenAPKs is OpenParts for files on this computer.
func OpenAPKs(name string, files []string) (*Input, error) {
	var parts []Part
	var closers []io.Closer
	in, err := func() (*Input, error) {
		for _, file := range files {
			f, err := os.Open(file)
			if err != nil {
				return nil, err
			}
			closers = append(closers, f)
			st, err := f.Stat()
			if err != nil {
				return nil, err
			}
			parts = append(parts, Part{filepath.Base(file), f, st.Size()})
		}
		return OpenParts(name, parts)
	}()
	if err != nil {
		for _, c := range closers {
			c.Close()
		}
		return nil, err
	}
	in.closers = closers
	return in, nil
}

// oneEach keeps one APK for each split name, the one with the shortest file name.
func oneEach(apks []*APK) []*APK {
	best := map[string]*APK{}
	for _, a := range apks {
		if b := best[a.Info.Split]; b == nil || len(a.Name) < len(b.Name) {
			best[a.Info.Split] = a
		}
	}
	// In the order they were in.
	return slices.DeleteFunc(apks, func(a *APK) bool { return best[a.Info.Split] != a })
}

// nameApart gives every APK a name of its own: two folders of a bundle may each hold a
// split of one name, and they end up in one folder here, where Windows and macOS do not
// tell upper case from lower.
func (in *Input) nameApart() {
	seen := map[string]bool{}
	for _, a := range in.APKs {
		stem := strings.TrimSuffix(a.Name, filepath.Ext(a.Name))
		for n := 2; seen[strings.ToLower(a.Name)]; n++ {
			a.Name = fmt.Sprintf("%s-%d.apk", stem, n)
		}
		seen[strings.ToLower(a.Name)] = true
	}
}

// What a compressed APK inside a bundle may unpack to. An APK's own entries are compressed already, or are libraries and
// data that deflate to a third of their size at the most: nothing near these is an app. Variables, so that a test need not
// unpack gigabytes.
var (
	innerMost  int64 = 4 << 30  // one APK: what Android reads without zip64, and what packing writes
	innerSlack int64 = 16 << 20 // what a small APK may come to whatever its compressed size
	innerRatio int64 = 32       // how many times its compressed size an APK may come to beyond that
)

// tooLarge is the error for an APK inside a bundle that would unpack to more than any app.
func tooLarge(e *zip.File, bundle string, size, from uint64) error {
	return fmt.Errorf("%s inside %s would unpack to %s from %s, which no app does: the file is damaged, or made to fill the disk",
		e.Name, filepath.Base(bundle), megabytes(size), megabytes(from))
}

// megabytes is a size in MB, in KB below one and in GB past a thousand, for a person to read.
func megabytes(n uint64) string {
	switch {
	case n >= 1000<<20:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n < 1<<20:
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// innerReader gives the bytes of an APK inside a bundle: straight from the bundle when
// it is stored, else unpacked to a temporary file.
func (in *Input) innerReader(f *os.File, e *zip.File) (io.ReaderAt, int64, error) {
	if e.Method == zip.Store {
		off, err := e.DataOffset()
		if err != nil {
			return nil, 0, err
		}
		return io.NewSectionReader(f, off, int64(e.UncompressedSize64)), int64(e.UncompressedSize64), nil
	}
	// Said before anything is written: the size an entry says is all that the zip reader gives of it, and a bundle made
	// to fill the disk says a size no app has.
	size, from := e.UncompressedSize64, e.CompressedSize64
	if size > uint64(innerMost) || size > uint64(innerSlack)+uint64(innerRatio)*from {
		return nil, 0, tooLarge(e, in.Path, size, from)
	}
	// All of them together, against the bundle's own size.
	in.unpacked += size
	if st, err := f.Stat(); err == nil && in.unpacked > uint64(innerSlack)+uint64(innerRatio)*uint64(st.Size()) {
		return nil, 0, tooLarge(e, in.Path, size, from)
	}
	if in.tmp == "" {
		dir, err := os.MkdirTemp("", "arm32on64-in-")
		if err != nil {
			return nil, 0, err
		}
		in.tmp = dir
	}
	out, err := os.CreateTemp(in.tmp, "split-*.apk")
	if err != nil {
		return nil, 0, err
	}
	in.closers = append(in.closers, out)
	rc, err := e.Open()
	if err != nil {
		return nil, 0, err
	}
	defer rc.Close()
	// No more than it said, whatever the reader lets through.
	n, err := io.Copy(out, io.LimitReader(rc, int64(size)+1))
	if err == nil && n > int64(size) {
		return nil, 0, tooLarge(e, in.Path, uint64(n), from)
	}
	if err != nil {
		return nil, 0, TempRoom(fmt.Errorf("unpacking %s: %w", e.Name, err))
	}
	return out, n, nil
}

// APKFiles gives the app's APKs as files, base first, as an install takes them: a plain
// APK is its own file, and a bundle's are written to dir.
func (in *Input) APKFiles(dir string) ([]string, error) {
	// adb installs only files that end in .apk: an APK under another name gets a copy.
	if !in.Bundle && strings.EqualFold(filepath.Ext(in.Path), ".apk") {
		return []string{in.Path}, nil
	}
	var out []string
	for i, a := range in.APKs {
		// Numbered, as an install lists them, and named for adb, whatever the name was.
		p := filepath.Join(dir, fmt.Sprintf("%02d-%s.apk", i, strings.TrimSuffix(a.Name, filepath.Ext(a.Name))))
		f, err := os.Create(p)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(f, io.NewSectionReader(a.src, 0, a.Size))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, fmt.Errorf("writing %s: %w", a.Name, err)
		}
		out = append(out, p)
	}
	return out, nil
}

// storeOBB is how a store names expansion files: main.<code>.<package>.obb and patch.<code>.<package>.obb.
var storeOBB = regexp.MustCompile(`^(?:main|patch)\.[0-9]+\.(.+)\.obb$`)

// StoreOBB reports whether name is one a store gives an expansion file of the package.
func StoreOBB(name, pkg string) bool {
	m := storeOBB.FindStringSubmatch(name)
	return m != nil && m[1] == pkg
}

// obbsBeside finds expansion files next to a plain APK, by the names a store gives them: the folder may hold other
// apps' files too.
func obbsBeside(apk, pkg string) []OBB {
	dir := filepath.Dir(apk)
	// The folder's list, by name, so main comes before patch. A folder that cannot be listed
	// has none to offer.
	files, _ := os.ReadDir(dir)
	var out []OBB
	for _, f := range files {
		if !StoreOBB(f.Name(), pkg) {
			continue
		}
		p := filepath.Join(dir, f.Name())
		// Through a link too, as the app file itself may be one.
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		out = append(out, OBB{Name: f.Name(), Size: st.Size(), Path: p,
			Open: func() (io.ReadCloser, error) { return os.Open(p) }})
	}
	return out
}

// ABIs returns every native code folder in the app, sorted.
func (in *Input) ABIs() []string {
	seen := map[string]bool{}
	for _, a := range in.APKs {
		for abi := range a.Libs {
			seen[abi] = true
		}
	}
	out := make([]string, 0, len(seen))
	for abi := range seen {
		out = append(out, abi)
	}
	sort.Strings(out)
	return out
}

// HasABI reports whether any APK has libraries for abi.
func (in *Input) HasABI(abi string) bool {
	for _, a := range in.APKs {
		if len(a.Libs[abi]) > 0 {
			return true
		}
	}
	return false
}

// GuestABI returns the 32-bit ARM folder Android would install from, "" for none.
func (in *Input) GuestABI() string {
	for _, abi := range ARM32ABIs {
		if in.HasABI(abi) {
			return abi
		}
	}
	return ""
}

// Partial reports whether the file is the base of an app in several APKs, alone and without native code: that code may
// be in one of the others.
func (in *Input) Partial() bool {
	return !in.Bundle && in.Base().Info.NamesSplits && len(in.ABIs()) == 0
}

// Packed reports whether the app was packed by this tool already, and by which version
// ("" when the marker is missing but the runtime is there).
func (in *Input) Packed() (bool, string) {
	if v, ok := in.Base().Info.MetaData[MarkerKey]; ok {
		return true, v
	}
	for _, a := range in.APKs {
		for _, libs := range a.Libs {
			for _, l := range libs {
				if l == RuntimeLib {
					return true, ""
				}
			}
		}
	}
	return false, ""
}

// Engine names the game engine or framework the native code comes from, by the library
// each one always ships: one of core's Engine names, "" for an app with no native code.
func (in *Input) Engine() string {
	has := map[string]bool{}
	native := false
	for _, a := range in.APKs {
		for _, libs := range a.Libs {
			for _, l := range libs {
				has[l] = true
				native = true
			}
		}
	}
	// Apportable names its own settings in the manifest's meta-data (apportable.abi_list and others), and its libraries
	// as the app's iOS frameworks: the meta-data says it, before any library of an engine it may carry.
	for key := range in.Base().Info.MetaData {
		if native && strings.HasPrefix(key, "apportable.") {
			return core.EngineApportable
		}
	}
	switch {
	case has["libil2cpp.so"]:
		return core.EngineUnityIL2CPP
	// Unity's Mono; libmonosgen alone is also Xamarin's, so it counts only beside Unity.
	case has["libmono.so"] || has["libmonobdwgc-2.0.so"] || (has["libmonosgen-2.0.so"] && has["libunity.so"]):
		return core.EngineUnityMono
	case has["libUE4.so"] || has["libUnreal.so"]:
		return core.EngineUnreal
	case has["libgodot_android.so"]:
		return core.EngineGodot
	case has["libgdx.so"]:
		return core.EngineLibGDX
	case has["libflutter.so"]:
		return core.EngineFlutter
	}
	// The rest put a version or an ABI in the library's name. SDL comes last: it is a
	// layer other engines are built on, so it names an app only when nothing else does.
	for _, e := range []struct{ prefix, engine string }{
		{"libcocos", core.EngineCocos}, // libcocos2dcpp.so, libcocos2djs.so, libcocos.so
		{"libQt5Core", core.EngineQt},  // libQt5Core.so, libQt5Core_armeabi-v7a.so
		{"libQt6Core", core.EngineQt},  // libQt6Core_armeabi-v7a.so
		{"libSDL", core.EngineSDL},     // libSDL2.so, libSDL3.so
		{"libsdl-1.2", core.EngineSDL}, // the name SDL 1.2's Android port gives it
	} {
		for l := range has {
			if strings.HasPrefix(l, e.prefix) {
				return e.engine
			}
		}
	}
	if native {
		return core.EngineNative
	}
	return ""
}

// Size returns the bytes an install takes: every APK and expansion file.
func (in *Input) Size() int64 {
	var n int64
	for _, a := range in.APKs {
		n += a.Size
	}
	for _, o := range in.OBBs {
		n += o.Size
	}
	return n
}

// ErrNotFound is returned when an entry is not in any APK.
var ErrNotFound = errors.New("not found")

// ReadFile reads an entry from the first APK that has it.
func (in *Input) ReadFile(name string, limit int64) ([]byte, error) {
	for _, a := range in.APKs {
		if e := zipx.Find(a.Zip, name); e != nil {
			return zipx.ReadAll(e, limit)
		}
	}
	return nil, ErrNotFound
}
