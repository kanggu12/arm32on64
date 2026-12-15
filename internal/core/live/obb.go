package live

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/stopio"
)

// An app's expansion files go to Android/obb/<package>/ in the shared storage. Android 11 and later keep that folder from the shell, so
// each goes through the app's bootstrap provider, beside the file that is there, and takes its place once it is whole: a
// copy that is stopped leaves the app's data as it was. Older Android takes a plain copy as well.

// obbPart is what follows an expansion file's name on the device while its bytes go there, as in the provider.
const obbPart = ".part"

// obbThere is what an installed app says of an expansion file before it is copied.
type obbThere struct {
	parts  bool   // the app takes a copy beside its file; one packed by 0.1 writes over that file
	size   int64  // the size and
	sha256 string // the hash of the file it has, "" when it does not know the hash
	err    error  // why the app takes no copy, nil when it does
}

// The two facts in what the content tool prints for a call: "Result: Bundle[{size=3, sha256=..., parts=true}]".
var (
	bundleSize = regexp.MustCompile(`\bsize=([0-9]+)`)
	bundleHash = regexp.MustCompile(`\bsha256=([0-9a-f]{64})\b`)
)

// obbCall calls the app's provider about an expansion file. The name goes as in a URI, which is plain ASCII, whatever
// the device's shell and this computer's make of other letters.
func obbCall(ctx context.Context, c *adb.Client, serial, pkg, method, name, extras string) (string, error) {
	return c.Content(ctx, serial, "call --uri content://"+pkg+bootstrap.AuthoritySuffix+" --method "+method+
		" --arg "+adb.Quote(url.PathEscape(name))+extras)
}

// askOBB asks the app what it has under an expansion file's name. The error is for a device that went away and for a
// stop by the person; an app that takes no copy has it in obbThere.
func askOBB(ctx context.Context, c *adb.Client, serial, pkg, name string) (obbThere, error) {
	out, err := obbCall(ctx, c, serial, pkg, "obb", name, "")
	if ctx.Err() != nil {
		return obbThere{}, ctx.Err()
	}
	if adb.Lost(err) {
		return obbThere{}, lostCopying(name)
	}
	if err != nil {
		return obbThere{err: err}, nil
	}
	// An app packed by 0.1 knows no such call, and takes the store's names alone.
	if !strings.Contains(out, "Result: Bundle") {
		if !apk.StoreOBB(name, pkg) {
			return obbThere{err: fmt.Errorf("it was packed by an arm32on64 that only copies files named main.<version>.%s.obb; "+
				"pack the original app again", pkg)}, nil
		}
		return obbThere{}, nil
	}
	there := obbThere{parts: true}
	// Both or nothing: a size alone says nothing about what is in the file.
	size, hash := bundleSize.FindStringSubmatch(out), bundleHash.FindStringSubmatch(out)
	if size != nil && hash != nil {
		there.size, _ = strconv.ParseInt(size[1], 10, 64)
		there.sha256 = hash[1]
	}
	return there, nil
}

// pushOBBs copies the app's expansion files to its folder and returns the names of the ones copied, and of the ones the
// app had already, as they were copied there before.
func (s *Service) pushOBBs(ctx context.Context, c *adb.Client, serial, pkg string, in *apk.Input, work string, progress func(core.Step)) (copied, kept []string, err error) {
	// The original input: expansion files are not part of the packed APKs.
	if len(in.OBBs) == 0 {
		return nil, nil, nil
	}
	// Asked of all of them first: what is there decides how much there is to do.
	there := make([]obbThere, len(in.OBBs))
	// The files that may be the same: the app has one of that name and size, and knows its hash.
	var same int64
	for i, o := range in.OBBs {
		if there[i], err = askOBB(ctx, c, serial, pkg, o.Name); err != nil {
			return nil, nil, err
		}
		if there[i].sha256 != "" && there[i].size == o.Size {
			same += o.Size
		}
	}
	// Read here and compared by hash: much faster than a copy, which an update would make every time.
	var left []int
	var done int64
	for i, o := range in.OBBs {
		if there[i].sha256 == "" || there[i].size != o.Size {
			left = append(left, i)
			continue
		}
		before := done
		hash, err := hashOBB(ctx, o, func(n int64) { stepBytes(progress, "Comparing expansion files", before+n, same) })
		if err != nil {
			return nil, kept, apk.Damaged(in.Path, err)
		}
		done += o.Size
		if hash != there[i].sha256 {
			left = append(left, i)
			continue
		}
		kept = append(kept, o.Name)
	}
	if len(left) == 0 {
		return nil, kept, nil
	}
	// Progress in bytes, not files: expansion files can be gigabytes each, and one of them
	// is often most of the wait.
	const name = "Copying expansion files"
	var total, sent int64
	for _, i := range left {
		total += in.OBBs[i].Size
	}
	stepBytes(progress, name, 0, total)
	for _, i := range left {
		o := in.OBBs[i]
		// Each file's bytes as they go, on top of the files before it.
		before := sent
		if err := pushOBB(ctx, c, serial, pkg, work, o, there[i], func(n int64) { stepBytes(progress, name, before+n, total) }); err != nil {
			return copied, kept, apk.Damaged(in.Path, err)
		}
		sent += o.Size
		stepBytes(progress, name, sent, total)
		copied = append(copied, o.Name)
	}
	return copied, kept, nil
}

// hashOBB is the SHA-256 of an expansion file, as hex. read is told how many of its bytes are done.
func hashOBB(ctx context.Context, o apk.OBB, read func(int64)) (string, error) {
	rc, err := o.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	h := sha256.New()
	if _, err := io.Copy(h, stopio.Reader(ctx, &counter{r: rc, report: read})); err != nil {
		return "", fmt.Errorf("reading %s: %w", o.Name, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// counter passes reads through and reports how many bytes have gone, about every MiB:
// often enough for a progress bar, rarely enough not to flood whoever listens.
type counter struct {
	r      io.Reader
	n      int64       // the bytes read so far
	told   int64       // n when it was last reported
	err    error       // what stopped the reading, when it was not the end
	report func(int64) // called with n
}

// Read reads from the file and reports the count once it has grown by a MiB, or at the end.
func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if err != nil && err != io.EOF {
		c.err = err
	}
	if c.n-c.told >= 1<<20 || (err == io.EOF && c.n != c.told) {
		c.told = c.n
		c.report(c.n)
	}
	return n, err
}

// pushOBB copies one expansion file, through the provider or, failing that, directly,
// and checks its size on the device when it can. work is a folder for a copy, where one
// is needed. sent is told how many of the file's bytes have gone, as they go.
func pushOBB(ctx context.Context, c *adb.Client, serial, pkg, work string, o apk.OBB, there obbThere, sent func(int64)) error {
	viaProvider := there.err
	if viaProvider == nil {
		var in *counter
		in, viaProvider = writeOBB(ctx, c, serial, pkg, o, there.parts, sent)
		// Stopped by the person: no other way of copying is tried.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A file that cannot be read stops here: no other way of copying it reads more.
		if in.err != nil {
			return fmt.Errorf("reading %s: %w", o.Name, in.err)
		}
		if viaProvider == nil {
			return nil
		}
		if adb.Lost(viaProvider) {
			return lostCopying(o.Name)
		}
	}
	// Android 10 and older: the shell may write the folder itself. Android 11 and later keep
	// it from the shell (a folder is made there, a file is refused), and only the app may.
	dir := c.Storage(ctx, serial) + "/Android/obb/" + pkg
	refused := func() error {
		// The app installed as it is: only a USB file transfer is left, which the phone allows.
		if errors.Is(viaProvider, adb.ErrNoProvider) {
			return fmt.Errorf("copying %s: on Android 11 and later only the app may write %s, and arm32on64 has no way into an app installed as it is: copy the file there over USB file transfer", o.Name, dir)
		}
		return fmt.Errorf("copying %s: the app did not take it (%v), and on Android 11 and later only the app may write %s", o.Name, viaProvider, dir)
	}
	if _, err := c.Shell(ctx, serial, "mkdir -p "+dir); err != nil {
		if adb.Lost(err) {
			return lostCopying(o.Name)
		}
		return refused()
	}
	// adb push takes a file, and checks the size itself. One inside a bundle is unpacked
	// for it, and the copy goes at once.
	local := o.Path
	if local == "" {
		local = filepath.Join(work, o.Name)
		defer os.Remove(local)
		if err := unpack(o, local); err != nil {
			return apk.TempRoom(err)
		}
	}
	// Beside the file that is there, as the provider does it.
	remote := dir + "/" + o.Name
	if err := c.Push(ctx, serial, local, remote+obbPart); err != nil {
		// The folder made, the file refused: Android 11 and later.
		if strings.Contains(err.Error(), "Permission denied") {
			return refused()
		}
		return fmt.Errorf("copying %s: %w", o.Name, err)
	}
	if _, err := c.Shell(ctx, serial, "mv -f "+adb.Quote(remote+obbPart)+" "+adb.Quote(remote)); err != nil {
		return fmt.Errorf("copying %s: %w", o.Name, err)
	}
	return nil
}

// writeOBB feeds an expansion file to the app's provider, beside the file that is there when the app takes parts, and
// has it put in place. The counter says how far the file was read, and what stopped that.
func writeOBB(ctx context.Context, c *adb.Client, serial, pkg string, o apk.OBB, parts bool, sent func(int64)) (*counter, error) {
	in := &counter{report: sent}
	// Read straight from the bundle when it is in one: expansion files can be gigabytes,
	// and a copy on this computer would need as much room again.
	rc, err := o.Open()
	if err != nil {
		in.err = err
		return in, err
	}
	defer rc.Close()
	// The hash is taken on the way: the app keeps it, and the next install compares.
	h := sha256.New()
	in.r = io.TeeReader(rc, h)
	uri := "content://" + pkg + bootstrap.AuthoritySuffix + "/obb"
	name := o.Name
	if parts {
		name += obbPart
	}
	// The file goes in on stdin: exec-in passes the bytes as they are, counted on the way.
	out, err := c.ExecIn(ctx, serial, adb.ContentCommand("write --uri "+adb.Quote(uri+"/"+url.PathEscape(name))), in)
	if err != nil {
		return in, err
	}
	// exec-in reports no exit status, and may return before the device has written the last bytes: the copy counts when
	// the app says that the file is whole, within a few seconds.
	for try := 0; ; try++ {
		if parts {
			// The app checks the size, puts the copy in its place and keeps the hash.
			_, err = obbCall(ctx, c, serial, pkg, "obb-done", o.Name, fmt.Sprintf(" --extra size:l:%d --extra sha256:s:%x", o.Size, h.Sum(nil)))
		} else {
			// An app packed by 0.1 lists the file under its name, whole or not.
			var files map[string]int64
			if files, err = providerFiles(ctx, c, serial, uri); err == nil && files[o.Name] != o.Size {
				err = fmt.Errorf("it did not list the file: %s", strings.TrimSpace(out))
			}
		}
		// Neither a device that went away nor an app without a provider changes by waiting.
		if err == nil || try == 20 || adb.Lost(err) || errors.Is(err, adb.ErrNoProvider) {
			return in, err
		}
		select {
		case <-ctx.Done():
			return in, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// lostCopying says the device went away during an expansion file's copy. The app is
// installed by then: installing it again keeps its data, and copies what is missing.
func lostCopying(name string) error {
	return fmt.Errorf("the connection to the device was lost while copying %s: connect it again, then install again", name)
}

// unpack writes an expansion file from a bundle to a local file.
func unpack(o apk.OBB, path string) error {
	rc, err := o.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.ReadFrom(rc); err != nil {
		f.Close()
		return fmt.Errorf("unpacking %s: %w", o.Name, err)
	}
	return f.Close()
}
