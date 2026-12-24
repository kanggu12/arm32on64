package apk

import (
	"archive/zip"
	"bytes"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// vulkanLib is the library of Android's Vulkan loader, which the runtime has a 32-bit stand-in of.
const vulkanLib = "libvulkan.so"

// vulkanName is the library's name as a library that links it holds it in its table of strings, with its end.
var vulkanName = []byte(vulkanLib + "\x00")

// oldGodot is the version Godot writes into its library ("Godot Engine v4.2.1.stable"), of the versions whose Vulkan
// renderers have no OpenGL ES to fall back to: from 4.4 on, a Godot app falls back to OpenGL ES where Vulkan is not there.
var oldGodot = regexp.MustCompile(`Godot Engine v4\.([0-3])\.`)

// godotLib is the library a Godot app's engine is in.
const godotLib = "libgodot_android.so"

// guestPrefix is what packing puts before the name of a 32-bit library in the 64-bit folder of a test build, which has
// no 32-bit folder (runtime.GuestLibrary).
const guestPrefix = "libarm32g-"

const (
	// headMost is the most of a library's start that is read for its headers, which come first.
	headMost = 64 << 10
	// dynamicMost is the largest dynamic section that is read: thousands of entries, more than any library has.
	dynamicMost = 1 << 20
	// scanChunk is how much of a library is looked at at a time, and scanOverlap how much of the end of one is looked
	// at again with the next, so that a name across two of them is found.
	scanChunk   = 1 << 20
	scanOverlap = 64
	// namesMost is how many places of the Vulkan library's name a library read as a stream has kept: its table of
	// strings has it once, its constants a few times at most.
	namesMost = 4096
)

// Vulkan says why the app's 32-bit code cannot start without Vulkan, and "" when it can. The runtime offers the guest its
// libvulkan.so with the vulkan setting at auto only to such an app (runtime/src/app.cpp): one of its libraries links
// libvulkan.so, which the guest's linker must find for it to load, or its engine is Godot 4.0 to 4.3, which picks Vulkan
// on a phone that has it and stops where it cannot start Vulkan. Every other app draws with OpenGL ES, and goes on
// without Vulkan when it looks for it, as on a phone without Vulkan. Of each library, its headers and the dynamic section
// are read, and of Godot's its constants.
func (in *Input) Vulkan() (string, error) {
	for _, a := range in.APKs {
		for _, l := range in.guestLibs(a) {
			why, err := l.vulkan()
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", l.entry.Name, err)
			}
			if why != "" {
				return why, nil
			}
		}
	}
	return "", nil
}

// guestLib is one 32-bit library of an app: its entry, its name as the app has it, and the bytes of its APK, where it is
// read in place.
type guestLib struct {
	entry *zip.File
	name  string
	src   io.ReaderAt
}

// guestLibs lists an APK's 32-bit libraries: those of its 32-bit folder or, in a test build, which has none, the ones
// packing put into its 64-bit folder under another name.
func (in *Input) guestLibs(a *APK) []guestLib {
	var out []guestLib
	add := func(dir, file, name string) {
		if e := zipx.Find(a.Zip, "lib/"+dir+"/"+file); e != nil {
			out = append(out, guestLib{e, name, a.src})
		}
	}
	if abi := in.GuestABI(); abi != "" {
		for _, lib := range a.Libs[abi] {
			add(abi, lib, lib)
		}
		return out
	}
	// In the order of the folders' names: the same answer each time.
	for _, dir := range slices.Sorted(maps.Keys(a.Libs)) {
		for _, lib := range a.Libs[dir] {
			if own, ok := strings.CutPrefix(lib, guestPrefix); ok {
				add(dir, lib, own)
			}
		}
	}
	return out
}

// vulkan is Vulkan for one library: why it needs Vulkan, or "". A library stored as it is, as Android maps it, is read
// in place, only where its parts are; a compressed one goes by once as a stream, and no further than they are.
func (l guestLib) vulkan() (string, error) {
	if l.entry.Method == zip.Store && l.src != nil {
		if off, err := l.entry.DataOffset(); err == nil {
			return vulkanAt(io.NewSectionReader(l.src, off, int64(l.entry.UncompressedSize64)), l.name)
		}
	}
	return vulkanStream(l.entry.Open, l.name)
}

// godotWhy says why a Godot of minor version 4.x needs Vulkan.
func godotWhy(version string) string {
	return "Godot " + version + ", whose Vulkan renderers have no OpenGL ES to fall back to"
}

// elfLayout is where the parts of a 32-bit little-endian ELF file are, as its program headers say: what the loader reads
// of it too.
type elfLayout struct {
	dynOff, dynSize uint64    // the dynamic section (PT_DYNAMIC), 0 long in a file that has none
	loads           []elfLoad // the segments that are loaded (PT_LOAD)
}

// elfLoad is one segment that is loaded: where it is in the file and in memory, how long it is in the file, and whether
// it is written or run.
type elfLoad struct {
	off, vaddr, size uint64
	writable, exec   bool
}

// readELF reads the layout of a file from its first bytes; false for what is no 32-bit little-endian ELF file, or one
// whose program headers are not in them.
func readELF(head []byte) (elfLayout, bool) {
	var l elfLayout
	// Its magic, ELFCLASS32 and ELFDATA2LSB: a 32-bit ARM library.
	if len(head) < 52 || !bytes.Equal(head[:4], []byte(elf.ELFMAG)) || elf.Class(head[4]) != elf.ELFCLASS32 || elf.Data(head[5]) != elf.ELFDATA2LSB {
		return l, false
	}
	le := binary.LittleEndian
	// e_phoff, e_phentsize and e_phnum.
	phoff, phentsize, phnum := uint64(le.Uint32(head[28:])), uint64(le.Uint16(head[42:])), uint64(le.Uint16(head[44:]))
	if phentsize < 32 || phoff+phnum*phentsize > uint64(len(head)) {
		return l, false
	}
	for i := range phnum {
		// p_type, p_offset, p_vaddr, p_filesz and p_flags of an Elf32_Phdr.
		p := head[phoff+i*phentsize:]
		off, vaddr, size, flags := uint64(le.Uint32(p[4:])), uint64(le.Uint32(p[8:])), uint64(le.Uint32(p[16:])), elf.ProgFlag(le.Uint32(p[24:]))
		switch elf.ProgType(le.Uint32(p)) {
		case elf.PT_LOAD:
			l.loads = append(l.loads, elfLoad{off, vaddr, size, flags&elf.PF_W != 0, flags&elf.PF_X != 0})
		case elf.PT_DYNAMIC:
			l.dynOff, l.dynSize = off, size
		}
	}
	return l, true
}

// fileOffset is where in the file the byte the library has at vaddr once loaded is; false for one that is in no segment.
func (l elfLayout) fileOffset(vaddr uint64) (uint64, bool) {
	for _, s := range l.loads {
		if vaddr >= s.vaddr && vaddr < s.vaddr+s.size {
			return s.off + vaddr - s.vaddr, true
		}
	}
	return 0, false
}

// needed reads a dynamic section: where its table of strings is in the file, and where in that table the name of each
// library it links starts (DT_NEEDED); false where it names no table in the file.
func (l elfLayout) needed(dyn []byte) (uint64, []uint64, bool) {
	le := binary.LittleEndian
	var names []uint64
	var table uint64
	found := false
	// Elf32_Dyn: a tag and a value, up to DT_NULL.
	for i := 0; i+8 <= len(dyn); i += 8 {
		tag, val := elf.DynTag(int32(le.Uint32(dyn[i:]))), uint64(le.Uint32(dyn[i+4:]))
		if tag == elf.DT_NULL {
			break
		}
		switch tag {
		case elf.DT_NEEDED:
			names = append(names, val)
		case elf.DT_STRTAB:
			table, found = val, true
		}
	}
	if !found {
		return 0, nil, false
	}
	at, ok := l.fileOffset(table)
	return at, names, ok
}

// constants are the file's ranges of the segments that are loaded to be read alone, where a library linked as the NDK
// links keeps its constant data, Godot's version among it; or, in a library that has none such, as one linked with GNU
// ld keeps them with its code, those that are not written.
func (l elfLayout) constants() [][2]uint64 {
	var alone, notWritten [][2]uint64
	for _, s := range l.loads {
		switch {
		case !s.writable && !s.exec:
			alone = append(alone, [2]uint64{s.off, s.off + s.size})
		case !s.writable:
			notWritten = append(notWritten, [2]uint64{s.off, s.off + s.size})
		}
	}
	if len(alone) > 0 {
		return alone
	}
	return notWritten
}

// vulkanAt is vulkan for a library read in place: its headers, its dynamic section, the names it links, and of Godot's
// its constants.
func vulkanAt(r *io.SectionReader, name string) (string, error) {
	head := make([]byte, min(r.Size(), headMost))
	if _, err := r.ReadAt(head, 0); err != nil && err != io.EOF {
		return "", err
	}
	l, ok := readELF(head)
	if !ok {
		// Data under a library's name: nothing links it.
		return "", nil
	}
	if name == godotLib {
		for _, c := range l.constants() {
			version, err := godotIn(io.NewSectionReader(r, int64(c[0]), int64(c[1]-c[0])))
			if err != nil {
				return "", err
			}
			if version != "" {
				return godotWhy(version), nil
			}
		}
	}
	if l.dynSize == 0 || l.dynSize > dynamicMost {
		return "", nil
	}
	dyn := make([]byte, l.dynSize)
	if n, err := r.ReadAt(dyn, int64(l.dynOff)); err != nil && (err != io.EOF || n < len(dyn)) {
		// A section past the end of the file: none to read.
		if err == io.EOF {
			return "", nil
		}
		return "", err
	}
	table, names, ok := l.needed(dyn)
	if !ok {
		return "", nil
	}
	got := make([]byte, len(vulkanName))
	for _, n := range names {
		if k, _ := r.ReadAt(got, int64(table+n)); k == len(got) && bytes.Equal(got, vulkanName) {
			return name + " links " + vulkanLib, nil
		}
	}
	return "", nil
}

// godotIn scans r for the version of an old Godot, a window at a time: its minor version, as "4.x", or "".
func godotIn(r io.Reader) (string, error) {
	buf := make([]byte, scanOverlap+scanChunk)
	kept := 0
	for {
		n, err := io.ReadFull(r, buf[kept:])
		window := buf[:kept+n]
		if m := oldGodot.FindSubmatch(window); m != nil {
			return "4." + string(m[1]), nil
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		// The end of this window again at the start of the next.
		kept = copy(buf, window[len(window)-scanOverlap:])
	}
}

// vulkanStream is vulkan for a library that open reads as a stream, from its start, once: its headers from the first
// window; then, as they go by, the places of the Vulkan library's name, the dynamic section, and of Godot's library its
// constants. Where the dynamic section says the names it links start is matched with those places at the end, so that the
// table of strings, which comes before the dynamic section in a library, need not be kept. It reads no further than the
// last of these parts.
func vulkanStream(open func() (io.ReadCloser, error), name string) (string, error) {
	r, err := open()
	if err != nil {
		return "", err
	}
	defer r.Close()
	buf := make([]byte, scanOverlap+scanChunk)
	var (
		l       elfLayout
		dyn     []byte
		table   uint64
		names   []uint64
		parsed  bool                // the dynamic section was read whole and its names are known
		seen    = map[uint64]bool{} // where in the file the name of the Vulkan library starts, with its end
		until   uint64              // how far the stream is read at least
		pos     uint64              // where in the file the window starts
		kept    int
		godot   = name == godotLib
		godotTo uint64 // the end of Godot's constants, which are scanned
	)
	for first := true; ; first = false {
		n, rerr := io.ReadFull(r, buf[kept:])
		window := buf[:kept+n]
		end := pos + uint64(len(window))
		if first {
			var ok bool
			if l, ok = readELF(window[:min(len(window), headMost)]); !ok || l.dynSize > dynamicMost {
				return "", nil
			}
			dyn = make([]byte, l.dynSize)
			until = l.dynOff + l.dynSize
			for _, c := range l.constants() {
				godotTo = max(godotTo, c[1])
			}
		}
		// The places of the name in this window, those in the part looked at again among them once more.
		for i := 0; len(seen) < namesMost; {
			k := bytes.Index(window[i:], vulkanName)
			if k < 0 {
				break
			}
			seen[pos+uint64(i+k)] = true
			i += k + 1
		}
		// The part of the dynamic section in this window.
		if l.dynOff < end && l.dynOff+l.dynSize > pos {
			from, to := max(l.dynOff, pos), min(l.dynOff+l.dynSize, end)
			copy(dyn[from-l.dynOff:to-l.dynOff], window[from-pos:to-pos])
		}
		if godot && pos < godotTo {
			if m := oldGodot.FindSubmatch(window); m != nil {
				return godotWhy("4." + string(m[1])), nil
			}
		}
		// Once the dynamic section is whole: where the names it links are, which the stream is read on to.
		if !parsed && end >= l.dynOff+l.dynSize {
			parsed = true
			var ok bool
			if table, names, ok = l.needed(dyn); !ok {
				names = nil
			}
			for _, o := range names {
				until = max(until, table+o+uint64(len(vulkanName)))
			}
		}
		if parsed && end >= until && (!godot || end >= godotTo) {
			break
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
		// The end of this window again at the start of the next.
		kept = copy(buf, window[len(window)-scanOverlap:])
		pos = end - uint64(kept)
	}
	for _, o := range names {
		if seen[table+o] {
			return name + " links " + vulkanLib, nil
		}
	}
	return "", nil
}
