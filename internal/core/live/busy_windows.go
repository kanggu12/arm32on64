package live

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// lockByte locks the byte at an offset of a file until the file is closed, and reports whether another process has it.
func lockByte(f *os.File, at int64) (taken bool) {
	where := &windows.Overlapped{Offset: uint32(at), OffsetHigh: uint32(at >> 32)}
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, where)
	// Any other failure is a disk that has no locks.
	return errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
