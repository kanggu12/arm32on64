package backup

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kanggu12/arm32on64/internal/core"
)

// day is when the made-up files were last changed.
var day = time.Date(2015, 6, 1, 12, 30, 15, 250_000_000, time.UTC)

// write makes a backup with fill, and returns its file.
func write(t *testing.T, saved core.Saved, fill func(w *Writer) error) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "app.backup.zip")
	w, err := Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Discard()
	if err := fill(w); err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(saved); err != nil {
		t.Fatal(err)
	}
	return file
}

// names lists the entries of a zip.
func names(z *zip.Reader) (out []string) {
	for _, f := range z.File {
		out = append(out, f.Name)
	}
	return out
}

// TestABackupHoldsWhatWentIn holds a backup from its making to what goes to a phone: the app's data in the zip that the
// app takes, each file with its bytes, time and mode, and the folders of the shared storage as files on this computer.
func TestABackupHoldsWhatWentIn(t *testing.T) {
	saved := core.Saved{Package: "com.example.game", Label: "Game", VersionName: "1.2", VersionCode: 12, Created: day.Truncate(time.Second),
		MadeWith: "0.3.0", App: true, Settings: core.Settings{core.KeyFrameRate: "60"}, Folders: []string{"com.example.game"}, Missing: []string{"one thing"}}
	long := strings.Repeat("a save of some length\n", 5000)
	file := write(t, saved, func(w *Writer) error {
		return errors.Join(
			w.App(AppDir, "base.apk", day, strings.NewReader("the app")),
			w.App(OBBDir, "main.12.com.example.game.obb", day, strings.NewReader("more of it")),
			w.Data("f", "save/slot 1", day, false, strings.NewReader(long)),
			w.Data("f", "tool", day, true, strings.NewReader("#!")),
			w.Data("sp", "prefs.xml", day, false, strings.NewReader("<map/>")),
			w.Data("db", "", day, false, nil),
			// What belongs to the phone, or to arm32on64 itself.
			w.Data("r", "cache/picture", day, false, strings.NewReader("x")),
			w.Data("r", "lib", day, false, nil),
			w.Data("sp", "arm32on64.xml", day, false, strings.NewReader("x")),
			w.Data("f", "arm32on64", day, false, nil),
			// The folder it is in was there already, and an area has a folder named as another one's cache.
			w.Data("f", "cache/kept", day, false, strings.NewReader("kept")),
			w.Storage("com.example.game/score", day, strings.NewReader("1000")),
			w.Storage("com.example.game/empty", day, nil),
		)
	})
	b, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	// The data for inside the app, and the files of its folder apart.
	want := saved
	want.Files, want.Bytes = 4, int64(len(long)+len("#!")+len("<map/>")+len("kept"))
	want.FolderFiles, want.FolderBytes = 1, int64(len("1000"))
	if b.Package != want.Package || b.Files != want.Files || b.Bytes != want.Bytes || b.FolderFiles != want.FolderFiles || b.FolderBytes != want.FolderBytes ||
		!b.Created.Equal(want.Created) || b.Settings[core.KeyFrameRate] != "60" || !slices.Equal(b.Folders, want.Folders) || !slices.Equal(b.Missing, want.Missing) {
		t.Errorf("it says %+v, want %+v", b.Saved, want)
	}
	if !b.HasData() {
		t.Error("it has no data")
	}
	var out bytes.Buffer
	if err := b.WriteData(&out); err != nil {
		t.Fatal(err)
	}
	files, size, sent := b.DataSize()
	if files != want.Files || size != want.Bytes || sent >= size || int64(out.Len()) < sent {
		t.Errorf("%d files, %d bytes, %d on their way of %d", files, size, sent, out.Len())
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(z), []string{"f/save/slot 1", "f/tool", "sp/prefs.xml", "db/", "f/cache/kept", "end"}; !slices.Equal(got, want) {
		t.Errorf("the app gets %q, want %q", got, want)
	}
	for _, f := range z.File[:3] {
		changed, program, ok := readAttributes(f.Extra)
		if !ok || !changed.Equal(day) || program != (f.Name == "f/tool") {
			t.Errorf("%s: changed %v, program %t, %t", f.Name, changed, program, ok)
		}
	}
	if data, err := readAll(z.File[0]); err != nil || string(data) != long {
		t.Errorf("the save came as %d bytes, %v", len(data), err)
	}
	dir := t.TempDir()
	var told int64
	if here, err := b.ExtractStorage(dir, func(string) bool { return false }, func(n int64) { told = n }); err != nil || len(here) != 0 {
		t.Fatal(here, err)
	}
	score := filepath.Join(dir, "com.example.game", "score")
	data, err := os.ReadFile(score)
	st, serr := os.Stat(score)
	if err != nil || serr != nil || string(data) != "1000" || told != 4 || !st.ModTime().Equal(day) {
		t.Errorf("the score is %q (%v), %d bytes told", data, err, told)
	}
	if st, err := os.Stat(filepath.Join(dir, "com.example.game", "empty")); err != nil || !st.IsDir() {
		t.Errorf("the empty folder: %v", err)
	}
}

// TestOnlyAWholeBackupHasItsName holds that a backup that did not come to its end leaves nothing, and that one is private
// to the person.
func TestOnlyAWholeBackupHasItsName(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.backup.zip")
	w, err := Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Data("f", "a", day, false, strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("it has its name before it is whole")
	}
	w.Discard()
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	// Again without any harm, also after the end.
	w.Discard()
	if _, err := Create(filepath.Join(dir, "none", "app.backup.zip")); err == nil || !strings.Contains(err.Error(), "there is no folder") {
		t.Errorf("into no folder: %v", err)
	}
}

// TestOneNameOnce holds that a name that would be read as one of two is refused.
func TestOneNameOnce(t *testing.T) {
	w, err := Create(filepath.Join(t.TempDir(), "a.backup.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Discard()
	w.Data("f", "a", day, false, strings.NewReader("1"))
	if err := w.Data("f", "a", day, false, strings.NewReader("2")); err == nil {
		t.Error("the same file went in twice")
	}
	if err := errors.Join(w.Data("f", "b", day, false, nil), w.Data("f", "b/", day, false, nil)); err != nil {
		t.Errorf("a folder twice: %v", err)
	}
}

// rawZip writes a zip with these names, and the content given for MetaName.
func rawZip(t *testing.T, about string, entries ...string) string {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for _, name := range entries {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if name == MetaName {
			io.WriteString(w, about)
		}
	}
	z.Close()
	file := filepath.Join(t.TempDir(), "made.zip")
	if err := os.WriteFile(file, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// TestAForeignFileIsRefused holds files that anybody may have made: what is no backup, one of a newer version, and names
// that lead out of the folder they are written to.
func TestAForeignFileIsRefused(t *testing.T) {
	good := `{"format":1,"package":"a.b"}`
	for name, c := range map[string]struct {
		file, want string
	}{
		"another zip":  {rawZip(t, "", "classes.dex"), "it is not a backup of arm32on64"},
		"newer":        {rawZip(t, `{"format":2,"made_with":"9.1.0"}`, MetaName), "it was made by arm32on64 9.1.0, which is newer than this one"},
		"no json":      {rawZip(t, `{`, MetaName), "cannot be read"},
		"up and out":   {rawZip(t, good, MetaName, "storage/../../x"), "which no backup has"},
		"from the top": {rawZip(t, good, MetaName, "/etc/x"), "which no backup has"},
		"twice":        {rawZip(t, good, MetaName, "data/f/a", "data/f/a"), "it has data/f/a twice"},
	} {
		b, err := Open(c.file)
		if err == nil {
			b.Close()
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	cut := rawZip(t, good, MetaName, "data/f/a")
	if err := os.Truncate(cut, 90); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(cut); err == nil || !strings.Contains(err.Error(), "did not arrive whole") {
		t.Errorf("cut off: %v", err)
	}
	if _, err := Open(filepath.Join(t.TempDir(), "none")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("none: %v", err)
	}
}

// TestLocal holds which names stay in their folder.
func TestLocal(t *testing.T) {
	for name, want := range map[string]bool{"": true, "a": true, "a/": true, "a/b c": true, `a\b`: true, "..a": true, "...": true,
		"/a": false, "..": false, "../a": false, "a/../b": false, "a//b": false, ".": false, "./a": false, "a/..": false, "a\x00b": false} {
		if Local(name) != want {
			t.Errorf("Local(%q) is %t", name, !want)
		}
	}
}

// appZip is the data a packed app gives, whole or without its last entry.
func appZip(t *testing.T, whole bool, unread string, entries map[string]string) string {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, data := range entries {
		w, _ := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Extra: attributes(day, strings.HasSuffix(name, "tool"))})
		io.WriteString(w, data)
	}
	if whole {
		w, _ := z.Create(endName)
		io.WriteString(w, unread)
	}
	z.Close()
	file := filepath.Join(t.TempDir(), "given.zip")
	if err := os.WriteFile(file, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// TestDataFromAPackedApp holds the data that a packed app hands out: whole only with the entry that ends it, which names
// what it could not read.
func TestDataFromAPackedApp(t *testing.T) {
	entries := map[string]string{"f/save": "saved", "f/tool": "#!", "db/": "", "ef/level": "3"}
	var unread []string
	file := write(t, core.Saved{Package: "a.b"}, func(w *Writer) (err error) {
		unread, err = w.FromApp(appZip(t, true, "f/locked\n", entries), func(int64) {})
		return err
	})
	if !slices.Equal(unread, []string{"f/locked"}) {
		t.Errorf("unread: %q", unread)
	}
	b, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Files != 3 || b.Bytes != 8 {
		t.Errorf("%d files, %d bytes", b.Files, b.Bytes)
	}
	for _, e := range b.entries(dataDir) {
		if changed, program, ok := readAttributes(e.Extra); !ok || !changed.Equal(day) || program != (e.name == "f/tool") {
			t.Errorf("%s: %v %t %t", e.name, changed, program, ok)
		}
	}
	w, err := Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Discard()
	if _, err := w.FromApp(appZip(t, false, "", entries), func(int64) {}); !errors.Is(err, errCut) {
		t.Errorf("cut off: %v", err)
	}
	if _, err := w.FromApp(appZip(t, true, "", map[string]string{"f/../../x": ""}), func(int64) {}); err == nil {
		t.Error("a name that leads out went in")
	}
	if _, err := w.FromApp(appZip(t, true, "", map[string]string{"other/x": ""}), func(int64) {}); err == nil {
		t.Error("an area that there is not went in")
	}
}

// TestNamesWindowsGivesNoFile extracts a backup's folders whose files have names that Windows gives no file, as the shared
// storage of Android 9 and 10 takes them: they lie here under stand-ins that no name beside them has, and the renames give
// the copy on the device the names it had, its folders' too. On another system the same holds for Windows' rules.
func TestNamesWindowsGivesNoFile(t *testing.T) {
	if !windowsNames {
		windowsNames = true
		t.Cleanup(func() { windowsNames = false })
	}
	files := map[string]string{"game/save 12:30.dat": "a", "game/what?.txt": "b", "game/odd?/x": "c", "game/odd?/deep:er/y": "d", "game/CON.txt": "e",
		"game/notes.": "f", "game/plain.txt": "g", "game/arm32on64-0": "h", "odd?/z": "i", "game/a|b<c>\"*": "j"}
	file := write(t, core.Saved{Package: "com.example.game", Folders: []string{"game", "odd?"}}, func(w *Writer) error {
		for _, name := range slices.Sorted(maps.Keys(files)) {
			if err := w.Storage(name, day, strings.NewReader(files[name])); err != nil {
				return err
			}
		}
		return nil
	})
	b, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	dir := t.TempDir()
	here, err := b.ExtractStorage(dir, func(string) bool { return false }, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"game", "odd?"} {
		// What is in the folder here, by the paths it has here.
		var got []string
		root := filepath.Join(dir, filepath.FromSlash(here.Local(folder)))
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(root, p)
				got = append(got, filepath.ToSlash(rel))
			}
			return err
		})
		// As the device renames them, one after another.
		for _, r := range here.Renames(folder) {
			for i, p := range got {
				if p == r[0] || strings.HasPrefix(p, r[0]+"/") {
					got[i] = r[1] + p[len(r[0]):]
				}
			}
		}
		var want []string
		for name := range files {
			if inside, ok := strings.CutPrefix(name, folder+"/"); ok {
				want = append(want, inside)
				if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(here.Local(name)))); err != nil || string(data) != files[name] {
					t.Errorf("%s: %q, %v", name, data, err)
				}
			}
		}
		slices.Sort(got)
		if slices.Sort(want); !slices.Equal(got, want) {
			t.Errorf("%s comes as %q, want %q", folder, got, want)
		}
	}
	// A name Windows takes keeps it, and a stand-in takes no name that is there.
	if here.Local("game/plain.txt") != "game/plain.txt" || here.Local("game/arm32on64-0") != "game/arm32on64-0" || here.Local("game/what?.txt") == "game/arm32on64-0" {
		t.Errorf("%v", here)
	}
}
