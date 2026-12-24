// Package runtime finds the runtime bundle that packing puts into apps: the one built into
// this binary, or a folder given on the command line while developing the runtime.
//
// A bundle is a folder with a manifest, bundle.json, that lists every other file in it
// with its role, the place it takes in an APK, its size and its SHA-256:
//
//	{abi}/libarm32.so        runtime        lib/{abi}/libarm32.so
//	{abi}/libarm32proxy.so   proxy          lib/{abi}/{name}, once per 32-bit library
//	sysroot/bin/linker       guest-linker   lib/{abi}/libarm32s-linker.so
//	sysroot/lib/{lib}        guest-system,  lib/{abi}/libarm32s-{lib}
//	                         guest-stub
//	arm32-agent              guest-agent    lib/{abi}/libarm32s-arm32-agent.so
//	notices/{file}           notice         assets/arm32on64/{file}
//
// {abi} is the host ABI an app is packed for, {name} each of its 32-bit libraries.
package runtime

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// embedded is the bundle built into the binary: `make runtime` copies it in.
//
//go:embed all:embedded
var embedded embed.FS

// Format is the bundle.json format this packer reads; it refuses any other, since a new
// format means a field changed meaning or a field it would need is new.
const Format = 1

// The roles of a bundle's files.
const (
	RoleRuntime     = "runtime"      // the runtime library, one per host ABI
	RoleProxy       = "proxy"        // stands in for each 32-bit library, one per host ABI
	RoleGuestLinker = "guest-linker" // the 32-bit guest's dynamic linker
	RoleGuestSystem = "guest-system" // a 32-bit guest system library
	RoleGuestStub   = "guest-stub"   // a 32-bit library the runtime serves from the host
	RoleGuestAgent  = "guest-agent"  // the 32-bit program that serves the runtime's requests
	RoleNotice      = "notice"       // a license file, carried in the app's assets
)

// The names an app's own files get, which the runtime looks for. A bundle that asks for
// others is of a runtime this packer does not know how to feed.
const (
	GuestLibrary = "lib/{abi}/libarm32g-{name}"
	SettingsFile = "lib/{abi}/libarm32on64-settings.so"
)

// Bundle is a runtime bundle.
type Bundle struct {
	FS       fs.FS    // its files, at the paths bundle.json gives
	Version  string   // the runtime's version
	ABIs     []string // the host ABIs it has a runtime for
	GuestABI string   // the 32-bit ABI it runs
	Source   string   // where it came from: "built in", or the folder
	files    []File   // what bundle.json lists
}

// File is one file of a bundle, as bundle.json lists it.
type File struct {
	Path      string `json:"path"`       // where it is in the bundle
	Role      string `json:"role"`       // what it is: one of the Role constants
	InstallAs string `json:"install_as"` // where it goes in an APK, with {abi} and {name}
	Size      int64  `json:"size"`       // its length in bytes
	SHA256    string `json:"sha256"`     // its SHA-256, in hex
}

// manifest is bundle.json.
type manifest struct {
	Format         int      `json:"format"`
	RuntimeVersion string   `json:"runtime_version"`
	HostABIs       []string `json:"host_abis"`
	GuestABI       string   `json:"guest_abi"`
	AppFiles       struct {
		GuestLibrary string `json:"guest_library"`
		Settings     string `json:"settings"`
	} `json:"app_files"`
	Files []File `json:"files"`
}

// ErrNoRuntime says this binary was built without a runtime and none was given.
var ErrNoRuntime = errors.New("this build of arm32on64 has no runtime inside: build it with `make runtime`, " +
	"or give a runtime bundle folder with --runtime")

// Load returns the bundle in dir, or the built-in one when dir is "". It checks every file
// against bundle.json, so that a broken bundle fails here rather than in an app.
func Load(dir string) (*Bundle, error) {
	var fsys fs.FS
	source := "built in"
	if dir == "" {
		sub, err := fs.Sub(embedded, "embedded")
		if err != nil {
			return nil, err
		}
		// Only the README is there when the build had no bundle to copy in.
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
		return nil, fmt.Errorf("the runtime bundle's bundle.json (%s) cannot be read: %w", source, err)
	}
	if m.Format != Format {
		return nil, fmt.Errorf("the runtime bundle (%s) is in format %d, and this arm32on64 reads format %d: "+
			"use an arm32on64 of the same release as the runtime", source, m.Format, Format)
	}
	if m.AppFiles.GuestLibrary != GuestLibrary || m.AppFiles.Settings != SettingsFile {
		return nil, fmt.Errorf("the runtime bundle (%s) wants the app's files as %s and %s, "+
			"and this arm32on64 writes %s and %s", source, m.AppFiles.GuestLibrary, m.AppFiles.Settings,
			GuestLibrary, SettingsFile)
	}
	b := &Bundle{FS: fsys, Version: m.RuntimeVersion, ABIs: m.HostABIs, GuestABI: m.GuestABI, Source: source, files: m.Files}
	for _, f := range m.Files {
		if err := b.check(f); err != nil {
			return nil, fmt.Errorf("the runtime bundle (%s): %w", source, err)
		}
	}
	// What every app gets must be there for every host ABI the bundle names.
	for _, abi := range b.ABIs {
		if _, _, err := b.HostFiles(abi); err != nil {
			return nil, err
		}
	}
	if !slices.ContainsFunc(m.Files, func(f File) bool { return f.Role == RoleGuestLinker }) ||
		!slices.ContainsFunc(m.Files, func(f File) bool { return f.Role == RoleGuestAgent }) {
		return nil, fmt.Errorf("the runtime bundle (%s) has no guest linker or no guest agent", source)
	}
	return b, nil
}

// check makes sure one listed file is known, in its place and whole.
func (b *Bundle) check(f File) error {
	switch f.Role {
	case RoleRuntime, RoleProxy, RoleGuestLinker, RoleGuestSystem, RoleGuestStub, RoleGuestAgent:
		// Libraries go next to the app's own, where the installer extracts them.
		if !strings.HasPrefix(f.InstallAs, "lib/") || !strings.HasSuffix(f.InstallAs, ".so") && !strings.HasSuffix(f.InstallAs, "{name}") {
			return fmt.Errorf("%s goes to %s, which is not a library folder", f.Path, f.InstallAs)
		}
	case RoleNotice:
		if !strings.HasPrefix(f.InstallAs, "assets/") {
			return fmt.Errorf("%s goes to %s, which is not under assets/", f.Path, f.InstallAs)
		}
	default:
		return fmt.Errorf("%s has the role %q, which this arm32on64 does not know", f.Path, f.Role)
	}
	// A path in the bundle stays in it.
	if !fs.ValidPath(f.Path) || strings.Contains(f.InstallAs, "..") {
		return fmt.Errorf("%s is not a path inside the bundle", f.Path)
	}
	data, err := fs.ReadFile(b.FS, f.Path)
	if err != nil {
		return fmt.Errorf("%s is listed but missing", f.Path)
	}
	sum := sha256.Sum256(data)
	if int64(len(data)) != f.Size || hex.EncodeToString(sum[:]) != strings.ToLower(f.SHA256) {
		return fmt.Errorf("%s is not the file bundle.json lists (size or SHA-256 differ): build the bundle again", f.Path)
	}
	return nil
}

// install is where a file goes for a host ABI, or "" when it is not for that ABI.
func install(f File, abi string) string {
	to := strings.ReplaceAll(f.InstallAs, "{abi}", abi)
	// A file built for one ABI names that ABI's folder; a shared one names {abi}.
	if strings.HasPrefix(to, "lib/") && !strings.HasPrefix(to, "lib/"+abi+"/") {
		return ""
	}
	return to
}

// HostFiles returns the runtime and the proxy for a host ABI.
func (b *Bundle) HostFiles(abi string) (runtime, proxy []byte, err error) {
	for _, f := range b.files {
		to := install(f, abi)
		switch {
		case f.Role == RoleRuntime && to != "":
			runtime, err = fs.ReadFile(b.FS, f.Path)
		case f.Role == RoleProxy && to == "lib/"+abi+"/{name}":
			proxy, err = fs.ReadFile(b.FS, f.Path)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	if runtime == nil {
		return nil, nil, fmt.Errorf("the runtime bundle has no runtime for %s (it has %s)", abi, strings.Join(b.ABIs, ", "))
	}
	if proxy == nil {
		return nil, nil, fmt.Errorf("the runtime bundle has no proxy library for %s", abi)
	}
	return runtime, proxy, nil
}

// GuestFile is one file of the 32-bit guest system, or a notice: its name in the app's
// library folder (or in the notices folder) and its path in the bundle.
type GuestFile struct {
	Name string // the name in the folder: libarm32s-<name>, or the notice's file name
	Path string // the path in the bundle
}

// GuestFiles lists the guest system's files for a host ABI: the linker, the system
// libraries, the stubs and the agent, in bundle.json's order.
func (b *Bundle) GuestFiles(abi string) []GuestFile {
	var out []GuestFile
	for _, f := range b.files {
		switch f.Role {
		case RoleGuestLinker, RoleGuestSystem, RoleGuestStub, RoleGuestAgent:
			if to := install(f, abi); to != "" {
				out = append(out, GuestFile{Name: path.Base(to), Path: f.Path})
			}
		}
	}
	return out
}

// Reads are the settings that the bundle's runtime reads and its version does not tell, which packing writes down for the
// tool (pack.Facts.Reads): vulkan where it serves the guest a libvulkan.so, as a runtime with the Vulkan bridge does.
func (b *Bundle) Reads() []string {
	for _, f := range b.files {
		if f.Role == RoleGuestStub && path.Base(f.Path) == "libvulkan.so" {
			return []string{"vulkan"}
		}
	}
	return nil
}

// Notices lists the license files to carry in an app: their names under assets/ and
// their paths in the bundle.
func (b *Bundle) Notices() []GuestFile {
	var out []GuestFile
	for _, f := range b.files {
		if f.Role == RoleNotice {
			out = append(out, GuestFile{Name: strings.TrimPrefix(f.InstallAs, "assets/"), Path: f.Path})
		}
	}
	return out
}
