//go:build !windows

package live

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// lockByte locks the byte at an offset of a file until the file is closed, and reports whether another process has it.
func lockByte(f *os.File, at int64) (taken bool) {
	err := syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart, Start: at, Len: 1})
	// Any other failure is a disk that has no locks.
	return errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES)
}
