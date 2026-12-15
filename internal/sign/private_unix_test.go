//go:build !windows

package sign

import (
	"os"
	"path/filepath"
	"testing"
)

// private holds that a path is for this user alone: nobody else may read it, or look into it.
func private(t *testing.T, path string) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode&0o077 != 0 {
		t.Errorf("%s is %v: others can get at it", path, mode)
	}
}

// TestKeyIsTheUsersAlone keeps every file with the key from the computer's other users: the one it is kept in, the one a
// replaced key stays in, an export, and the key an import puts in place. Windows has no such modes: there the folder is
// in the user's own profile.
func TestKeyIsTheUsersAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf", "signing-key.pem")
	if _, _, err := LoadOrCreate(path); err != nil {
		t.Fatal(err)
	}
	private(t, filepath.Dir(path))
	private(t, path)
	export, _ := exported(t, dir, "other.export")
	private(t, export)
	// The key in place goes to a file beside it, and the imported one takes its name.
	_, old, err := Import(export, "correct horse battery", path)
	if err != nil || old == "" {
		t.Fatalf("kept as %q: %v", old, err)
	}
	private(t, old)
	private(t, path)
}
