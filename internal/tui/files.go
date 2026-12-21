package tui

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kanggu12/arm32on64/internal/core"
)

// fileEntry is one name in a folder, as the file browser lists it.
type fileEntry struct {
	name string    // the name in its folder
	dir  bool      // a folder, which the browser opens
	size int64     // bytes, for files
	mod  time.Time // last change, for files
}

// fileSystem is what the browser reads folders through: the computer's own,
// or a made-up one in tests.
type fileSystem interface {
	// readDir lists a folder.
	readDir(dir string) ([]fileEntry, error)
	// home is the person's home folder, which "~" stands for.
	home() string
	// start is the folder the browser opens in.
	start() string
	// stat describes one path: a typed one, to tell a folder from a file.
	stat(path string) (fileEntry, error)
	// paths is how this file system writes its paths.
	paths() pathRules
	// readControls reads a controller's mapping from a file, and writeControls writes one: through a file of its own
	// beside it, renamed over it.
	readControls(path string) (core.Controls, error)
	writeControls(path string, c core.Controls) error
}

// pathRules is how a file system writes its paths. The computer's own folders
// follow its rules, a backslash and a drive letter on Windows; the made-up
// folders the tests browse are written with forward slashes on every
// computer, so a test reads the same wherever it runs.
type pathRules struct {
	sep   string                      // what parts two names
	join  func(elem ...string) string // names joined into one clean path
	dir   func(string) string         // the folder a path is in
	base  func(string) string         // a path's last name
	clean func(string) string         // a path without doubled or dotted names
	isAbs func(string) bool           // whether a path starts at the top, not in the open folder
}

// whole reports whether a path says where it starts: at the top, or at the
// home folder.
func (r pathRules) whole(path string) bool {
	return r.isAbs(path) || path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`)
}

// bare is a typed path without the spaces and the quotes around it: Windows'
// "Copy as path" puts quotes, and so do many terminals around a file dropped
// on them.
func bare(path string) string {
	path = strings.TrimSpace(path)
	if n := len(path); n > 1 && (path[0] == '"' || path[0] == '\'') && path[n-1] == path[0] {
		// A quote in a name, as a shell is told of it.
		return strings.ReplaceAll(path[1:n-1], `'\''`, "'")
	}
	return path
}

// pasted is a path as it comes from elsewhere made plain: its quotes off, a
// file: link turned into its path, and the backslashes some terminals put
// before a dropped file's spaces taken out where a backslash parts no names.
func (r pathRules) pasted(path string) string {
	plain := bare(path)
	if strings.HasPrefix(plain, "file://") {
		if u, err := url.Parse(plain); err == nil && u.Path != "" {
			p := u.Path
			// A link to a drive has a slash before it: /C:/Users.
			if len(p) > 2 && p[0] == '/' && p[2] == ':' && r.sep == `\` {
				p = p[1:]
			}
			return r.clean(p)
		}
	}
	if plain == strings.TrimSpace(path) && r.sep == "/" {
		plain = escaped.ReplaceAllString(plain, "$1")
	}
	return plain
}

// escaped is a character with a backslash before it.
var escaped = regexp.MustCompile(`\\(.)`)

// osPaths are the computer's own path rules.
var osPaths = pathRules{sep: string(filepath.Separator), join: filepath.Join, dir: filepath.Dir,
	base: filepath.Base, clean: filepath.Clean, isAbs: filepath.IsAbs}

// osFS reads the computer's own folders.
type osFS struct{}

// paths are the computer's own rules.
func (osFS) paths() pathRules { return osPaths }

// readDir lists a folder, with each file's size and time.
func (osFS) readDir(dir string) ([]fileEntry, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]fileEntry, 0, len(des))
	for _, de := range des {
		e := fileEntry{name: de.Name(), dir: de.IsDir()}
		// A link to a folder opens as a folder.
		if de.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, de.Name())); err == nil {
				e.dir = st.IsDir()
			}
		}
		if info, err := de.Info(); err == nil && !e.dir {
			e.size, e.mod = info.Size(), info.ModTime()
		}
		out = append(out, e)
	}
	return out, nil
}

// stat describes one path, following a link.
func (osFS) stat(path string) (fileEntry, error) {
	st, err := os.Stat(path)
	if err != nil {
		return fileEntry{}, err
	}
	return fileEntry{name: st.Name(), dir: st.IsDir(), size: st.Size(), mod: st.ModTime()}, nil
}

// readControls reads a mapping file, as the command line's --import does. A name typed here is a file's: "-", which is
// standard input on the command line, is a file of that name in the current folder.
func (osFS) readControls(path string) (core.Controls, error) {
	return core.ReadControlsFile(fileNamed(path), nil)
}

// writeControls writes a mapping file, as the command line's --export does, "-" too a file's name.
func (osFS) writeControls(path string, c core.Controls) error {
	return core.WriteControlsFile(fileNamed(path), c, nil)
}

// fileNamed is a path the core's mapping files read as a file's, "-" among them.
func fileNamed(path string) string {
	if path == "-" {
		return "." + string(filepath.Separator) + path
	}
	return path
}

// home is the home folder, or "" where there is none.
func (osFS) home() string {
	h, _ := os.UserHomeDir()
	return h
}

// start is the folder the command ran in: where a person who typed the
// command most likely keeps the file.
func (f osFS) start() string {
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return f.home()
}

// appKinds are the app files the browser shows, by extension, and the word
// it shows for each.
var appKinds = map[string]string{".apk": "APK", ".apks": "APKS", ".xapk": "XAPK", ".apkm": "APKM"}

// appKind is the word for an app file or a backup, or "" for any other file.
func appKind(name string) string {
	if isBackup(name) {
		return "BACKUP"
	}
	return appKinds[strings.ToLower(filepath.Ext(name))]
}

// listing is a folder as the browser shows it: its folders, then its app
// files, each sorted by name, and how many other names were left out.
func listing(entries []fileEntry) (shown []fileEntry, hidden int) {
	var dirs, apps []fileEntry
	for _, e := range entries {
		switch {
		// Dot names are a system's or a program's own; a person seldom
		// keeps an app there.
		case strings.HasPrefix(e.name, "."):
			hidden++
		case e.dir:
			dirs = append(dirs, e)
		case appKind(e.name) != "":
			apps = append(apps, e)
		default:
			hidden++
		}
	}
	// Names sort as people read them, not by case.
	byName := func(es []fileEntry) {
		sort.Slice(es, func(i, j int) bool { return strings.ToLower(es[i].name) < strings.ToLower(es[j].name) })
	}
	byName(dirs)
	byName(apps)
	return append(dirs, apps...), hidden
}

// tilde writes a path under the home folder with "~" for it, shorter and
// the way people say it.
func (r pathRules) tilde(path, home string) string {
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+r.sep); ok {
		return "~" + r.sep + rest
	}
	return path
}

// tilde writes a path with "~" for the home folder, by the open file
// system's rules.
func (m model) tilde(path string) string { return m.fs.paths().tilde(path, m.fs.home()) }

// untilde expands a typed path that starts with "~", followed by either
// slash: people on Windows type both.
func (r pathRules) untilde(path, home string) string {
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return r.join(home, rest)
	}
	if rest, ok := strings.CutPrefix(path, `~\`); ok {
		return r.join(home, rest)
	}
	return path
}
