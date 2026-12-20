package live

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/backup"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/shown"
)

// What copying the folders, and then putting the data in, is called while it goes on.
const foldersStep, restoreStep, placeStep = "Copying folders", "Putting the data in", "Putting it in place"

// Restore puts an app from a backup on a device, with its data.
func (s *Service) Restore(ctx context.Context, serial, file string, opts core.RestoreOptions, progress func(core.Step)) (core.RestoreResult, error) {
	settings, err := opts.Settings.Validate()
	if err != nil {
		return core.RestoreResult{}, err
	}
	opts.Settings = settings
	b, err := backup.Open(file)
	if err != nil {
		return core.RestoreResult{}, err
	}
	defer b.Close()
	if !b.App {
		// The data alone, for the app that is there.
		opts.NoApp = true
	}
	if b.App {
		// What is asked about is the app that the file names, and what is installed the one in it.
		if info, err := s.Inspect(ctx, file); err != nil {
			return core.RestoreResult{}, err
		} else if info.Package != b.Package {
			return core.RestoreResult{}, fmt.Errorf("%s says that it is a backup of %s, and the app in it is %s: it is not one that arm32on64 made",
				filepath.Base(file), b.Package, info.Package)
		}
	}
	c, d, err := s.ready(ctx, serial)
	if err != nil {
		return core.RestoreResult{}, err
	}
	free, err := claim(serial, b.Package)
	if err != nil {
		return core.RestoreResult{}, err
	}
	defer free()
	to, err := s.target(ctx, c, d, b.Saved, opts)
	if err != nil {
		return core.RestoreResult{}, err
	}
	// A backup without data replaces none.
	if err := to.keeps(opts, b.HasData()); err != nil {
		return core.RestoreResult{}, err
	}
	return s.restore(ctx, c, to, file, b, opts, progress)
}

// target is a device that an app is to go on, with what is there of it.
type target struct {
	device  core.Device
	saved   core.Saved
	there   bool        // the app is on the device, packed
	pkg     adb.Package // the app there
	data    *appData    // its data there; nil where nobody can tell
	silent  error       // why not
	storage string      // the folder of the shared storage
	put     []string    // the backup's folders that go there: the app's own by their names, and those named to go too
	folders []string    // of those, the ones that have something in them there
}

// target looks at what a device has of an app, and refuses what cannot end well before anything is changed.
func (s *Service) target(ctx context.Context, c *adb.Client, d core.Device, saved core.Saved, opts core.RestoreOptions) (target, error) {
	serial, pkg := d.Serial, saved.Package
	if err := adb.CheckPackage(pkg); err != nil {
		return target{}, err
	}
	if _, err := hostABI(d); err != nil {
		return target{}, err
	}
	if d.SDK < core.RestoreSDK {
		return target{}, fmt.Errorf("%s has Android %s, and an app's data goes in from Android 9 on", serial, d.Android)
	}
	for _, folder := range saved.Folders {
		// The names are a file's, which anybody may have written.
		if clean, err := sharedFolder(folder); err != nil || clean != folder {
			return target{}, fmt.Errorf("the backup has a folder named %q, which is no folder of the shared storage", folder)
		}
	}
	put, err := putFolders(saved, opts.Folders)
	if err != nil {
		return target{}, err
	}
	to := target{device: d, saved: saved, storage: c.Storage(ctx, serial), put: put}
	p, there, err := c.PackageInfo(ctx, serial, pkg)
	if err != nil {
		return target{}, err
	}
	if there {
		packed, err := packedPackages(ctx, c, serial)
		if err != nil {
			return target{}, err
		}
		if !slices.Contains(packed, pkg) {
			return target{}, fmt.Errorf("%s is on %s as the original app, which takes no data from outside: uninstall it first (the data it has there goes with it)", pkg, serial)
		}
		to.there, to.pkg = true, p
		switch data, err := askData(ctx, c, serial, pkg); {
		case err == nil:
			to.data = &data
		case ctx.Err() != nil || adb.Lost(err):
			return target{}, err
		default:
			to.silent = err
		}
	}
	if opts.NoApp {
		if !there {
			return target{}, fmt.Errorf("%s is not on %s: install it there first", pkg, serial)
		}
		if saved.VersionCode > p.VersionCode {
			return target{}, fmt.Errorf("the data is of version %s, and %s has %s, which may not read it: install version %s or a newer one first",
				saved.VersionName, serial, p.VersionName, saved.VersionName)
		}
	}
	to.folders, err = usedFolders(ctx, c, serial, to.storage, to.put)
	return to, err
}

// putFolders are the folders of a backup that go on the device: the app's own by their names, and those named to go too.
// A folder of another name may hold anybody's files, the camera's too, and a backup that someone else made may have any.
func putFolders(saved core.Saved, named []string) ([]string, error) {
	var clean []string
	for _, name := range named {
		folder, err := sharedFolder(name)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(saved.Folders, folder) {
			return nil, fmt.Errorf("the backup has no folder %s of the shared storage", folder)
		}
		clean = append(clean, folder)
	}
	// In the backup's order, which is the order they are copied in.
	own := ownFolders(saved.Package, saved.Folders)
	return slices.DeleteFunc(slices.Clone(saved.Folders), func(f string) bool { return !slices.Contains(own, f) && !slices.Contains(clean, f) }), nil
}

// usedFolders are the ones of these folders of the shared storage that have something in them on the device.
func usedFolders(ctx context.Context, c *adb.Client, serial, storage string, folders []string) ([]string, error) {
	if len(folders) == 0 {
		return nil, nil
	}
	ask := "cd " + adb.Quote(storage+"/") + " && for f in"
	for _, f := range folders {
		ask += " " + adb.Quote(f)
	}
	// A slash around each name tells them from what the shell says of a failure.
	out, err := c.Shell(ctx, serial, ask+`; do [ -n "$(ls -A "./$f" 2>/dev/null)" ] && echo "/$f/"; done; true`)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	return slices.DeleteFunc(slices.Clone(folders), func(f string) bool { return !slices.Contains(lines, "/"+f+"/") }), nil
}

// stays reports whether the app on the device is left as it is: nothing is to be installed, or it is a newer one.
func (t target) stays(opts core.RestoreOptions) bool {
	return opts.NoApp || t.there && t.pkg.VersionCode > t.saved.VersionCode
}

// keeps is the error that keeps data on the device from being replaced when nobody said that it may be.
func (t target) keeps(opts core.RestoreOptions, hasData bool) error {
	if t.there && hasData && t.silent != nil && t.stays(opts) {
		// It stays as it is, and takes no data.
		return noData(t.saved.Package, t.silent)
	}
	if opts.Replace {
		return nil
	}
	// A folder that outlived the app, as Android leaves them, has somebody's files too. One that is not the app's by its
	// name has others' files, which only those of the same names go over.
	own := ownFolders(t.saved.Package, t.folders)
	e := core.HasDataError{Package: t.saved.Package, Serial: t.device.Serial, Folders: own,
		Others: slices.DeleteFunc(slices.Clone(t.folders), func(f string) bool { return slices.Contains(own, f) })}
	switch {
	case !t.there || !hasData:
	case t.data != nil:
		e.Files, e.Bytes = t.data.files, t.data.bytes
		// What an earlier restore set aside, and could not put back yet, is counted nowhere, and is the only copy.
		_, how, _ := strings.Cut(t.data.restore, " ")
		e.Unknown = strings.HasPrefix(how, unfinished)
	default:
		// It can once it is installed anew. Asked now, the person waits for nothing, and nothing is done twice.
		e.Unknown = true
	}
	if e.Files == 0 && len(e.Folders) == 0 && len(e.Others) == 0 && !e.Unknown {
		return nil
	}
	return &e
}

// restore does what Restore does, for a device that target has looked at.
func (s *Service) restore(ctx context.Context, c *adb.Client, to target, file string, b *backup.File, opts core.RestoreOptions, progress func(core.Step)) (core.RestoreResult, error) {
	serial, pkg := to.device.Serial, b.Package
	out := core.RestoreResult{Serial: serial, Saved: b.Saved}
	// Some settings change the packed file, and the others are kept by the app on the device.
	baked, set := core.Settings{}, core.Settings{}
	maps.Copy(set, b.Settings)
	for k, v := range opts.Settings {
		if info, _ := core.Setting(k); info.Packing {
			baked[k] = v
		} else {
			set[k] = v
		}
	}
	switch {
	case opts.NoApp:
	case to.stays(opts):
		out.Notes = append(out.Notes, fmt.Sprintf("version %s of the app stays on %s, which is newer than the backup's (%s)",
			to.pkg.VersionName, serial, b.VersionName))
	default:
		res, err := s.Install(ctx, serial, core.PackOptions{Input: file, Settings: baked, OtherPublisher: opts.OtherPublisher}, progress)
		// A key made on the way is told with a failure too.
		out.Install = &res
		if err != nil {
			return out, err
		}
	}
	if to.there && len(to.put) > 0 {
		// Before the data: the app starts anew for that, and has the storage from then on.
		out.Storage = giveStorage(ctx, c, serial, pkg)
	}
	for _, f := range b.Folders {
		if slices.Contains(to.put, f) {
			continue
		}
		// The name is the backup's, which anybody may have written: it is shown as text, and in a command only where every
		// shell it may be pasted into takes it as one word and nothing more. The command runs as it is: the app and its
		// data are there by then, and only the folder is wanted.
		name := f
		if !plainWord.MatchString(f) {
			name = strconv.Quote(shown.Line(f))
		}
		say := fmt.Sprintf("the folder %s of the shared storage stayed in the backup, as it is not the app's own by its name: ", name)
		folder, ok1 := pasteable(f)
		backup, ok2 := pasteable(file)
		device, ok3 := pasteable(serial)
		if ok1 && ok2 && ok3 {
			say += fmt.Sprintf("`arm32on64 restore %s --folder %s --no-app --replace -s %s` puts it there too", backup, folder, device)
		} else {
			say += "restore's --folder with that name, --no-app and --replace put it there too"
		}
		out.Notes = append(out.Notes, say)
	}
	// All of it goes beside what is there first, and nothing is replaced before it is there.
	folders, refused, copied, err := s.copyFolders(ctx, c, to, b, progress)
	// What was copied of the folders goes again, where the rest does not get there. What a device that is not back keeps of
	// it is said with the error.
	drop := func(ctx context.Context, err error) error {
		ctx, done := clearing(ctx, to.there, progress)
		defer done()
		wait := lostWait
		// The app's own copy of the data too, which it clears away as it starts, once a device that went away is back. One
		// that is not back by then is not waited for once more.
		if errors.Is(err, errLostData) && !onceBack(ctx, c, serial, wait, clearData(c, serial, pkg)) {
			wait = 0
		}
		if !dropFolders(ctx, c, serial, folders, nil, wait) {
			return staysOn(err, to.storage, folders)
		}
		return err
	}
	if err != nil {
		return out, err
	}
	if n := len(refused); n > 0 {
		// A sign below a space would break the line this is printed on.
		first, rest := strings.Map(func(r rune) rune {
			if r < ' ' || r == 0x7f {
				return '\uFFFD'
			}
			return r
		}, refused[0]), ""
		if n > 1 {
			rest = fmt.Sprintf(" and %d more", n-1)
		}
		out.Notes = append(out.Notes, fmt.Sprintf("%s%s stayed in the backup: from Android 11 on the shared storage takes no name with any of %s",
			first, rest, strings.Join(strings.Split(refusedSigns, ""), " ")))
	}
	if b.HasData() {
		if err := s.putData(ctx, c, to, b, progress); err != nil {
			return out, drop(ctx, err)
		}
		// What the app took, as it counted it: not what the backup says of itself.
		out.Data = true
		out.Files, out.Bytes, _ = b.DataSize()
	}
	// With the new data in the app, the rest of it has to follow, also when the person stops this now.
	ctx, done := finishing(ctx)
	defer done()
	if progress != nil && len(folders) > 0 {
		progress(core.Step{Name: placeStep, Ends: true})
	}
	if err := placeFolders(ctx, c, serial, folders); err != nil {
		err = drop(ctx, err)
		say := "not all of the app's folders are in place, so run this again: %w"
		if out.Data {
			say = "the data inside the app is in place, and not all of its folders are, so run this again: %w"
		}
		return out, &core.UnfinishedError{Err: fmt.Errorf(say, err)}
	}
	for _, f := range folders {
		out.Folders = append(out.Folders, f.name)
	}
	// Of the folders, what went in place, counted as the backup's own files are: refused names and other folders not.
	out.FolderFiles, out.FolderBytes = copied.files, copied.bytes
	// Only the settings this version knows: a newer one may have made the backup.
	for k := range set {
		if info, ok := core.Setting(k); !ok || info.Packing {
			delete(set, k)
		}
	}
	if len(set) > 0 {
		var st appState
		err := st.readPackage(ctx, c, serial, pkg)
		if err == nil && st.native() {
			out.Notes = append(out.Notes, serial+" runs the app's 32-bit code itself, without the runtime: the settings change nothing there")
		} else if err == nil {
			_, err = s.Set(ctx, serial, pkg, set)
		}
		if err != nil {
			return out, &core.UnfinishedError{Err: fmt.Errorf("the app and its data are in place, and its settings are not: %w", err)}
		}
	}
	return out, nil
}

// giveStorage gives an app that asks for the shared storage, and does not have it on this device, the access it had to its
// folders on the old one, and reports whether it did. An install leaves the permissions of an app that is there as they
// are, and without this one an old app ends at its first look into its folder.
func giveStorage(ctx context.Context, c *adb.Client, serial, pkg string) bool {
	// "android.permission.READ_EXTERNAL_STORAGE: granted=false, flags=[ ... ]", for each permission that it asks for.
	has, err := c.Shell(ctx, serial, "dumpsys package "+adb.Quote(pkg)+" | grep _EXTERNAL_STORAGE:")
	given := false
	for _, permission := range []string{readStorage, writeStorage} {
		if err == nil && strings.Contains(has, permission+": granted=false") {
			given = c.Grant(ctx, serial, pkg, permission) || given
		}
	}
	return given
}

// noData says why an app takes no data.
func noData(pkg string, err error) error {
	switch {
	case errors.Is(err, errNoData):
		return &core.RefreshError{Package: pkg, Why: pkg + " was packed by an arm32on64 that had no way to put data in"}
	case errors.Is(err, adb.ErrNoProvider):
		return silentApp(pkg)
	}
	return fmt.Errorf("putting the data of %s in: %w", pkg, err)
}

// unfinished begins what an app says when some of its old data is not back yet (AppData.java).
const unfinished = "unfinished: "

// finishTime is how long the last part of a restore may take, which nothing stops: renames, also the many of a folder whose
// files go between those of others.
const finishTime = 10 * time.Minute

// finishing is a context for what must not end halfway: ctrl+c does not reach it.
func finishing(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), finishTime)
}

// doneTime is how long the app may take to write down what has come, without any of it getting more. A variable, so that
// a test need not wait that long.
var doneTime = 60 * time.Second

// dropTime is how long the app may take to answer whether it has taken the data: a device that went away answers nothing.
const dropTime = 20 * time.Second

// clearTime is how long clearing away what was copied of a restore that does not get there may take: a folder of tens of
// thousands of files takes a minute or more to remove, and a device that went away answers nothing.
const clearTime = 5 * time.Minute

// clearing is a context for clearing away what was copied of a restore that does not get there, which ctrl+c does not
// reach, and tells progress that the work does that now: whoever ends the program waits for it, as for the last part.
// keeps says whether the app on the device has what it had before.
func clearing(ctx context.Context, keeps bool, progress func(core.Step)) (context.Context, context.CancelFunc) {
	if progress != nil {
		progress(core.Step{Name: core.ClearStep, Keeps: keeps, Ends: true})
	}
	return context.WithTimeout(context.WithoutCancel(ctx), clearTime)
}

// errLostData is a device that went away while the data was copied to the app.
var errLostData = errors.New("the connection to the device was lost while the data was copied, and the app has the data it had: connect it again, then run this again")

// clearData is what has an app clear away a copy of data that did not get there: it starts, which clears it.
func clearData(c *adb.Client, serial, pkg string) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := c.Stop(ctx, serial, pkg); err != nil {
			return err
		}
		// Asked, the app starts.
		askData(ctx, c, serial, pkg)
		return nil
	}
}

// putData sends the data of a backup to the app on the device, and has the app put it in place.
func (s *Service) putData(ctx context.Context, c *adb.Client, to target, b *backup.File, progress func(core.Step)) error {
	serial, pkg := to.device.Serial, b.Package
	tell := func(done, total int64) {
		if progress != nil {
			progress(core.Step{Name: restoreStep, Done: done, Total: total, Bytes: true, Keeps: to.there})
		}
	}
	// Ended: the app must not write into data that is on its way out.
	if err := c.Stop(ctx, serial, pkg); err != nil {
		return err
	}
	about, err := askData(ctx, c, serial, pkg)
	if err != nil {
		return noData(pkg, err)
	}
	files, size, sent := b.DataSize()
	// The new data comes beside the old. A little more than its bytes, for what the file system notes down about them.
	if need := size + size>>8 + files<<12; about.room >= 0 && about.room < need {
		return fmt.Errorf("%s has no room for the app's data: free %d MB more, then run this again", serial, (need-about.room+1<<20-1)>>20)
	}
	uri := "content://" + pkg + bootstrap.AuthoritySuffix
	feed := func(patience time.Duration) error {
		out, in := io.Pipe()
		wrote := make(chan error, 1)
		go func() {
			err := b.WriteData(in)
			in.CloseWithError(err)
			wrote <- err
		}()
		r := &counter{r: out, report: func(n int64) { tell(min(n, sent), sent) }}
		moving, done := r.watch(ctx, patience)
		defer done()
		_, err := c.ExecIn(moving, serial, adb.ContentCommand("write --uri "+uri+"/data"), r)
		stalled := context.Cause(moving) == errStalled
		out.CloseWithError(errors.New("the copy ended"))
		// Reading the backup failed, and what came of it on the device says less.
		if werr := <-wrote; werr != nil && r.err != nil && err == nil {
			return fmt.Errorf("reading the backup: %w", werr)
		}
		if err != nil && stalled {
			return errStalled
		}
		return err
	}
	// A copy that does not get there keeps no room: the app clears it away when it starts. Also after ctrl+c, and once a
	// device that went away is back.
	drop := func() {
		ctx, done := clearing(ctx, to.there, progress)
		defer done()
		onceBack(ctx, c, serial, lostWait, clearData(c, serial, pkg))
	}
	tell(0, sent)
	err = feed(stallTime)
	for try := 1; errors.Is(err, errStalled) && try < stallTries; try++ {
		err = feed(stallTime << try)
	}
	switch {
	case ctx.Err() != nil:
		drop()
		return ctx.Err()
	case errors.Is(err, errStalled):
		drop()
		return fmt.Errorf("the copy of the data stands still: connect the device again, then run this again")
	case adb.Lost(err):
		// Cleared away with the folders' copies, once the device is back.
		return errLostData
	case err != nil:
		drop()
		return fmt.Errorf("copying the data of %s: %w", pkg, err)
	}
	// A name of its own, by which the app tells of this restore and no other.
	var random [8]byte
	rand.Read(random[:])
	id := hex.EncodeToString(random[:])
	// Said before the app is asked: it may take a while to answer, and from then on it has the new data.
	if progress != nil {
		progress(core.Step{Name: placeStep, Ends: true})
	}
	if err := s.wholeData(ctx, c, serial, uri, id, files, size); err != nil {
		// One that went away answers nothing, and has the new data if it had heard that all is there.
		if !errors.As(err, new(lostData)) {
			drop()
		}
		return err
	}
	// The app puts the data in place at its next start, whenever that is: it may as well be now.
	ctx, done := finishing(ctx)
	defer done()
	back, err := s.placeData(ctx, c, serial, pkg, id)
	if err != nil && !back {
		return &core.UnfinishedError{Err: err}
	}
	return err
}

// wholeData waits until the app has written all of the data beside its own, as the copy ends before the app is done, and
// has it take the data.
func (s *Service) wholeData(ctx context.Context, c *adb.Client, serial, uri, id string, files, size int64) error {
	last, since := "", time.Now()
	for {
		// Not ended in the middle: an app that has heard this puts the data in place, and the answer says whether it has.
		asking, done := context.WithTimeout(context.WithoutCancel(ctx), dropTime)
		_, err := c.Content(asking, serial, "call --uri "+uri+" --method data-done --extra id:s:"+id+
			fmt.Sprintf(" --extra files:l:%d --extra bytes:l:%d", files, size))
		slow := asking.Err() != nil
		done()
		if err == nil {
			return nil
		}
		// Before ctrl+c counts: nobody knows which data the app has now.
		if slow || adb.Lost(err) {
			return &core.UnfinishedError{Err: lostData(serial)}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if full(err) {
			return fmt.Errorf("%s has no room left for the app's data, and the app has the data it had: free some, then run this again", serial)
		}
		// How much is there is in the answer: one that stays the same is the app's last word.
		if said := err.Error(); said != last {
			last, since = said, time.Now()
		}
		if !strings.Contains(last, "files of") || time.Since(since) > doneTime {
			return fmt.Errorf("the app did not take the data, and has the data it had: %s", last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// lostData is a device, by its serial, that went away at the moment when the app takes the data.
type lostData string

func (serial lostData) Error() string {
	return fmt.Sprintf("the connection to %s was lost before the app said whether it has the new data: connect it again, then run this again", string(serial))
}

// placeData starts the app anew, which puts the data in place before any of its code runs, and asks it how that went.
// With an error, back says that the app has the data it had, all of it.
func (s *Service) placeData(ctx context.Context, c *adb.Client, serial, pkg, id string) (back bool, err error) {
	if err := c.Stop(ctx, serial, pkg); err != nil {
		return false, err
	}
	var last error
	for since := time.Now(); time.Since(since) < doneTime; {
		// The first answer may be none, as the app ends itself once the data is in place.
		about, err := askData(ctx, c, serial, pkg)
		if ctx.Err() != nil || adb.Lost(err) {
			return false, lostData(serial)
		}
		last = err
		if rest, ok := strings.CutPrefix(about.restore, id+" "); ok && err == nil {
			if rest == "ok" {
				return false, nil
			}
			if why, ok := strings.CutPrefix(rest, unfinished); ok {
				return false, fmt.Errorf("the app could not put the data in place (%s), and some of the data it had is not back yet: make room on %s and open the app, which tries again each time it starts", why, serial)
			}
			return true, fmt.Errorf("the app could not put the data in place, and has the data it had: %s", rest)
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if last != nil {
		return false, noData(pkg, last)
	}
	return false, fmt.Errorf("%s does not say whether the data is in place: open it and look", pkg)
}

// staged is a folder of the shared storage that lies on the device beside its place.
type staged struct {
	name  string // its name in the shared storage
	own   bool   // it is the app's, by its name, and takes the place of the one that is there
	live  string // where it goes
	fresh string // where it is
	old   string // where the one that is there waits meanwhile
}

// refusedSigns are the signs that the shared storage takes in no name from Android 11 on, beside those below a space. An
// app's own folder in Android/data takes them.
const refusedSigns = `"*:<>?\|`

// refuses reports whether a device's shared storage takes no file or folder of this name.
func refuses(sdk int, name string) bool {
	return sdk >= 30 && strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f || strings.ContainsRune(refusedSigns, r) })
}

// counted is how many files a copy took, and their bytes.
type counted struct{ files, bytes int64 }

// copyFolders copies the backup's folders of the shared storage beside their places. Where one does not get there, none
// takes any room. refused are the files and folders that the device takes by no such name, copied the files that go.
func (s *Service) copyFolders(ctx context.Context, c *adb.Client, to target, b *backup.File, progress func(core.Step)) (out []staged, refused []string, copied counted, err error) {
	if len(to.put) == 0 {
		return nil, nil, counted{}, nil
	}
	serial := to.device.Serial
	work, err := tempFolder()
	if err != nil {
		return nil, nil, counted{}, err
	}
	defer os.RemoveAll(work)
	// Every folder that goes over, before any of it does: where one does not get there, the others' copies go too.
	for _, name := range to.put {
		if !refuses(to.device.SDK, name) {
			out = append(out, stage(to.storage, name, len(ownFolders(b.Package, []string{name})) > 0))
		}
	}
	tell := func(done int) {
		if progress != nil {
			progress(core.Step{Name: foldersStep, Done: int64(done), Total: int64(len(out)), Keeps: to.there})
		}
	}
	tell(0)
	skip := func(name string) bool {
		// What is not in a folder that goes there stays in the backup.
		if !slices.ContainsFunc(to.put, func(f string) bool { return strings.HasPrefix(name, f+"/") }) {
			return true
		}
		if !refuses(to.device.SDK, name) {
			return false
		}
		// A folder goes by its name with all that is in it, which comes after it.
		if n := len(refused); n == 0 || !strings.HasSuffix(refused[n-1], "/") || !strings.HasPrefix(name, refused[n-1]) {
			refused = append(refused, name)
		}
		return true
	}
	// What goes over, counted as it is unpacked: the files a person sees on the device.
	here, err := b.ExtractStorage(work, func(name string) bool {
		left := skip(name)
		if !left && !strings.HasSuffix(name, "/") {
			copied.files++
		}
		return left
	}, func(n int64) { copied.bytes = n })
	if err != nil {
		return nil, nil, counted{}, apk.TempRoom(err)
	}
	// Where one does not get there, all that was copied goes again, and what a device that is not back keeps of it is said
	// with the error.
	drop := func(cut *staged, err error) error {
		ctx, done := clearing(ctx, to.there, progress)
		defer done()
		if !dropFolders(ctx, c, serial, out, cut, lostWait) {
			return staysOn(err, to.storage, out)
		}
		return err
	}
	// What a copy that was cut off left goes before it, also that of the app's own folders that this backup has none of, and
	// an old folder that it had set aside comes back. The device may have gone on writing such a copy after the command that
	// sent it ended, so a stop that cleared it away may have come too early.
	if _, err := c.Shell(ctx, serial, prepare(out, ownStages(to.storage, b.Package, out))); err != nil {
		return nil, nil, counted{}, drop(nil, notCopied(b.Package, err))
	}
	for i, f := range out {
		local := filepath.Join(work, filepath.FromSlash(here.Local(f.name)))
		if err := os.MkdirAll(local, 0o700); err != nil {
			return nil, nil, counted{}, drop(nil, apk.TempRoom(err))
		}
		err := pushFolder(ctx, c, serial, local, f)
		// A copy cut off on its way goes on arriving for a moment: what adb had taken of it the device still writes.
		var cut *staged
		if err != nil {
			cut = &f
		}
		// Names this computer gives no file come under stand-ins, and take their own on the device.
		for _, cmd := range renaming(f.fresh, here.Renames(f.name)) {
			if err == nil {
				_, err = c.Shell(ctx, serial, cmd)
			}
		}
		if err == nil && !f.own {
			err = f.clash(ctx, c, serial)
		}
		if err != nil {
			return nil, nil, counted{}, drop(cut, notCopied(f.name, err))
		}
		tell(i + 1)
	}
	return out, refused, copied, nil
}

// pushFolder copies a folder of this computer into its copy on a device. The shared storage can go away for some seconds in
// the middle, as the part of Android behind it ends at times when many files move: the copy begins again then, over what
// came of it, as placeFolders tries again.
func pushFolder(ctx context.Context, c *adb.Client, serial, local string, f staged) error {
	for try := 0; ; try++ {
		// With the dot adb copies what is in the folder, not the folder into the one that is there.
		err := c.Push(ctx, serial, local+string(filepath.Separator)+".", f.fresh+"/")
		if err == nil || !storageAway(err) || try+1 == placeTries || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(placeTime << try):
		}
	}
}

// renameLength is about how long a command that renames may be: adb of Android 7 takes commands of 4 KB.
const renameLength = 3000

// renaming are the commands that rename what is in a folder's copy on the device, paths in it a pair each: what was
// copied under a stand-in takes its name again. An earlier try that renamed some already is gone on from.
func renaming(fresh string, renames [][2]string) []string {
	var cmds []string
	cmd := ""
	for _, r := range renames {
		from, to := adb.Quote(fresh+"/"+r[0]), adb.Quote(fresh+"/"+r[1])
		one := "{ [ ! -e " + from + " ] || mv " + from + " " + to + "; }"
		if cmd != "" && len(cmd)+len(one) > renameLength {
			cmds, cmd = append(cmds, cmd), ""
		}
		if cmd != "" {
			cmd += " && "
		}
		cmd += one
	}
	if cmd != "" {
		cmds = append(cmds, cmd)
	}
	return cmds
}

// awayWords are how the device words its shared storage while the part of Android behind it is away: the file system
// says that its other end is gone.
var awayWords = regexp.MustCompile(`Software caused connection abort|Transport endpoint is not connected`)

// storageAway reports whether err is a device's shared storage that was away.
func storageAway(err error) bool {
	return err != nil && awayWords.MatchString(err.Error())
}

// stage is a folder of the shared storage on its way to a device, by its name there: beside its place, under names of
// arm32on64's own.
func stage(storage, name string, own bool) staged {
	live := storage + "/" + name
	beside := path.Dir(live) + "/.arm32on64-"
	return staged{name: name, own: own, live: live, fresh: beside + "new-" + path.Base(live), old: beside + "old-" + path.Base(live)}
}

// ownStages are the places of an app's own folders, by its name, where a restore of it may have left a copy, but for the
// ones that are on their way now.
func ownStages(storage, pkg string, going []staged) []staged {
	var out []staged
	for _, name := range []string{pkg, "." + pkg, mediaDir + pkg} {
		if !slices.ContainsFunc(going, func(f staged) bool { return f.name == name }) {
			out = append(out, stage(storage, name, true))
		}
	}
	return out
}

// prepare is the command that clears away what earlier copies left of the folders, of those on their way and of others,
// and makes a place for each of those on their way. An old folder that was set aside is removed only where the one in its
// place is there; one of the others that cannot come back keeps no restore from going on.
func prepare(going, others []staged) string {
	var cmd strings.Builder
	for _, f := range going {
		q := f.quoted()
		cmd.WriteString(q.back() + " && rm -rf " + q.fresh + " " + q.old + " && mkdir -p " + q.fresh + " && ")
	}
	cmd.WriteString("{ ")
	for _, f := range others {
		q := f.quoted()
		cmd.WriteString("{ " + q.back() + " && rm -rf " + q.fresh + " " + q.old + "; }; ")
	}
	return cmd.String() + "true; }"
}

// clash is an error for something that is a file in the copy and a folder in its place, or the other way round: neither goes
// into the place of the other, and which one the person wants nobody can say.
func (f staged) clash(ctx context.Context, c *adb.Client, serial string) error {
	out, err := c.Shell(ctx, serial, f.clashes())
	if err != nil {
		return err
	}
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if name, ok := strings.CutPrefix(l, "file:./"); ok {
			return fmt.Errorf("%s is a folder in the backup and a file on %s: rename that one, then run this again", name, serial)
		}
		if name, ok := strings.CutPrefix(l, "folder:./"); ok {
			return fmt.Errorf("%s is a file in the backup and a folder on %s: rename that one, then run this again", name, serial)
		}
	}
	return nil
}

// clashes is the command that lists what clash tells of: what is on the device, and the path of it.
func (f staged) clashes() string {
	q := f.quoted()
	return `c() { (cd "$1" && find . -type d) 2>/dev/null | while IFS= read -r p; do [ ! -e "$2/$p" ] || [ -d "$2/$p" ] || echo "$3$p"; done; }; ` +
		"c " + q.fresh + " " + q.live + " file:; c " + q.live + " " + q.fresh + " folder:"
}

// quoted is the same folder with its paths as a shell takes them.
func (f staged) quoted() staged {
	f.live, f.fresh, f.old = adb.Quote(f.live), adb.Quote(f.fresh), adb.Quote(f.old)
	return f
}

// dropFolders removes copies that get nowhere: they take room, which may be why. An old folder that was set aside for one
// comes back. Also after ctrl+c, in a context that clearing gave. cut is the copy that was cut off on its way, if one was:
// adb's server had taken more of it by then, and the device goes on writing that for a moment after the command that sent
// it has ended.
// It reports whether they are gone: a device that went away is waited for as long as wait, and one that is not back keeps
// them.
func dropFolders(ctx context.Context, c *adb.Client, serial string, folders []staged, cut *staged, wait time.Duration) bool {
	if len(folders) == 0 {
		return true
	}
	return onceBack(ctx, c, serial, wait, func(ctx context.Context) error {
		_, err := c.Shell(ctx, serial, dropping(folders, cut))
		return err
	})
}

// lostWait is how long clearing away what was copied waits for a device that went away to be back, and lostLook how long
// between two looks for it: a cable that came loose, or adb's server that connected the device again, is back in seconds.
// Variables, for the tests.
var lostWait, lostLook = 30 * time.Second, time.Second

// onceBack runs do, and once more where the device went away while it ran and is back within wait. It reports whether do
// went well.
func onceBack(ctx context.Context, c *adb.Client, serial string, wait time.Duration, do func(context.Context) error) bool {
	err := do(ctx)
	if err == nil || !adb.Lost(err) {
		return err == nil
	}
	for end := time.Now().Add(wait); time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(lostLook):
		}
		// The shortest question there is: one that the device answers is back.
		look, done := context.WithTimeout(ctx, 5*time.Second)
		_, err := c.Shell(look, serial, "true")
		done()
		if err == nil {
			return do(ctx) == nil
		}
	}
	return false
}

// staysOn says, after an error, that the copies of the folders stay on the device, in hidden folders that the next
// restore of the app clears away: the device went away, or did not let them go.
func staysOn(err error, storage string, folders []staged) error {
	if err == nil || len(folders) == 0 {
		return err
	}
	var names []string
	for _, f := range folders {
		names = append(names, strings.TrimPrefix(f.fresh, storage+"/"))
	}
	what := "the copy of its folder stays on the device, in the hidden folder " + names[0] + ", until the next restore of the app clears it away"
	if len(names) > 1 {
		what = "the copies of its folders stay on the device, in the hidden folders " + strings.Join(names, ", ") + ", until the next restore of the app clears them away"
	}
	return fmt.Errorf("%w; %s", err, what)
}

// blockTries is how often a copy that was cut off is kept from coming back before it counts as gone: each time an empty file
// is in its place for blockHold seconds, and then gone for blockLook seconds, which tell whether anything is still on its
// way. What adb's server had taken of the copy arrives within a second or two. blockWaits is how often the device may have
// made the folder again between its removal and the file, as it does while it writes, with blockWait before the next try.
const (
	blockTries, blockHold, blockLook = 12, 3, 2
	blockWaits, blockWait            = 300, 200 * time.Millisecond
)

// dropping is the command that dropFolders runs. A copy that was cut off has an empty file put in its place, which the
// device's writes that come late cannot go into, and which goes when none of them has come for a while.
func dropping(folders []staged, cut *staged) string {
	var drop strings.Builder
	for _, f := range folders {
		q := f.quoted()
		drop.WriteString("rm -rf " + q.fresh + "; " + q.back() + "; ")
	}
	if cut != nil {
		q := cut.quoted().fresh
		// In a subshell: a shell ends where a redirection of : fails, as it does where the folder is back.
		fmt.Fprintf(&drop, "i=0; j=0; while [ $i -lt %d ] && [ $j -lt %d ]; do rm -rf %s; if (: > %s) 2>/dev/null; then i=$((i+1)); "+
			"sleep %d; rm -f %s; sleep %d; [ -e %s ] || break; else j=$((j+1)); sleep %g; fi; done; ",
			blockTries, blockWaits, q, q, blockHold, q, blockLook, q, blockWait.Seconds())
	}
	return drop.String() + "true"
}

// merge is a function for the device's shell that moves what is in the folder $1 into the folder $2, over files of the same
// name. A folder goes as a whole where there is none of its name, and files go a hundred with one mv: starting one for each
// takes minutes for a folder of many. The inner calls have variables of their own in their subshells.
const merge = `m() { s=$1; d=$2; set --; for p in "$s"/* "$s"/.[!.]* "$s"/..?*; do [ -e "$p" ] || continue; n="$d/${p##*/}"; ` +
	`if [ -d "$p" ] && [ -d "$n" ]; then (m "$p" "$n") || return 1; elif [ -d "$p" ] || [ -d "$n" ]; then mv -f "$p" "$n" || return 1; ` +
	`else set -- "$@" "$p"; [ $# -lt 100 ] || { mv -f "$@" "$d/" || return 1; set --; }; fi; done; [ $# = 0 ] || mv -f "$@" "$d/"; }; `

// back is the command that brings an old folder back that was set aside, for paths that are quoted.
func (q staged) back() string {
	return "{ [ -e " + q.live + " ] || [ ! -e " + q.old + " ] || mv " + q.old + " " + q.live + "; }"
}

// place is the command that puts a copy in its place, which takes renames alone. One of the app's own takes the place of
// the one that is there. The files of any other, which may have those of other apps, go beside what is there.
//
// The shared storage can go away for some seconds in the middle, as the part of Android behind it ends at times when many
// files move. So the command goes on from wherever an earlier one was cut off, and takes nothing for done because it is
// not seen: that also holds for a storage that is not there.
func (f staged) place() string {
	q := f.quoted()
	// In place is what is there, and has no copy waiting any more.
	placed := " && [ -d " + q.live + " ] && [ ! -e " + q.fresh + " ] && [ -d " + q.live + " ]"
	if !f.own {
		return merge + "mkdir -p " + q.live + " && if [ -d " + q.fresh + " ]; then m " + q.fresh + " " + q.live + " && " +
			// Folders alone are left of it: a file that was passed over while the storage was away is still to come.
			"left=$(find " + q.fresh + " ! -type d) && [ -z \"$left\" ] && rm -rf " + q.fresh + "; fi" + placed
	}
	// The old one goes last, and comes back when the new one does not get there. Where the old one is set aside already and
	// the new one still waits, what is in the place was made since.
	return "if [ -e " + q.fresh + " ]; then if [ -e " + q.old + " ]; then rm -rf " + q.live + "; elif [ -e " + q.live + " ]; then " +
		"mv " + q.live + " " + q.old + "; fi && { mv " + q.fresh + " " + q.live + " || { mv " + q.old + " " + q.live + "; false; }; }; fi" +
		placed + " && rm -rf " + q.old
}

// placeTries is how often a folder is put in its place, and placeTime how long the first wait between two tries is, which
// doubles. Android has its storage back after a few seconds. The time is a variable, for the tests.
const placeTries = 5

var placeTime = 2 * time.Second

// placeFolders puts the copies in their places.
func placeFolders(ctx context.Context, c *adb.Client, serial string, folders []staged) error {
	for _, f := range folders {
		for try := 0; ; try++ {
			// Said by the last command: old adb gives no status.
			out, err := c.Shell(ctx, serial, f.place()+" && echo done")
			if err == nil && !strings.Contains(out, "done") {
				err = errors.New(strings.TrimSpace(out))
			}
			if err == nil {
				break
			}
			if try+1 == placeTries || ctx.Err() != nil || adb.Lost(err) {
				return copyingFolder(f.name, err)
			}
			select {
			case <-ctx.Done():
				return copyingFolder(f.name, err)
			case <-time.After(placeTime << try):
			}
		}
	}
	return nil
}

// notCopied says which folder did not get to the device, before anything was changed there.
func notCopied(folder string, err error) error {
	if adb.Lost(err) {
		// What was copied stays there until the next restore of the app clears it away.
		return fmt.Errorf("the connection to the device was lost while the folder %s was copied, and the app has the data it had: connect it again, then run this again", folder)
	}
	if storageAway(err) {
		return fmt.Errorf("the device's shared storage was away while the folder %s was copied, and the app has the data it had: run this again", folder)
	}
	return copyingFolder(folder, err)
}

// copyingFolder says which folder did not go over.
func copyingFolder(folder string, err error) error {
	if adb.Lost(err) {
		return fmt.Errorf("the connection to the device was lost while the folder %s went in its place: connect it again, then run this again", folder)
	}
	if full(err) {
		return fmt.Errorf("copying the folder %s: the device has no room left: free some, then run this again", folder)
	}
	return fmt.Errorf("copying the folder %s: %w", folder, err)
}

// Move takes an app from one device to another: a backup, and its restore.
func (s *Service) Move(ctx context.Context, from, to, pkg string, opts core.MoveOptions, progress func(core.Step)) (core.MoveResult, error) {
	out := core.MoveResult{From: from}
	settings, err := opts.Settings.Validate()
	if err != nil {
		return out, err
	}
	if from == to {
		return out, fmt.Errorf("%s is both the old and the new device: with one of them at a time, `arm32on64 backup` and then `arm32on64 restore` do the same", from)
	}
	c, old, err := s.ready(ctx, from)
	if err != nil {
		return out, err
	}
	next, err := s.device(ctx, c, to)
	if err != nil {
		return out, err
	}
	src, err := s.source(ctx, c, old, pkg, opts.Folders)
	if err != nil {
		return out, err
	}
	free, err := claim(to, pkg)
	if err != nil {
		return out, err
	}
	defer free()
	// Asked before the person does anything at the old device.
	// The folders it takes, the ones named too, go there.
	restore := core.RestoreOptions{Settings: settings, Replace: opts.Replace, OtherPublisher: opts.OtherPublisher, Folders: opts.Folders}
	saved := core.Saved{Package: pkg, VersionName: src.info.VersionName, VersionCode: src.info.VersionCode, Folders: src.folders}
	there, err := s.target(ctx, c, next, saved, restore)
	if err != nil {
		return out, err
	}
	if err := there.keeps(restore, true); err != nil {
		return out, err
	}
	keep := opts.Keep
	if keep == "" {
		// Where it is found when the new device goes away in the middle.
		if keep, err = movingFile(pkg); err != nil {
			return out, err
		}
	}
	made, err := s.backup(ctx, c, src, core.BackupOptions{Output: keep}, progress)
	if err != nil {
		return out, err
	}
	b, err := backup.Open(made.Path)
	if err == nil {
		out.RestoreResult, err = s.restore(ctx, c, there, made.Path, b, restore, progress)
		b.Close()
	}
	if err != nil {
		out.Kept = made.Path
		return out, &core.KeptError{Err: err, Path: made.Path}
	}
	if opts.Keep == "" {
		os.Remove(made.Path)
	} else {
		out.Kept = made.Path
	}
	return out, nil
}

// movingFile is where the backup of a move is while it goes on: the current folder, or the temporary one where nothing can
// be written here.
func movingFile(pkg string) (string, error) {
	file, err := backupPath("", pkg)
	if err != nil {
		return "", err
	}
	w, err := backup.Create(file)
	if err == nil {
		w.Discard()
		return filepath.Abs(file)
	}
	return backupPath(os.TempDir(), pkg)
}

// plainWord is a word that sh, PowerShell and cmd.exe all read as it is, without quotes, and none reads as a flag.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./\\][A-Za-z0-9_./:\\-]*$`)

// pasteable is a word from elsewhere for a command a person pastes into sh, PowerShell or cmd.exe: as it is, or in double
// quotes. It is false when the word has what one of those shells would take for more than the word, a quote, an
// expansion ($, %, !, a backquote), a backslash in quotes, a character that does not show, or a dash first, which would be
// a flag. No such command is given then.
func pasteable(w string) (string, bool) {
	if plainWord.MatchString(w) {
		return w, true
	}
	if w == "" || strings.ContainsAny(w, "\"$`%!\\") || strings.HasPrefix(w, "-") || strings.IndexFunc(w, func(r rune) bool {
		return !unicode.IsPrint(r) || r == '\u2028' || r == '\u2029'
	}) >= 0 || shown.Line(w) != w {
		return "", false
	}
	return `"` + w + `"`, true
}
