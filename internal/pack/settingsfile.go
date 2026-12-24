package pack

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/kanggu12/arm32on64/internal/core"
)

// SettingsLib is the settings file's name in the 64-bit library folder: a library name,
// so that the installer extracts it with the libraries, where the runtime reads it.
const SettingsLib = "libarm32on64-settings.so"

// Facts are the comment lines of the settings file that say what was packed, for List.
type Facts struct {
	App     string // the app's name
	Packer  string // the version of the tool that packed it
	Runtime string // the runtime's version
	Engine  string // the engine the app was made with, as apk.Input.Engine names it
	// Signer and Lineage say who signed the app that was packed (apksig.Record's SignerLine and LineageLine): an update
	// of it from another publisher is refused. "" in an app packed before 0.4.1, or from a packed file that could not say.
	Signer  string
	Lineage string
	// From says, for an app that keeps no Signer, where a pack since 0.4.1 took it from: FromPhone, the app the person
	// had on a phone, which a pack before 0.4.1 made with the same key and refresh packed again.
	From string
	// Vulkan says why the app's 32-bit code needs Vulkan (apk.Input.Vulkan), "" when it does not: the runtime offers the
	// app its libvulkan.so with the vulkan setting at auto when this is there (runtime/src/settings.cpp, packed_fact).
	Vulkan string
	// Reads names the settings that the runtime reads and its version does not tell (runtime.Bundle.Reads), between
	// spaces: vulkan in an app whose runtime has the Vulkan bridge, however its build is numbered. "" before 0.7.0.
	Reads string
}

// FromPhone is Facts.From for an app that refresh packed again from a phone.
const FromPhone = "phone"

// SettingsFile writes the settings file: comment lines with the facts, then one
// key=value line for every setting that is not the default. Settings only packing reads
// are left out.
func SettingsFile(f Facts, s core.Settings) []byte {
	var b bytes.Buffer
	// What the file is, for whoever opens it inside an installed app.
	b.WriteString("# Settings of the arm32on64 runtime for this app, read when it starts.\n")
	b.WriteString("# arm32on64 set changes them on a device without a new install.\n")
	// The facts as comments: list and report read them, and the runtime the one of Vulkan.
	fmt.Fprintf(&b, "# app: %s\n", oneLine(f.App))
	fmt.Fprintf(&b, "# packer: %s\n", oneLine(f.Packer))
	fmt.Fprintf(&b, "# runtime: %s\n", oneLine(f.Runtime))
	fmt.Fprintf(&b, "# engine: %s\n", oneLine(f.Engine))
	// Who signed the app, for whatever installs over it; the bootstrap and the runtime skip these lines.
	if f.Signer != "" {
		fmt.Fprintf(&b, "# signer: %s\n", oneLine(f.Signer))
	}
	if f.Lineage != "" {
		fmt.Fprintf(&b, "# lineage: %s\n", oneLine(f.Lineage))
	}
	if f.From != "" {
		fmt.Fprintf(&b, "# from: %s\n", oneLine(f.From))
	}
	// What the runtime reads, for the tool and the screen on the phone.
	if f.Reads != "" {
		fmt.Fprintf(&b, "# reads: %s\n", oneLine(f.Reads))
	}
	// The one fact the runtime reads.
	if f.Vulkan != "" {
		fmt.Fprintf(&b, "# vulkan: %s\n", oneLine(f.Vulkan))
	}
	// In the order settings lists them: two packs of one app give the same bytes.
	for _, k := range core.SettingKeys {
		info, _ := core.Setting(k)
		// Defaults are left out, so the runtime's own default applies if it ever changes.
		if v := s[k]; v != "" && !info.Packing {
			fmt.Fprintf(&b, "%s=%s\n", k, oneLine(v))
		}
	}
	return b.Bytes()
}

// oneLine keeps text on one line: control characters become spaces.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		// A line break in an app's name would end the comment and start a setting.
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// settingsMost is the most of a settings file the runtime reads, 64 KB
// (runtime/src/settings_text.h): what lies past it is not read here either.
const settingsMost = 65536

// ParseSettingsFile reads a settings file back: its facts and its settings. It reads the
// file as the runtime does (runtime/src/settings_text.h): its first 64 KB, a line ending at
// a line feed or a carriage return, # starting a comment, the bytes up to the space off the
// ends of keys and values, keys in any case, a line without = ignored, the last line of a
// key winning. Values are as written; core.TakenValue takes them as the runtime does.
func ParseSettingsFile(data []byte) (Facts, core.Settings) {
	var f Facts
	s := core.Settings{}
	if len(data) > settingsMost {
		data = data[:settingsMost]
	}
	for _, line := range strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = core.TrimBlank(line)
		// A comment line: a fact when it reads "name: value", else just words.
		if rest, ok := strings.CutPrefix(line, "#"); ok {
			k, v, ok := strings.Cut(rest, ":")
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			switch strings.TrimSpace(k) {
			case "app":
				f.App = v
			case "packer":
				f.Packer = v
			case "runtime":
				f.Runtime = v
			case "engine":
				f.Engine = v
			case "signer":
				f.Signer = v
			case "lineage":
				f.Lineage = v
			case "from":
				f.From = v
			case "vulkan":
				f.Vulkan = v
			case "reads":
				f.Reads = v
			}
			continue
		}
		// A comment after a setting, as the runtime allows.
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		k, v, ok := strings.Cut(line, "=")
		// A line the runtime would skip is skipped here too.
		if !ok || core.TrimBlank(k) == "" {
			continue
		}
		// Keys in any case, as the runtime compares them.
		s[core.LowerASCII(core.TrimBlank(k))] = core.TrimBlank(v)
	}
	return f, s
}
