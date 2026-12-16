package pack

import (
	"archive/zip"
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/version"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// An app that was packed before is packed again from what is in it: packing leaves every file of the app as it was, so
// the app's own files are all there. What the earlier packing added is left out, the runtime among it, and added anew.

// entry is a file of an APK, under the name the app has it by.
type entry struct {
	*zip.File
	name string
}

// earlier is what an earlier packing left in an app.
type earlier struct {
	version  string        // the version of arm32on64 that packed it, "" when it does not say
	host     string        // the 64-bit library folder it filled
	facts    Facts         // what its settings file says of it
	settings core.Settings // the settings it packed
}

// bootstrapDex is how a dex file that has the bootstrap names its class.
var bootstrapDex = []byte("Larm32on64/Bootstrap;")

// maxBootstrapDex is more than a dex with the bootstrap alone ever was: the app's own ones need no look inside.
const maxBootstrapDex = 1 << 20

// dexName is a dex file Android loads an app's classes from.
var dexName = regexp.MustCompile(`^classes[0-9]*\.dex$`)

// readEarlier finds what an earlier packing left in an app for the version of arm32on64 that packs it now, and returns nil
// for an app that was not packed.
func readEarlier(in *apk.Input, tool string) (*earlier, error) {
	packed, v := in.Packed()
	if !packed {
		return nil, nil
	}
	e := &earlier{version: v, settings: core.Settings{}}
	for _, a := range in.APKs {
		for abi, libs := range a.Libs {
			if slices.Contains(libs, apk.RuntimeLib) {
				e.host = abi
			}
		}
	}
	if e.host == "" {
		return nil, fmt.Errorf("%s was packed already, and the runtime is missing from it: pack the original app", filepath.Base(in.Path))
	}
	// Nothing in here is worth less than what a newer one put there. A build from the source after a release is as good as
	// that release, whose number it has.
	release, _, _ := strings.Cut(tool, "-")
	if version.Newer(v, release) {
		err := fmt.Errorf("%s was packed by arm32on64 %s, which is newer than this one (%s): update arm32on64", filepath.Base(in.Path), v, tool)
		if in.Backup == nil {
			// Out of a backup that would put the app there without its data.
			err = fmt.Errorf("%w, or install the file with %s", err, asIsCommand(in.Path))
		}
		return nil, err
	}
	// Its settings stay the app's, unless the person gives others.
	for _, a := range in.APKs {
		f := zipx.Find(a.Zip, "lib/"+e.host+"/"+SettingsLib)
		if f == nil {
			continue
		}
		data, err := zipx.ReadAll(f, 1<<20)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", f.Name, err)
		}
		e.facts, e.settings = ParseSettingsFile(data)
	}
	return e, nil
}

// with returns the settings to pack: the ones the app has, under the ones the person gives. One this version does not
// know, or with a value it does not take, is left to its default.
func (e *earlier) with(s core.Settings) core.Settings {
	out := core.Settings{}
	for k, v := range e.settings {
		if _, err := (core.Settings{k: v}).Validate(); err == nil {
			out[k] = v
		}
	}
	for k, v := range s {
		out[k] = v
	}
	return out
}

// ownFiles lists the files of an APK that are the app's own, under the names the app has them by. For an app that was
// not packed, those are all of them.
func (p *plan) ownFiles(a *apk.APK) ([]entry, error) {
	out := make([]entry, 0, len(a.Zip.File))
	if p.before == nil {
		for _, f := range a.Zip.File {
			out = append(out, entry{f, f.Name})
		}
		return out, nil
	}
	hostDir := "lib/" + p.before.host + "/"
	// A phone's build has the 32-bit folder as it was. A test build has its libraries in the 64-bit folder alone.
	moved := !p.in.HasABI("armeabi-v7a") && !p.in.HasABI("armeabi")
	has := map[string]bool{}
	for _, f := range a.Zip.File {
		has[f.Name] = true
	}
	for _, f := range a.Zip.File {
		name := f.Name
		lib, inHost := strings.CutPrefix(name, hostDir)
		switch {
		case strings.HasPrefix(name, NoticesDir):
			// The licenses of the parts that are added anew.
			continue
		case inHost && !moved:
			// All of it came with the packing: an app with a folder of its own there is not packed.
			continue
		case inHost:
			own, isGuest := strings.CutPrefix(lib, guestPrefix)
			switch {
			case isGuest:
				lib = own
			case lib == apk.RuntimeLib || lib == SettingsLib || strings.HasPrefix(lib, systemPrefix) || has[hostDir+guestPrefix+lib]:
				// The runtime's own, and the stand-in of a library that is there under its other name.
				continue
			}
			// What is left is the app's, data under a library's name included. The folder's age made no difference to it.
			name = "lib/armeabi-v7a/" + lib
		case dexName.MatchString(name) && f.UncompressedSize64 <= maxBootstrapDex:
			data, err := zipx.ReadAll(f, maxBootstrapDex)
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", name, err)
			}
			if bytes.Contains(data, bootstrapDex) {
				continue
			}
		}
		out = append(out, entry{f, name})
	}
	return out, nil
}
