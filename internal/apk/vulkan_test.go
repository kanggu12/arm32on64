package apk

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// sharedLib is a 32-bit ARM shared library with nothing but the libraries it links (DT_NEEDED), and data after it:
// what Vulkan reads of one. Its sections are a table of strings and the dynamic section that names them.
func sharedLib(needed []string, data []byte) []byte {
	// The strings: an empty one first, as the format asks, then each name.
	strtab := []byte{0}
	var offsets []uint32
	for _, n := range needed {
		offsets = append(offsets, uint32(len(strtab)))
		strtab = append(append(strtab, n...), 0)
	}
	const header, section = 52, 40
	var dyn bytes.Buffer
	for _, o := range offsets {
		binary.Write(&dyn, binary.LittleEndian, [2]uint32{1, o}) // DT_NEEDED
	}
	binary.Write(&dyn, binary.LittleEndian, [2]uint32{0, 0}) // DT_NULL
	strAt := uint32(header)
	dynAt := strAt + uint32(len(strtab))
	dynAt = (dynAt + 3) &^ 3
	dataAt := dynAt + uint32(dyn.Len())
	shAt := (dataAt + uint32(len(data)) + 3) &^ 3
	var b bytes.Buffer
	// The ELF header: 32-bit, little-endian, a shared object for ARM, three sections, no names for them.
	b.Write([]byte{0x7f, 'E', 'L', 'F', 1, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	binary.Write(&b, binary.LittleEndian, struct {
		Type, Machine                      uint16
		Version, Entry, Phoff, Shoff, Flag uint32
		Ehsize, Phentsize, Phnum           uint16
		Shentsize, Shnum, Shstrndx         uint16
	}{3, 40, 1, 0, 0, shAt, 0x5000000, header, 32, 0, section, 3, 0})
	b.Write(strtab)
	b.Write(make([]byte, int(dynAt)-b.Len()))
	b.Write(dyn.Bytes())
	b.Write(data)
	b.Write(make([]byte, int(shAt)-b.Len()))
	type sh struct{ Name, Type, Flags, Addr, Offset, Size, Link, Info, Align, Entsize uint32 }
	binary.Write(&b, binary.LittleEndian, sh{})
	binary.Write(&b, binary.LittleEndian, sh{Type: 3, Offset: strAt, Size: uint32(len(strtab)), Align: 1})
	binary.Write(&b, binary.LittleEndian, sh{Type: 6, Offset: dynAt, Size: uint32(dyn.Len()), Link: 1, Align: 4, Entsize: 8})
	return b.Bytes()
}

// TestVulkan holds what packing finds an app to need Vulkan for: a library that links libvulkan.so, and Godot 4.0 to
// 4.3 by its version; not a library that only names it to open it, data under a library's name, a newer Godot, or an
// app with no 32-bit code.
func TestVulkan(t *testing.T) {
	// A name across the end of one window of the scan and the start of the next.
	across := append(bytes.Repeat([]byte{'x'}, scanChunk-10), "Godot Engine v4.1.3.stable"...)
	for _, c := range []struct {
		what string
		libs map[string][]byte
		want string
	}{
		{"a library that links it", map[string][]byte{"libmain.so": sharedLib([]string{"libc.so"}, nil),
			"libgame.so": sharedLib([]string{"libc.so", "libvulkan.so", "libm.so"}, nil)}, "libgame.so links libvulkan.so"},
		{"a library that names it to open it", map[string][]byte{"libgame.so": sharedLib([]string{"libc.so"}, []byte("dlopen libvulkan.so\x00 here"))}, ""},
		{"data under a library's name", map[string][]byte{"libdata.so": []byte("not a library, but libvulkan.so\x00 is in it")}, ""},
		{"Godot 4.2", map[string][]byte{"libgodot_android.so": sharedLib([]string{"libc.so"}, []byte("Godot Engine v4.2.1.stable.official"))},
			"Godot 4.2, whose Vulkan renderers have no OpenGL ES to fall back to"},
		{"Godot 4.1, its version across two windows of the scan", map[string][]byte{"libgodot_android.so": sharedLib(nil, across)},
			"Godot 4.1, whose Vulkan renderers have no OpenGL ES to fall back to"},
		{"Godot 4.4, which falls back to OpenGL ES", map[string][]byte{"libgodot_android.so": sharedLib([]string{"libc.so"}, []byte("Godot Engine v4.4.stable.official"))}, ""},
		{"Godot's version in another library", map[string][]byte{"libother.so": sharedLib(nil, []byte("Godot Engine v4.2.1.stable"))}, ""},
		{"no 32-bit code", nil, ""},
	} {
		t.Run(c.what, func(t *testing.T) {
			es := baseEntries(t)
			for name, data := range c.libs {
				// Stored and compressed alike: the one is read in place, the other through its stream.
				method := zipx.Store
				if strings.HasPrefix(name, "libgame") {
					method = zipx.Deflate
				}
				es = append(es, entry{"lib/armeabi-v7a/" + name, data, method})
			}
			path := filepath.Join(t.TempDir(), "app.apk")
			writeZip(t, path, es)
			in, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			got, err := in.Vulkan()
			if err != nil || got != c.want {
				t.Errorf("Vulkan() = %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

// TestInspectSaysWhetherItNeedsVulkan holds Inspect to the rule of packing: the app of a library that links libvulkan.so
// needs it, and says why; one without says nothing.
func TestInspectSaysWhetherItNeedsVulkan(t *testing.T) {
	for _, c := range []struct {
		libs []string
		want string
	}{
		{[]string{"libc.so", "libvulkan.so"}, "libgame.so links libvulkan.so"},
		{[]string{"libc.so", "libGLESv2.so"}, ""},
	} {
		path := filepath.Join(t.TempDir(), "app.apk")
		writeZip(t, path, append(baseEntries(t), entry{"lib/armeabi-v7a/libgame.so", sharedLib(c.libs, nil), zipx.Store}))
		info, err := Inspect(path)
		if err != nil || info.Vulkan != c.want {
			t.Errorf("%v: Vulkan %q, %v; want %q", c.libs, info.Vulkan, err, c.want)
		}
	}
}
