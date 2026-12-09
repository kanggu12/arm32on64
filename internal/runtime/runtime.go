// Package runtime finds the runtime bundle that packing puts into apps: the one built into
// this binary, or a folder given on the command line while developing the runtime.
//
// A bundle holds:
//
//	bundle.json                 {"version": ..., "abis": [...]}: the runtime's version and host ABIs
//	<abi>/libarm32.so           the runtime, for each host ABI
//	<abi>/libarm32proxy.so      the library that stands in for each 32-bit library
//	sysroot/bin/linker          the 32-bit guest's dynamic linker
//	sysroot/lib/*.so            the 32-bit guest's system libraries
//	arm32-agent                 the 32-bit helper the runtime starts in the guest
//	notices/                    the licenses of all of the above
package runtime

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

// embedded is the bundle built into the binary: `make runtime` copies it in.
//
//go:embed all:embedded
var embedded embed.FS

// Bundle is a runtime bundle.
type Bundle struct {
	FS      fs.FS    // its files, at the paths above
	Version string   // the runtime's version, from bundle.json
	ABIs    []string // the host ABIs it was built for
	Source  string   // where it came from: "built in", or the folder
}

// manifest is bundle.json.
type manifest struct {
	Version string   `json:"version"`
	ABIs    []string `json:"abis"`
}

// ErrNoRuntime says this binary was built without a runtime and none was given.
var ErrNoRuntime = errors.New("this build of arm32on64 has no runtime inside: build it with `make runtime`, " +
	"or give a runtime bundle folder with --runtime")

// Load returns the bundle in dir, or the built-in one when dir is "".
func Load(dir string) (*Bundle, error) {
	var fsys fs.FS
	source := "built in"
	if dir == "" {
		sub, err := fs.Sub(embedded, "embedded")
		if err != nil {
			return nil, err
		}
		if _, err := fs.Stat(sub, "bundle.json"); err != nil {
			return nil, ErrNoRuntime
		}
		fsys = sub
	} else {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("%s is not a folder", dir)
		}
		fsys = os.DirFS(dir)
		source = dir
	}
	data, err := fs.ReadFile(fsys, "bundle.json")
	if err != nil {
		return nil, fmt.Errorf("%s is not a runtime bundle: it has no bundle.json", source)
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("the runtime bundle's bundle.json cannot be read: %w", err)
	}
	b := &Bundle{FS: fsys, Version: m.Version, ABIs: m.ABIs, Source: source}
	// Every part the packing takes must be there, so that a broken bundle fails here
	// rather than in an app.
	for _, need := range []string{"sysroot/bin/linker", "arm32-agent"} {
		if _, err := fs.Stat(fsys, need); err != nil {
			return nil, fmt.Errorf("the runtime bundle (%s) has no %s", source, need)
		}
	}
	return b, nil
}

// HostFiles returns the runtime and the proxy for a host ABI.
func (b *Bundle) HostFiles(abi string) (runtime, proxy []byte, err error) {
	runtime, err = fs.ReadFile(b.FS, path.Join(abi, "libarm32.so"))
	if err != nil {
		return nil, nil, fmt.Errorf("the runtime bundle has no runtime for %s (it has %s)", abi, strings.Join(b.ABIs, ", "))
	}
	proxy, err = fs.ReadFile(b.FS, path.Join(abi, "libarm32proxy.so"))
	if err != nil {
		return nil, nil, fmt.Errorf("the runtime bundle has no proxy library for %s", abi)
	}
	return runtime, proxy, nil
}

// GuestFile is one file of the 32-bit guest system, under the name it gets in an app's
// library folder.
type GuestFile struct {
	Name string // the name in the library folder: libarm32s-<name>
	Path string // the path in the bundle
}

// GuestFiles lists the guest system's files: the linker, the system libraries and the agent.
// Android only installs files named lib*.so from an APK, so each gets such a name.
func (b *Bundle) GuestFiles() ([]GuestFile, error) {
	out := []GuestFile{{Name: "libarm32s-linker.so", Path: "sysroot/bin/linker"}}
	libs, err := fs.ReadDir(b.FS, "sysroot/lib")
	if err != nil {
		return nil, fmt.Errorf("the runtime bundle has no sysroot/lib: %w", err)
	}
	var names []string
	for _, e := range libs {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".so") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, GuestFile{Name: "libarm32s-" + n, Path: "sysroot/lib/" + n})
	}
	out = append(out, GuestFile{Name: "libarm32s-arm32-agent.so", Path: "arm32-agent"})
	return out, nil
}

// Notices lists the license files to carry in an app, by name.
func (b *Bundle) Notices() []string {
	entries, err := fs.ReadDir(b.FS, "notices")
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}
