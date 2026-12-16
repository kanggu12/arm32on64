package live

import (
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
)

// busyFile is the one file of arm32on64's in the temporary folder that says what is being restored. It is empty: each
// restore locks a byte of its own in it, and the system frees the byte when the process ends, however that comes. A
// variable, so that a test has its own.
var busyFile = func() string { return filepath.Join(os.TempDir(), "arm32on64.lock") }

// claim makes this process the only one that puts data into an app on a device. Two at once would lay their files in the
// same place there, and each would take the other's for its own. free ends it.
func claim(serial, pkg string) (free func(), err error) {
	// For every user of this computer: all of them may have the phone.
	f, err := os.OpenFile(busyFile(), os.O_RDWR|os.O_CREATE, 0o666)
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
