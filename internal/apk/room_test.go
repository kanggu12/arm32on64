package apk

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"testing"
)

// TestNoRoom holds that a full disk is named by its folder, through every layer that
// wrapped the error, and that other errors stay as they are.
func TestNoRoom(t *testing.T) {
	full := fmt.Errorf("writing a.so: %w", &fs.PathError{Op: "write", Path: "/w/.work/00.apk", Err: syscall.ENOSPC})
	if got := NoRoom(full, "/w", "free some").Error(); got != "no space is left in /w: free some" {
		t.Errorf("full disk: %q", got)
	}
	other := errors.New("not a disk")
	if NoRoom(other, "/w", "free some") != other || NoRoom(nil, "/w", "free some") != nil {
		t.Error("an error that is not a full disk changed")
	}
}
