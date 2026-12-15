package sign

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// exported writes a new key's export to dir and returns its path and the key.
func exported(t *testing.T, dir, name string) (string, *Key) {
	t.Helper()
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := k.Export(p, "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	return p, k
}

// fingerprint is the one of the key file at path.
func fingerprint(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	k, err := parsePEM(data)
	if err != nil {
		t.Fatal(err)
	}
	return k.Fingerprint()
}

// TestImportKeepsEveryKey imports one key after another: each key replaced stays in a file
// of its own, and the same key again adds none.
func TestImportKeepsEveryKey(t *testing.T) {
	// Import names the kept file where the key really is: macOS's temporary folder is behind a link.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "conf", "signing-key.pem")
	first, _, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	exp2, second := exported(t, dir, "second.export")
	exp3, third := exported(t, dir, "third.export")
	// Each says where the key it replaced is now, if it replaced one.
	for _, c := range [][2]string{{exp2, path + ".old"}, {exp2, ""}, {exp3, path + ".old-2"}, {exp3, ""}} {
		if _, old, err := Import(c[0], "correct horse battery", path); err != nil || old != c[1] {
			t.Fatalf("kept as %q, want %q: %v", old, c[1], err)
		}
	}
	if got := fingerprint(t, path); got != third.Fingerprint() {
		t.Errorf("the key in place is %s, not the last one imported", got)
	}
	if got := fingerprint(t, path+".old"); got != first.Fingerprint() {
		t.Errorf("the first key kept is %s", got)
	}
	if got := fingerprint(t, path+".old-2"); got != second.Fingerprint() {
		t.Errorf("the second key kept is %s", got)
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 3 {
		t.Errorf("in the folder: %v", files)
	}
}

// TestImportRefusedKeepsKey leaves the key in place when the new one cannot be written.
func TestImportRefusedKeepsKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "signing-key.pem")
	first, _, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	exp, _ := exported(t, t.TempDir(), "other.export")
	// A folder under the name the new key is written to first: refused for anyone.
	if err := os.MkdirAll(filepath.Join(path+".new", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Import(exp, "correct horse battery", path); err == nil || !strings.Contains(err.Error(), "cannot be written") {
		t.Errorf("%v", err)
	}
	if got := fingerprint(t, path); got != first.Fingerprint() {
		t.Errorf("the key in place is now %s", got)
	}
}

// TestKeyBehindLink says a key that links to a file that is not there is missing, instead
// of making another, and replaces the file behind a link that works, not the link.
func TestKeyBehindLink(t *testing.T) {
	dir := t.TempDir()
	drive, path := filepath.Join(dir, "drive"), filepath.Join(dir, "signing-key.pem")
	real := filepath.Join(drive, "key.pem")
	if err := os.Symlink(real, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("this user may not make links")
		}
		t.Fatal(err)
	}
	// Wine says it made one and makes none.
	if st, err := os.Lstat(path); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Skip("there are no links here")
	}
	exp, other := exported(t, dir, "other.export")
	for name, try := range map[string]func() error{
		"pack":   func() error { _, _, err := LoadOrCreate(path); return err },
		"show":   func() error { _, err := Exists(path); return err },
		"import": func() error { _, _, err := Import(exp, "correct horse battery", path); return err },
	} {
		if err := try(); err == nil || !strings.Contains(err.Error(), "is a link to "+real+", which is not there") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := LoadOrCreate(real); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Import(exp, "correct horse battery", path); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(path); err != nil || st.Mode()&os.ModeSymlink == 0 || fingerprint(t, real) != other.Fingerprint() {
		t.Errorf("the link is now %v, %v", st, err)
	}
}

// TestDamagedExport refuses an export whose numbers were changed, in words.
func TestDamagedExport(t *testing.T) {
	dir := t.TempDir()
	exp, _ := exported(t, dir, "key.export")
	data, err := os.ReadFile(exp)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(f *exportFile){
		"a short nonce":      func(f *exportFile) { f.Nonce = f.Nonce[:5] },
		"no nonce":           func(f *exportFile) { f.Nonce = nil },
		"years of hashing":   func(f *exportFile) { f.Iterations = 1 << 40 },
		"data cut off":       func(f *exportFile) { f.Data = f.Data[:3] },
		"a salt of one byte": func(f *exportFile) { f.Salt = f.Salt[:1] },
	} {
		var f exportFile
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		change(&f)
		bad, _ := json.Marshal(f)
		p := filepath.Join(dir, "bad.export")
		if err := os.WriteFile(p, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Import(p, "correct horse battery", filepath.Join(dir, "signing-key.pem")); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}
