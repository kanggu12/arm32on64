package apk

import (
	"bytes"
	"debug/elf"
	"fmt"
	"io"
	"regexp"
	"slices"

	"github.com/kanggu12/arm32on64/internal/zipx"
)

// vulkanLib is the library of Android's Vulkan loader, which the runtime has a 32-bit stand-in of.
const vulkanLib = "libvulkan.so"

// vulkanName is the library's name as a library that links it holds it, with its end.
var vulkanName = []byte(vulkanLib + "\x00")

// oldGodot is the version Godot writes into its library ("Godot Engine v4.2.1.stable"), of the versions whose Vulkan
// renderers have no OpenGL ES to fall back to: from 4.4 on, a Godot app falls back to OpenGL ES where Vulkan is not there.
var oldGodot = regexp.MustCompile(`Godot Engine v4\.([0-3])\.`)

// godotLib is the library a Godot app's engine is in.
const godotLib = "libgodot_android.so"

// libraryMost is the most of one library that is read whole: its import list is parsed only when its name is in it.
const libraryMost = 1 << 30

// scanChunk is how much of a library is looked at at a time, and scanOverlap how much of the end of one is looked at
// again with the next, so that a name across two of them is found.
const (
	scanChunk   = 1 << 20
	scanOverlap = 64
)

// Vulkan says why the app's 32-bit code cannot start without Vulkan, and "" when it can. The runtime offers the guest its
// libvulkan.so with the vulkan setting at auto only to such an app (runtime/src/app.cpp): one of its libraries links
// libvulkan.so, which the guest's linker must find for it to load, or its engine is Godot 4.0 to 4.3, which picks Vulkan
// on a phone that has it and stops where it cannot start Vulkan. Every other app draws with OpenGL ES, and goes on
// without Vulkan when it looks for it, as on a phone without Vulkan.
func (in *Input) Vulkan() (string, error) {
	abi := in.GuestABI()
	if abi == "" {
		return "", nil
	}
	for _, a := range in.APKs {
		for _, lib := range a.Libs[abi] {
			e := zipx.Find(a.Zip, "lib/"+abi+"/"+lib)
			if e == nil {
				continue
			}
			why, err := vulkanOf(e.Open, e.UncompressedSize64, lib)
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", e.Name, err)
			}
			if why != "" {
				return why, nil
			}
		}
	}
	return "", nil
}

// vulkanOf is Vulkan for one library, which open reads: why it needs Vulkan, or "".
func vulkanOf(open func() (io.ReadCloser, error), size uint64, name string) (string, error) {
	named, godot, err := scan(open, name == godotLib)
	if err != nil {
		return "", err
	}
	if godot != "" {
		return "Godot " + godot + ", whose Vulkan renderers have no OpenGL ES to fall back to", nil
	}
	if !named {
		return "", nil
	}
	// The name is in it: whether it is in the list of libraries it links, or only a name it opens by itself.
	if size > libraryMost {
		return "", nil
	}
	r, err := open()
	if err != nil {
		return "", err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, libraryMost))
	if err != nil {
		return "", err
	}
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		// Data under a library's name: nothing links it.
		return "", nil
	}
	needed, err := f.ImportedLibraries()
	if err != nil || !slices.Contains(needed, vulkanLib) {
		return "", nil
	}
	return name + " links " + vulkanLib, nil
}

// scan reads a library once: whether the name of the Vulkan library is in it, and, looked for, the minor version of an
// old Godot it says it is ("" for none).
func scan(open func() (io.ReadCloser, error), lookForGodot bool) (bool, string, error) {
	r, err := open()
	if err != nil {
		return false, "", err
	}
	defer r.Close()
	buf := make([]byte, scanOverlap+scanChunk)
	kept, named := 0, false
	for {
		n, err := io.ReadFull(r, buf[kept:])
		window := buf[:kept+n]
		if !named && bytes.Contains(window, vulkanName) {
			named = true
		}
		if lookForGodot {
			if m := oldGodot.FindSubmatch(window); m != nil {
				return named, "4." + string(m[1]), nil
			}
		}
		// Done when the name is found and nothing else is looked for, or at the end.
		if named && !lookForGodot {
			return true, "", nil
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return named, "", nil
		}
		if err != nil {
			return false, "", err
		}
		// The end of this window again at the start of the next.
		kept = copy(buf, window[len(window)-scanOverlap:])
	}
}
