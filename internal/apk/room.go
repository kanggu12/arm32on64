package apk

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
)

// NoRoom puts a full disk in words: the folder that is full, and what helps. Other errors
// pass through. The error that is found this way names an unfinished file in a work
// folder, which says nothing to the person whose disk is full.
func NoRoom(err error, dir, help string) error {
	// ENOSPC is the disk, EDQUOT this user's share of it.
	full := errors.Is(err, syscall.ENOSPC) || errors.Is(err, errQuota)
	// Windows has its own numbers: ERROR_DISK_FULL and ERROR_HANDLE_DISK_FULL.
	var no syscall.Errno
	if runtime.GOOS == "windows" && errors.As(err, &no) {
		full = full || no == 112 || no == 39
	}
	if !full {
		return err
	}
	return fmt.Errorf("no space is left in %s: %s", dir, help)
}

// TempRoom is NoRoom for the temporary folder, where bundles are unpacked and apps are
// packed for an install.
func TempRoom(err error) error {
	name := "TMPDIR"
	if runtime.GOOS == "windows" {
		name = "TMP"
	}
	return NoRoom(err, os.TempDir(), "free some, or set "+name+" to a folder on a disk with room")
}
