package apk

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// sharedLib is a 32-bit ARM shared library with nothing but the libraries it links (DT_NEEDED), and data after them:
// what Vulkan reads of one.
func sharedLib(needed []string, data []byte) []byte { return elfLib(needed, data, false) }

// elfLib is sharedLib, its table of strings first, as a linker writes it, or with late after the dynamic section and the
// data. Its program headers load all of it to be read alone and say where its dynamic section is, which says where the
// table is; it has no section headers, which nothing that loads it reads.
func elfLib(needed []string, data []byte, late bool) []byte {
	// The strings: an empty one first, as the format asks, then each name.
	strtab := []byte{0}
	var offsets []uint32
	for _, n := range needed {
		offsets = append(offsets, uint32(len(strtab)))
		strtab = append(append(strtab, n...), 0)
	}
	const header, phdrs = 52, 2 * 32
	dynLen := uint32(len(needed)+3) * 8
	// Where each part goes: the strings, then the dynamic section, 4-aligned, then the data; or the strings last.
	strAt, dynAt := uint32(header+phdrs), uint32(0)
	if late {
		dynAt = strAt
		strAt = dynAt + dynLen + uint32(len(data))
	} else {
		dynAt = (strAt + uint32(len(strtab)) + 3) &^ 3
	}
	dataAt := dynAt + dynLen
	total := max(strAt+uint32(len(strtab)), dataAt+uint32(len(data)))
	out := make([]byte, total)
	le := binary.LittleEndian
	// The ELF header: 32-bit, little-endian, a shared object for ARM, two program headers, no sections.
	copy(out, []byte{0x7f, 'E', 'L', 'F', 1, 1, 1})
	le.PutUint16(out[16:], 3)
	le.PutUint16(out[18:], 40)
	le.PutUint32(out[20:], 1)
	le.PutUint32(out[28:], header)
	le.PutUint32(out[36:], 0x5000000)
	le.PutUint16(out[40:], header)
	le.PutUint16(out[42:], 32)
	le.PutUint16(out[44:], 2)
	le.PutUint16(out[46:], 40)
	// PT_LOAD of all of it at address 0, to be read alone; PT_DYNAMIC.
	phdr := func(at int, typ, off, size, flags uint32) {
		for i, v := range []uint32{typ, off, off, off, size, size, flags, 4} {
			le.PutUint32(out[at+4*i:], v)
		}
	}
	phdr(header, 1, 0, total, 4)
	phdr(header+32, 2, dynAt, dynLen, 6)
	copy(out[strAt:], strtab)
	// DT_NEEDED for each name, DT_STRTAB and DT_STRSZ, DT_NULL.
	d := out[dynAt:]
	for i, o := range offsets {
		le.PutUint32(d[8*i:], 1)
		le.PutUint32(d[8*i+4:], o)
	}
	d = d[8*len(offsets):]
	le.PutUint32(d, 5)
	le.PutUint32(d[4:], strAt)
	le.PutUint32(d[8:], 10)
	le.PutUint32(d[12:], uint32(len(strtab)))
	copy(out[dataAt:], data)
	return out
}

// TestVulkan holds what packing finds an app to need Vulkan for: a library that links libvulkan.so, and Godot 4.0 to
// 4.3 by its version; not a library that only names it to open it, data under a library's name, a newer Godot, or an
// app with no 32-bit code. Each library is stored as it is, which is read in place, and compressed, which is read as a
// stream.
func TestVulkan(t *testing.T) {
	// A name across the end of one window of the scan and the start of the next.
	across := append(bytes.Repeat([]byte{'x'}, scanChunk-10), "Godot Engine v4.1.3.stable"...)
	// A table of strings after more than a window of data: the stream goes on to it past the dynamic section.
	far := append(bytes.Repeat([]byte{'y'}, scanChunk+100), "libvulkan.so\x00"...)
	links := "libgame.so links libvulkan.so"
	for _, c := range []struct {
		what string
		libs map[string][]byte
		want string
	}{
		{"a library that links it", map[string][]byte{"libmain.so": sharedLib([]string{"libc.so"}, nil),
			"libgame.so": sharedLib([]string{"libc.so", "libvulkan.so", "libm.so"}, nil)}, links},
		{"its table of strings after the dynamic section", map[string][]byte{"libgame.so": elfLib([]string{"libvulkan.so"}, nil, true)}, links},
		{"and after more than a window of data", map[string][]byte{"libgame.so": elfLib([]string{"libc.so", "libvulkan.so"}, far, true)}, links},
		{"a library that names it to open it", map[string][]byte{"libgame.so": sharedLib([]string{"libc.so"}, []byte("dlopen libvulkan.so\x00 here"))}, ""},
		{"which names it far away", map[string][]byte{"libgame.so": elfLib([]string{"libc.so"}, far, true)}, ""},
		{"data under a library's name", map[string][]byte{"libdata.so": []byte("not a library, but libvulkan.so\x00 is in it")}, ""},
		{"Godot 4.2", map[string][]byte{"libgodot_android.so": sharedLib([]string{"libc.so"}, []byte("Godot Engine v4.2.1.stable.official"))},
			godotWhy("4.2")},
		{"Godot 4.1, its version across two windows of the scan", map[string][]byte{"libgodot_android.so": sharedLib(nil, across)}, godotWhy("4.1")},
		{"Godot 4.4, which falls back to OpenGL ES", map[string][]byte{"libgodot_android.so": sharedLib([]string{"libc.so"}, []byte("Godot Engine v4.4.stable.official"))}, ""},
		{"Godot's version in another library", map[string][]byte{"libother.so": sharedLib(nil, []byte("Godot Engine v4.2.1.stable"))}, ""},
		{"no 32-bit code", nil, ""},
	} {
		for _, method := range []uint16{zipx.Store, zipx.Deflate} {
			t.Run(fmt.Sprintf("%s, method %d", c.what, method), func(t *testing.T) {
				es := baseEntries(t)
				for name, data := range c.libs {
					es = append(es, entry{"lib/armeabi-v7a/" + name, data, method})
				}
				if got, err := vulkanOfApp(t, es); err != nil || got != c.want {
					t.Errorf("Vulkan() = %q, %v; want %q", got, err, c.want)
				}
			})
		}
	}
}

// TestVulkanOfATestBuild reads a test build, packed with no 32-bit folder: its 32-bit libraries are in the 64-bit folder
// under the names packing gave them, beside the stand-ins under their own, which are no 32-bit code.
func TestVulkanOfATestBuild(t *testing.T) {
	for _, c := range []struct {
		lib  []byte
		want string
	}{
		{sharedLib([]string{"libc.so", "libvulkan.so"}, nil), "libgame.so links libvulkan.so"},
		{sharedLib([]string{"libc.so"}, nil), ""},
	} {
		es := append(baseEntries(t),
			entry{"lib/x86_64/libarm32g-libgame.so", c.lib, zipx.Deflate},
			entry{"lib/x86_64/libgame.so", []byte("the stand-in, which names libvulkan.so\x00"), zipx.Store},
			entry{"lib/x86_64/libarm32.so", []byte("the runtime"), zipx.Store})
		if got, err := vulkanOfApp(t, es); err != nil || got != c.want {
			t.Errorf("Vulkan() = %q, %v; want %q", got, err, c.want)
		}
	}
}

// counted reads from data, and counts the bytes it gave.
type counted struct {
	data []byte
	read int
}

func (c *counted) ReadAt(p []byte, off int64) (int, error) {
	n, err := bytes.NewReader(c.data).ReadAt(p, off)
	c.read += n
	return n, err
}

// TestVulkanReadsLittle holds the reading of a library to its parts: in place, its headers, dynamic section and names;
// as a stream, no further than its dynamic section, not the data after it.
func TestVulkanReadsLittle(t *testing.T) {
	lib := sharedLib([]string{"libc.so", "libvulkan.so"}, bytes.Repeat([]byte{'z'}, 4*scanChunk))
	in := &counted{data: lib}
	if got, err := vulkanAt(io.NewSectionReader(in, 0, int64(len(lib))), "libgame.so"); err != nil || got != "libgame.so links libvulkan.so" {
		t.Fatalf("in place: %q, %v", got, err)
	}
	if in.read > 2*headMost {
		t.Errorf("in place: %d bytes read of %d", in.read, len(lib))
	}
	stream := &counted{data: lib}
	open := func() (io.ReadCloser, error) {
		return io.NopCloser(io.NewSectionReader(stream, 0, int64(len(lib)))), nil
	}
	if got, err := vulkanStream(open, "libgame.so"); err != nil || got != "libgame.so links libvulkan.so" {
		t.Fatalf("as a stream: %q, %v", got, err)
	}
	if stream.read > scanOverlap+scanChunk {
		t.Errorf("as a stream: %d bytes read of %d", stream.read, len(lib))
	}
}

// vulkanOfApp writes an app of entries and says what Vulkan finds in it.
func vulkanOfApp(t *testing.T, es []entry) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.apk")
	writeZip(t, path, es)
	in, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	return in.Vulkan()
}

// TestInspectSaysWhetherItNeedsVulkan holds InspectWithVulkan to the rule of packing: the app of a library that links
// libvulkan.so needs it, and says why; one without says nothing. Inspect does not read it.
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
		info, err := InspectWithVulkan(path)
		if err != nil || info.Vulkan != c.want {
			t.Errorf("%v: Vulkan %q, %v; want %q", c.libs, info.Vulkan, err, c.want)
		}
		// What only reads an app file to check it leaves the libraries alone.
		if info, err := Inspect(path); err != nil || info.Vulkan != "" {
			t.Errorf("%v: Inspect read Vulkan %q, %v", c.libs, info.Vulkan, err)
		}
	}
}
