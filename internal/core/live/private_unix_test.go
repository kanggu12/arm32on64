//go:build !windows

package live

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestReportIsTheUsersAlone keeps a report, which has an app's log in it, from the computer's other users: whoever wrote
// it decides who gets it.
func TestReportIsTheUsersAlone(t *testing.T) {
	reportRules(t)
	path := filepath.Join(t.TempDir(), "bug.zip")
	if _, err := New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", path); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode&0o077 != 0 {
		t.Errorf("the report is %v: others can read it", mode)
	}
}
