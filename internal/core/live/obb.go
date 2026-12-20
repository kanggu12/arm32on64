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
	"slices"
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
// copy that is stopped leaves the app's data as it was. Older Android takes a plain copy as well. Where the device has
// no room for both, the file that is there is removed first; where it has none even then, nothing is touched.

// obbPart is what follows an expansion file's name on the device while its bytes go there, as in the provider.
const obbPart = ".part"

// obbThere is what an installed app says of an expansion file before it is copied.
type obbThere struct {
	parts  bool   // the app takes a copy beside its file; one packed by 0.1 writes over that file
	size   int64  // the size of the file that is there, 0 without one, -1 when nobody may look
	sha256 string // its hash, "" when the app does not know it
	room   int64  // the bytes the device has room for, -1 when that is not known
	first  bool   // the file that is there is removed before the new one is copied
	err    error  // why the app takes no copy, nil when it does
}

// like reports whether the app may have that very file already: one of its size, with a hash to compare.
func (t obbThere) like(o apk.OBB) bool { return t.sha256 != "" && t.size == o.Size }

// The facts in what the content tool prints for a call: "Result: Bundle[{size=3, sha256=..., room=9, parts=true}]".
var (
	bundleSize = regexp.MustCompile(`\bsize=([0-9]+)`)
	bundleHash = regexp.MustCompile(`\bsha256=([0-9a-f]{64})\b`)
	bundleRoom = regexp.MustCompile(`\broom=([0-9]+)`)
)

// obbCall calls the app's provider about an expansion file. The name goes as in a URI, which is plain ASCII, whatever
// the device's shell and this computer's make of other letters.
func obbCall(ctx context.Context, c *adb.Client, serial, pkg, method, name, extras string) (string, error) {
	return c.Content(ctx, serial, "call --uri content://"+pkg+bootstrap.AuthoritySuffix+" --method "+method+
		" --arg "+adb.Quote(url.PathEscape(name))+extras)
}

// obbFile is the content tool's address of an expansion file of the app, quoted for the device's shell.
func obbFile(pkg, name string) string {
	return adb.Quote("content://" + pkg + bootstrap.AuthoritySuffix + "/obb/" + url.PathEscape(name))
}

// askOBB asks the app what it has under an expansion file's name, and the shell for what the app does not say. The
// error is for a device that went away and for a stop by the person; an app that takes no copy has it in obbThere.
func askOBB(ctx context.Context, c *adb.Client, serial, pkg, name string) (obbThere, error) {
	out, err := obbCall(ctx, c, serial, pkg, "obb", name, "")
	if ctx.Err() != nil {
		return obbThere{}, ctx.Err()
	}
	if adb.Lost(err) {
		return obbThere{}, lostCopying(name)
	}
	if err != nil {
		there := lookOBB(ctx, c, serial, pkg, name)
		there.err = err
		return there, ctx.Err()
	}
	// An app packed by 0.1 knows no such call, and takes the store's names alone.
	if !strings.Contains(out, "Result: Bundle") {
		there := lookOBB(ctx, c, serial, pkg, name)
		// It lists its files, which Android 11 and later keep from the shell.
		if files, err := providerFiles(ctx, c, serial, "content://"+pkg+bootstrap.AuthoritySuffix+"/obb"); err == nil {
			there.size = files[name]
		}
		if !apk.StoreOBB(name, pkg) {
			there.err = fmt.Errorf("it was packed by an arm32on64 that only copies files named main.<version>.%s.obb; "+
				"pack the original app again", pkg)
		}
		return there, ctx.Err()
	}
	there := obbThere{parts: true, room: -1}
	if size := bundleSize.FindStringSubmatch(out); size != nil {
		there.size, _ = strconv.ParseInt(size[1], 10, 64)
	}
	if hash := bundleHash.FindStringSubmatch(out); hash != nil {
		there.sha256 = hash[1]
	}
	if room := bundleRoom.FindStringSubmatch(out); room != nil {
		there.room, _ = strconv.ParseInt(room[1], 10, 64)
	}
	return there, nil
}

// lookOBB asks the device's shell for the size of an expansion file and the room there is. A copy that was cut off goes
// first, which nothing would finish.
func lookOBB(ctx context.Context, c *adb.Client, serial, pkg, name string) obbThere {
	storage := c.Storage(ctx, serial)
	file := storage + "/Android/obb/" + pkg + "/" + name
	// One line for the file, its size or why there is none, then df's two.
	out, _ := c.Shell(ctx, serial, "rm -f "+adb.Quote(file+obbPart)+"; stat -c %s "+adb.Quote(file)+" 2>&1; df -k "+storage)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	there := obbThere{size: -1, room: -1}
	if n, err := strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64); err == nil {
		there.size = n
	} else if strings.Contains(lines[0], "No such file") {
		there.size = 0
	}
	// "/dev/fuse 6082144 639048 5300884 11% /storage/emulated": what is free is the third from the end.
	if df := strings.Fields(lines[len(lines)-1]); len(df) >= 6 {
		if kb, err := strconv.ParseInt(df[len(df)-3], 10, 64); err == nil {
			there.room = kb << 10
		}
	}
	return there
}

// askOBBs asks about all of an app's expansion files.
func askOBBs(ctx context.Context, c *adb.Client, serial, pkg string, obbs []apk.OBB) ([]obbThere, error) {
	there := make([]obbThere, len(obbs))
	for i, o := range obbs {
		var err error
		if there[i], err = askOBB(ctx, c, serial, pkg, o.Name); err != nil {
			return nil, err
		}
	}
	return there, nil
}

// fitOBBs finds how the files left to copy fit on the device, one after another: each beside the one it replaces, or
// once that one is removed. The error says how much room is missing when there is none either way. Where nobody can
// tell, each is copied beside the one that is there.
func fitOBBs(obbs []apk.OBB, there []obbThere, left []int) error {
	// The last one asked: the copies that were cut off are gone by then.
	free, lack := there[len(there)-1].room, int64(0)
	if free < 0 || slices.ContainsFunc(there, func(t obbThere) bool { return t.size < 0 }) {
		return nil
	}
	for _, i := range left {
		// A little more than its bytes, for what the file system notes down about them.
		need := obbs[i].Size + obbs[i].Size>>8
		there[i].first = free < need && there[i].size > 0
		lack = max(lack, need-there[i].size-free)
		free += there[i].size - need
	}
	if lack > 0 {
		return fmt.Errorf("the device has no room for the app's expansion files: free %d MB more, then install again", (lack+1<<20-1)>>20)
	}
	return nil
}

// roomForOBBs stops an install before it changes anything on the device when there is no room for the app's expansion
// files there. Where that cannot be told yet, the copy finds out.
func roomForOBBs(ctx context.Context, c *adb.Client, serial, pkg string, obbs []apk.OBB) error {
	if len(obbs) == 0 {
		return nil
	}
	there, err := askOBBs(ctx, c, serial, pkg, obbs)
	if err != nil {
		// A device that went away is the install's to tell.
		return ctx.Err()
	}
	var left []int
	for i, o := range obbs {
		if !there[i].like(o) {
			left = append(left, i)
		}
	}
	return fitOBBs(obbs, there, left)
}

// full reports whether a copy ended because the device has no room left, in the words of adb and of the provider.
func full(err error) bool {
	return err != nil && strings.Contains(err.Error(), "No space left on device")
}

// pushOBBs copies the app's expansion files to its folder and returns the names of the ones copied, and of the ones the
// app had already, as they were copied there before. updated says that the app was there before this install.
func (s *Service) pushOBBs(ctx context.Context, c *adb.Client, serial, pkg string, in *apk.Input, work string, updated bool, progress func(core.Step)) (copied, kept []string, err error) {
	// The original input: expansion files are not part of the packed APKs.
	if len(in.OBBs) == 0 {
		return nil, nil, nil
	}
	// Progress in bytes, not files: expansion files can be gigabytes each, and one of them
	// is often most of the wait.
	keeps := updated
	tell := func(name string, done, total int64) {
		if progress != nil {
			progress(core.Step{Name: name, Done: done, Total: total, Bytes: true, Keeps: keeps})
		}
	}
	// Asked of all of them first: what is there decides how much there is to do.
	there, err := askOBBs(ctx, c, serial, pkg, in.OBBs)
	if err != nil {
		return nil, nil, err
	}
	// The files that may be the same: the app has one of that name and size, and knows its hash.
	var same int64
	for i, o := range in.OBBs {
		if there[i].like(o) {
			same += o.Size
		}
	}
	// Read here and compared by hash: much faster than a copy, which an update would make every time.
	var left []int
	var done int64
	for i, o := range in.OBBs {
		if !there[i].like(o) {
			left = append(left, i)
			continue
		}
		before := done
		hash, err := hashOBB(ctx, o, func(n int64) { tell("Comparing expansion files", before+n, same) })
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
	// The app itself took some of the room since it was asked for.
	if err := fitOBBs(in.OBBs, there, left); err != nil {
		return nil, kept, err
	}
	const name = "Copying expansion files"
	var total, sent int64
	for _, i := range left {
		total += in.OBBs[i].Size
	}
	tell(name, 0, total)
	for _, i := range left {
		o := in.OBBs[i]
		// Each file's bytes as they go, on top of the files before it.
		before := sent
		push := func() error {
			// The old file goes before the new one is there. An app packed by 0.1 writes over it.
			over := !there[i].parts && there[i].err == nil
			if there[i].size != 0 && (there[i].first || over) {
				keeps = false
				tell(name, before, total)
			}
			return pushOBB(ctx, c, serial, pkg, work, o, there[i], func(n int64) { tell(name, before+n, total) })
		}
		err := push()
		// Less room than it said, or nobody could tell: the file that is there makes some.
		if full(err) && there[i].size > 0 && !there[i].first {
			there[i].first = true
			err = push()
		}
		if full(err) {
			err = fmt.Errorf("copying %s: the device has no room left: free some, then install again", o.Name)
		}
		if err != nil {
			return copied, kept, apk.Damaged(in.Path, err)
		}
		sent += o.Size
		// In its place: the app has the ones after it as they were.
		keeps = updated
		tell(name, sent, total)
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

// stallTime is how long a copy may take nothing of the file before it is begun again: now and then one through adb stands
// still, for half a minute or for good. A variable, so that a test need not wait that long.
var stallTime = 30 * time.Second

// stallTries is how often a copy is begun, with twice the patience each time: a device may only be slow.
const stallTries = 3

// errStalled is a copy that stood still.
var errStalled = errors.New("the copy stood still")

// errNoWrite is a device whose content tool cannot write a file to an app (before Android 9): the shell copies it there.
var errNoWrite = errors.New("the device's content tool cannot write")

// noWrite is what the content tool of Android 8 and older prints for a write, ending with status 0 all the same.
const noWrite = "Unsupported operation: write"

// counter passes reads through and reports how many bytes have gone, about every MiB:
// often enough for a progress bar, rarely enough not to flood whoever listens.
type counter struct {
	r      io.Reader
	n      int64       // the bytes read so far
	told   int64       // n when it was last reported
	err    error       // what stopped the reading, when it was not the end
	report func(int64) // called with n
	pulse
}

// Read reads from the file and reports the count once it has grown by a MiB, or at the end.
func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	c.moves.Add(1)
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
		in, viaProvider = writeOBB(ctx, c, serial, pkg, o, there, sent)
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
		if errors.Is(viaProvider, errStalled) {
			return fmt.Errorf("the copy of %s stands still: connect the device again, then install again", o.Name)
		}
		// Nor does another way make room.
		if full(viaProvider) {
			return viaProvider
		}
	}
	// Android 10 and older: the shell may write the folder itself. Android 11 and later keep
	// it from the shell (a folder is made there, a file is refused), and only the app may.
	// Before Android 9 the content tool cannot write, and this is the way.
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
	// Beside the file that is there, or once it is removed, as the provider does it.
	remote := dir + "/" + o.Name
	var err error
	if there.first {
		_, err = c.Shell(ctx, serial, "rm -f "+adb.Quote(remote))
	}
	if err == nil {
		err = c.Push(ctx, serial, local, remote+obbPart)
	}
	if err != nil {
		// The folder made, the file refused: Android 11 and later.
		if strings.Contains(err.Error(), "Permission denied") {
			return refused()
		}
		return fmt.Errorf("copying %s: %w", o.Name, err)
	}
	// An app that takes a copy beside its file, on a device whose content tool cannot write it there: the app checks the
	// shell's copy as it checks its own, puts it in place and keeps its hash, so that the next install finds the same
	// file there and copies nothing.
	if errors.Is(viaProvider, errNoWrite) && there.parts {
		err := placeOBB(ctx, c, serial, pkg, o)
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case adb.Lost(err):
			return lostCopying(o.Name)
		// The bytes on the device are not the file's: the copy is gone, and nothing else would put it right.
		case strings.Contains(err.Error(), "came with other bytes"):
			return fmt.Errorf("copying %s: %w", o.Name, err)
		}
		// The app did not take it: the shell puts it in place, as for an app without a provider, and the next install
		// copies it again.
	}
	if _, err := c.Shell(ctx, serial, "mv -f "+adb.Quote(remote+obbPart)+" "+adb.Quote(remote)); err != nil {
		return fmt.Errorf("copying %s: %w", o.Name, err)
	}
	return nil
}

// placeOBB has the app put a whole copy of an expansion file, which is beside its file under the copy's name, in its
// place, with the hash of the file on this computer for the app to check it by and keep.
func placeOBB(ctx context.Context, c *adb.Client, serial, pkg string, o apk.OBB) error {
	// Read once more here: the shell's copy took the file without a look at its bytes.
	hash, err := hashOBB(ctx, o, func(int64) {})
	if err != nil {
		return err
	}
	return untilWhole(ctx, func() error {
		_, err := obbCall(ctx, c, serial, pkg, "obb-done", o.Name, fmt.Sprintf(" --extra size:l:%d --extra sha256:s:%s", o.Size, hash))
		return err
	})
}

// untilWhole asks whether a copy is whole until the answer is yes, or one that waiting does not change, for about five
// seconds: a copy may end before the device has written its last bytes.
func untilWhole(ctx context.Context, ask func() error) error {
	for try := 0; ; try++ {
		err := ask()
		// Neither a device that went away or is full nor an app without a provider changes by waiting.
		if err == nil || try == 20 || adb.Lost(err) || full(err) || errors.Is(err, adb.ErrNoProvider) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// writeOBB feeds an expansion file to the app's provider, beside the file that is there when the app takes parts, and
// has it put in place. The counter says how far the file was read, and what stopped that.
func writeOBB(ctx context.Context, c *adb.Client, serial, pkg string, o apk.OBB, there obbThere, sent func(int64)) (*counter, error) {
	name := o.Name
	if there.parts {
		name += obbPart
	}
	// The hash is taken on the way: the app keeps it, and the next install compares.
	h := sha256.New()
	var out string
	// One copy from the file's start to its end.
	feed := func(try int) (*counter, error) {
		in := &counter{report: sent}
		// Read straight from the bundle when it is in one: expansion files can be gigabytes,
		// and a copy on this computer would need as much room again.
		rc, err := o.Open()
		if err != nil {
			in.err = err
			return in, err
		}
		defer rc.Close()
		// Only now that the new one can be read. An app packed by 0.1 empties its file as it writes over it.
		if there.first && there.parts && try == 0 {
			if _, err := c.Content(ctx, serial, "delete --uri "+obbFile(pkg, o.Name)); err != nil {
				return in, err
			}
		}
		h.Reset()
		in.r = io.TeeReader(rc, h)
		moving, done := in.watch(ctx, stallTime<<try)
		defer done()
		// The file goes in on stdin as it is, counted on the way.
		out, err = c.ExecIn(moving, serial, adb.ContentCommand("write --uri "+obbFile(pkg, name)), in)
		if err != nil && context.Cause(moving) == errStalled {
			err = errStalled
		}
		return in, err
	}
	in, err := feed(0)
	for try := 1; errors.Is(err, errStalled) && try < stallTries; try++ {
		in, err = feed(try)
	}
	if err != nil {
		return in, err
	}
	// Android 8 and older say so at once: asking the app for a file that never came would only take time.
	if strings.Contains(out, noWrite) {
		return in, errNoWrite
	}
	// The content tool ends with status 0 whatever came of it, and may do so before the app has written the last bytes:
	// the copy counts when the app says that the file is whole, within a few seconds.
	return in, untilWhole(ctx, func() error {
		if there.parts {
			// The app checks the size, puts the copy in its place and keeps the hash.
			_, err := obbCall(ctx, c, serial, pkg, "obb-done", o.Name, fmt.Sprintf(" --extra size:l:%d --extra sha256:s:%x", o.Size, h.Sum(nil)))
			return err
		}
		// An app packed by 0.1 lists the file under its name, whole or not.
		files, err := providerFiles(ctx, c, serial, "content://"+pkg+bootstrap.AuthoritySuffix+"/obb")
		if err == nil && files[o.Name] != o.Size {
			err = fmt.Errorf("it did not list the file: %s", strings.TrimSpace(out))
		}
		return err
	})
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
