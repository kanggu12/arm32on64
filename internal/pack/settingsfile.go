package pack

import (
	"bufio"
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
}

// SettingsFile writes the settings file: comment lines with the facts, then one
// key=value line for every setting that is not the default. Settings only packing reads
// are left out.
func SettingsFile(f Facts, s core.Settings) []byte {
	var b bytes.Buffer
	b.WriteString("# Settings of the arm32on64 runtime for this app, read when it starts.\n")
	b.WriteString("# The system property debug.arm32on64.<package>.<key> overrides a line here.\n")
	fmt.Fprintf(&b, "# app: %s\n", oneLine(f.App))
	fmt.Fprintf(&b, "# packer: %s\n", oneLine(f.Packer))
	fmt.Fprintf(&b, "# runtime: %s\n", oneLine(f.Runtime))
	for _, k := range core.SettingKeys {
		info, _ := core.Setting(k)
		if v := s[k]; v != "" && !info.Packing {
			fmt.Fprintf(&b, "%s=%s\n", k, oneLine(v))
		}
	}
	return b.Bytes()
}

// oneLine keeps text on one line: control characters become spaces.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// ParseSettingsFile reads a settings file back: its facts and its settings. It reads the
// file as the runtime does: # starts a comment, a line without = is ignored.
func ParseSettingsFile(data []byte) (Facts, core.Settings) {
	var f Facts
	s := core.Settings{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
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
			}
			continue
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) == "" {
			continue
		}
		s[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return f, s
}
