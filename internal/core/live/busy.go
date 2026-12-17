package live

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
)

// busyFile is the one file of arm32on64's in the temporary folder that says what is being restored. It is empty: each
// restore locks a byte of its own in it, and the system frees the byte when the process ends, however that comes. A
// variable, so that a test has its own.
var busyFile = func() string { return filepath.Join(os.TempDir(), "arm32on64.lock") }

// openBusy opens that file, and makes it if there is none: for every user of this computer, as all of them may have the
// phone. Where they share the temporary folder, Linux lets nobody open another one's file there with leave to make it.
func openBusy(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if !errors.Is(err, fs.ErrNotExist) {
		return f, err
	}
	// Only a file made here is opened to all, never one that a link of that name leads to.
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
	if errors.Is(err, fs.ErrExist) {
		// Another one was quicker.
		return os.OpenFile(path, os.O_RDWR, 0)
	}
	if err == nil {
		// Whatever this user's new files are closed to. A system without such permissions has nothing to open.
		_ = f.Chmod(0o666)
	}
	return f, err
}

// claim makes this process the only one that puts data into an app on a device. Two at once would lay their files in the
// same place there, and each would take the other's for its own. free ends it.
func claim(serial, pkg string) (free func(), err error) {
	f, err := openBusy(busyFile())
	if err != nil {
		// No place to say it: a restore does not fail for that.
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
