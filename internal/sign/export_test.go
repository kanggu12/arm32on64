package sign

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// failing is an export file that fails at one step: write, sync or close.
type failing struct {
	*os.File
	at string // the step that fails
}

func (f failing) Write(b []byte) (int, error) {
	if f.at == "write" {
		// Half the bytes, as a full disk leaves them.
		n, _ := f.File.Write(b[:len(b)/2])
		return n, errors.New("no space left on device")
	}
	return f.File.Write(b)
}

func (f failing) Sync() error {
	if f.at == "sync" {
		return errors.New("input/output error")
	}
	return f.File.Sync()
}

func (f failing) Close() error {
	err := f.File.Close()
	if f.at == "close" {
		return errors.New("input/output error")
	}
	return err
}

// TestExportLeavesNothingWhenItFails removes a half-written export, whatever step failed:
// a cut file would pass for a kept key, and the next export would refuse its name.
func TestExportLeavesNothingWhenItFails(t *testing.T) {
	k := testKey(t)
	for _, at := range []string{"write", "sync", "close"} {
		t.Run(at, func(t *testing.T) {
			old := createExport
			defer func() { createExport = old }()
			createExport = func(path string) (exportWriter, error) {
				f, err := old(path)
				if err != nil {
					return nil, err
				}
				return failing{f.(*os.File), at}, nil
			}
			p := filepath.Join(t.TempDir(), "key.export")
			if err := k.Export(p, "correct horse battery"); err == nil {
				t.Fatal("the export reports no failure")
			}
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("the export stays: %v", err)
			}
		})
	}
}
