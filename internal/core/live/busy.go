package live

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
)

// busyFile is the file of this user's that says what is being restored. It is empty: each restore locks a byte of its own
// in it, and the system frees the byte when the process ends, however that comes. It is in the user's own cache folder,
// where no other user of the computer can make it first, hold it or take it away. A variable, so that a test has its own.
var busyFile = defaultBusyFile

// defaultBusyFile is busyFile's place outside tests.
func defaultBusyFile() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		// No home folder: no place that is this user's alone.
		return "", err
	}
	return filepath.Join(dir, "arm32on64", "restore.lock"), nil
}

// openBusy opens that file, and makes it and its folder, for this user alone, if there is none.
func openBusy(path string) (*os.File, error) {
	// The folder is this user's: what is in it nobody else can change.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if !errors.Is(err, fs.ErrNotExist) {
		return f, err
	}
	// Made by one process only; another one that was quicker made the same file.
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return os.OpenFile(path, os.O_RDWR, 0)
	}
	return f, err
}

// claim makes this process the only one that puts data into an app on a device. Two at once would lay their files in the
// same place there, and each would take the other's for its own. free ends it.
func claim(serial, pkg string) (free func(), err error) {
	path, err := busyFile()
	if err != nil {
		// No place to say it: a restore does not fail for that.
		return func() {}, nil
	}
	f, err := openBusy(path)
	if err != nil {
		// The same.
		return func() {}, nil
	}
	h := fnv.New64a()
	fmt.Fprintf(h, "%s\n%s", serial, pkg)
	// Within what every system takes for a file's size.
	if taken := lockByte(f, int64(h.Sum64()>>2)); taken {
		f.Close()
		return nil, fmt.Errorf("another arm32on64 is putting data into %s on %s: wait until it is done, then run this again", pkg, serial)
	}
	return func() { f.Close() }, nil
}
