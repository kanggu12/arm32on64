package live

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/backup"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
)

// An app's data is read in one of three ways. A packed app hands it out itself (the bootstrap's AppData). For any other
// app Android backs it up, which the person at the phone allows there. What the app keeps in the shared storage under
// names of its own is in neither, and is copied as files.

// ready returns the adb client and a device it may talk to.
func (s *Service) ready(ctx context.Context, serial string) (*adb.Client, core.Device, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, core.Device{}, err
	}
	d, err := s.device(ctx, c, serial)
	return c, d, err
}

// Backup writes an app on a device and its data into one file.
func (s *Service) Backup(ctx context.Context, serial, pkg string, opts core.BackupOptions, progress func(core.Step)) (core.BackupResult, error) {
	c, d, err := s.ready(ctx, serial)
	if err != nil {
		return core.BackupResult{}, err
	}
	src, err := s.source(ctx, c, d, pkg, opts.Folders)
	if err != nil {
		return core.BackupResult{}, err
	}
	return s.backup(ctx, c, src, opts, progress)
}

// source is an app on a device that a backup is made of, as it was found before anything is asked of the person.
type source struct {
	device  core.Device
	pkg     adb.Package
	user    int // the user at the device
	packed  bool
	info    core.ApkInfo    // what its APKs say it is
	rules   apk.BackupRules // what it lets Android back up
	storage string          // the folder of the shared storage
	folders []string        // the folders there to take along
}

// source finds an app on a device, and refuses one that a backup helps nowhere.
func (s *Service) source(ctx context.Context, c *adb.Client, d core.Device, pkg string, asked []string) (source, error) {
	p, there, err := c.PackageInfo(ctx, d.Serial, pkg)
	if err != nil {
		return source{}, err
	}
	if !there {
		return source{}, fmt.Errorf("%s is not installed on %s", pkg, d.Serial)
	}
	src := source{device: d, pkg: p, user: c.User(ctx, d.Serial), storage: c.Storage(ctx, d.Serial)}
	packed, err := packedPackages(ctx, c, d.Serial)
	if err != nil {
		return source{}, err
	}
	src.packed = slices.Contains(packed, pkg)
	if src.info, src.rules, err = phoneAPKs(ctx, c, d, p); err != nil {
		return source{}, fmt.Errorf("reading %s on %s: %w", pkg, d.Serial, err)
	}
	// An app with other code is moved by no packing, and its data goes only into a packed app.
	if verdict, why := src.info.Verdict(); verdict != core.NeedsPacking && verdict != core.PackedBefore {
		return source{}, fmt.Errorf("%s is not an app for arm32on64: %s", src.info.Label, why)
	}
	tops, err := topFolders(ctx, c, d.Serial)
	if err != nil {
		return source{}, err
	}
	src.folders = ownFolders(pkg, tops)
	for _, name := range asked {
		if name, err = sharedFolder(name); err != nil {
			return source{}, err
		}
		if slices.Contains(src.folders, name) {
			continue
		}
		// Asked for by name: one that is not there is a slip to tell of before anything else happens.
		if _, err := c.List(ctx, d.Serial, src.storage+"/"+name); errors.Is(err, adb.ErrNoFolder) {
			return source{}, fmt.Errorf("%s has no folder %s in its shared storage", d.Serial, name)
		} else if err != nil {
			return source{}, fmt.Errorf("reading the folder %s: %w", name, err)
		}
		src.folders = append(src.folders, name)
	}
	return src, nil
}

// backupPath is the file a backup is written to: the one asked for, or one named after the app and the day.
func backupPath(out, pkg string) (string, error) {
	name := pkg + "-" + now().Format("2006-01-02") + ".backup.zip"
	if out == "" {
		return freeName(name), nil
	}
	// A folder, there already or written as one.
	if st, err := os.Stat(out); err == nil && st.IsDir() || strings.HasSuffix(out, "/") || strings.HasSuffix(out, string(filepath.Separator)) {
		return freeName(filepath.Join(out, name)), nil
	}
	if taken(out) {
		return "", fmt.Errorf("%s exists already, and a backup replaces no file: give another name", out)
	}
	return out, nil
}

// backup writes the backup of an app that source found.
func (s *Service) backup(ctx context.Context, c *adb.Client, src source, opts core.BackupOptions, progress func(core.Step)) (core.BackupResult, error) {
	file, err := backupPath(opts.Output, src.pkg.Name)
	if err != nil {
		return core.BackupResult{}, err
	}
	w, err := backup.Create(file)
	if err != nil {
		return core.BackupResult{}, err
	}
	// Nothing is left of one that did not come to its end.
	defer w.Discard()
	work, err := tempFolder()
	if err != nil {
		return core.BackupResult{}, err
	}
	defer os.RemoveAll(work)
	b := &taking{s: s, c: c, source: src, w: w, work: work, progress: progress}
	b.saved = core.Saved{Package: src.pkg.Name, Label: src.info.Label, VersionName: src.info.VersionName, VersionCode: src.info.VersionCode,
		Created: now().UTC().Truncate(time.Second), MadeWith: s.opts.Version, App: !opts.NoApp, Settings: core.Settings{}, Folders: src.folders}
	// The data first, which the person may have to allow: whoever does not want to has waited for nothing.
	if err := b.all(ctx); err != nil {
		return core.BackupResult{}, roomHere(err, filepath.Dir(file))
	}
	err = w.Finish(b.saved)
	for wanted := file; errors.Is(err, fs.ErrExist); {
		// Another one of the same app got there first. This one is whole, and gets a name beside it.
		file = freeName(wanted)
		err = w.FinishAs(file)
	}
	if err != nil {
		return core.BackupResult{}, roomHere(fmt.Errorf("writing %s: %w", file, err), filepath.Dir(file))
	}
	// Read once as a restore reads it, while the app is still where it came from: nobody finds out on the new phone.
	if err := s.readable(ctx, file, b.saved.App); err != nil {
		os.Remove(file)
		return core.BackupResult{}, fmt.Errorf("the backup cannot be read again, and is gone: %w", err)
	}
	b.saved = w.Counted(b.saved)
	out := core.BackupResult{Path: file, Serial: src.device.Serial, Saved: b.saved}
	if st, err := os.Stat(file); err == nil {
		out.Size = st.Size()
	}
	return out, nil
}

// readable is nil for a backup that a restore can read.
func (s *Service) readable(ctx context.Context, file string, withApp bool) error {
	b, err := backup.Open(file)
	if err != nil {
		return err
	}
	if err := b.Close(); err != nil || !withApp {
		return err
	}
	// The app in it read as any app file is, without its libraries, which nothing here asks about.
	_, err = apk.Inspect(file)
	return err
}

// roomHere says what to do about a full disk on this computer, and returns other errors as they are.
func roomHere(err error, dir string) error {
	return apk.NoRoom(err, dir, "free some, or give a file in another folder with -o")
}

// taking is a backup as it is made.
type taking struct {
	s *Service
	c *adb.Client
	source
	w        *backup.Writer
	work     string // a folder of its own on this computer
	progress func(core.Step)
	saved    core.Saved
}

// miss notes what the backup does not have.
func (b *taking) miss(format string, args ...any) {
	b.saved.Missing = append(b.saved.Missing, fmt.Sprintf(format, args...))
}

// tell reports bytes of a step.
func (b *taking) tell(name string, done, total int64) {
	if b.progress != nil {
		b.progress(core.Step{Name: name, Done: done, Total: total, Bytes: true})
	}
}

// all takes everything there is to take.
func (b *taking) all(ctx context.Context) error {
	obbs, sealedOBBs, err := b.obbs(ctx)
	if err != nil {
		return err
	}
	if b.packed {
		err = b.fromApp(ctx)
	} else {
		sealedOBBs, err = b.fromAndroid(ctx, sealedOBBs)
	}
	if err != nil {
		return err
	}
	for _, folder := range b.folders {
		step(b.progress, "Copying "+folder, 0, 0)
		if err := b.folder(ctx, b.storage+"/"+folder, func(name string, changed time.Time, r io.Reader) error {
			return b.w.Storage(path.Join(folder, name), changed, r)
		}); err != nil {
			return fmt.Errorf("copying the folder %s: %w", folder, err)
		}
	}
	if !b.saved.App {
		return nil
	}
	apks, err := b.c.APKs(ctx, b.device.Serial, b.pkg.Name)
	if err != nil {
		return err
	}
	var total, sent int64
	for _, f := range slices.Concat(apks, obbs) {
		total += f.Size
	}
	for i, f := range slices.Concat(apks, obbs) {
		dir := backup.AppDir
		if i >= len(apks) {
			dir = backup.OBBDir
		}
		before := sent
		name := path.Base(f.Path)
		// Through the app, which alone may read them: the path is an address then, which writes a space in its own way.
		fromApp := strings.HasPrefix(f.Path, "content:")
		if fromApp {
			if name, err = url.PathUnescape(name); err != nil {
				return err
			}
		}
		read := func(r io.Reader) error {
			return b.w.App(dir, name, b.saved.Created, &counter{r: r, report: func(n int64) { b.tell("Copying the app", before+n, total) }})
		}
		if fromApp {
			err = b.c.ReadOut(ctx, b.device.Serial, adb.ContentCommand("read --uri "+adb.Quote(f.Path)), name, f.Size, read)
		} else {
			err = b.c.ReadFile(ctx, b.device.Serial, b.device.SDK, f, b.work, read)
		}
		if err != nil {
			return fmt.Errorf("copying %s: %w", name, err)
		}
		sent += f.Size
		b.tell("Copying the app", sent, total)
	}
	if sealedOBBs {
		b.miss("the app's expansion files, which Android %s keeps from adb: copy Android/obb/%s over USB file transfer", b.device.Android, b.pkg.Name)
	}
	return nil
}

// obbs lists the app's expansion files. kept says that there are some, or may be, which only Android's own backup reads.
func (b *taking) obbs(ctx context.Context) (files []adb.Stat, kept bool, err error) {
	if !b.saved.App {
		return nil, false, nil
	}
	files, err = b.c.List(ctx, b.device.Serial, b.storage+"/Android/obb/"+b.pkg.Name)
	switch {
	case errors.Is(err, adb.ErrNoFolder):
		return nil, false, nil
	case errors.Is(err, adb.ErrKept) && b.packed:
		uri := "content://" + b.pkg.Name + bootstrap.AuthoritySuffix + "/obb"
		sizes, err := providerFiles(ctx, b.c, b.device.Serial, uri)
		if err != nil {
			return nil, false, fmt.Errorf("reading the expansion files of %s: %w", b.pkg.Name, err)
		}
		for name, size := range sizes {
			files = append(files, adb.Stat{Path: uri + "/" + url.PathEscape(name), Size: size})
		}
		slices.SortFunc(files, func(x, y adb.Stat) int { return strings.Compare(x.Path, y.Path) })
		return files, false, nil
	case errors.Is(err, adb.ErrKept):
		return nil, true, nil
	case err != nil:
		return nil, false, err
	}
	// A copy that was cut off is no file of the app.
	return slices.DeleteFunc(files, func(f adb.Stat) bool { return strings.HasSuffix(f.Path, obbPart) }), false, nil
}

// folder pulls a folder of the device, and gives each folder and file in it to add by its path there, with no reader for
// a folder. The first is the folder itself.
func (b *taking) folder(ctx context.Context, remote string, add func(name string, changed time.Time, r io.Reader) error) error {
	local := filepath.Join(b.work, "folder")
	defer os.RemoveAll(local)
	if err := b.c.PullAll(ctx, b.device.Serial, remote, local); err != nil {
		return err
	}
	// adb makes no folder for an empty one.
	if err := os.MkdirAll(local, 0o700); err != nil {
		return err
	}
	return addAll(ctx, local, add)
}

// file pulls a file of the device, and gives it to add under no name.
func (b *taking) file(ctx context.Context, remote string, add func(name string, changed time.Time, r io.Reader) error) error {
	local := filepath.Join(b.work, "folder")
	defer os.RemoveAll(local)
	if err := b.c.PullAll(ctx, b.device.Serial, remote, local); err != nil {
		return err
	}
	return addAll(ctx, local, add)
}

// addAll gives each folder and file under a path of this computer to add, by its path there.
func addAll(ctx context.Context, local string, add func(name string, changed time.Time, r io.Reader) error) error {
	return filepath.WalkDir(local, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		name, err := filepath.Rel(local, p)
		if err != nil {
			return err
		}
		if name = filepath.ToSlash(name); name == "." {
			name = ""
		}
		if e.IsDir() {
			return add(name, info.ModTime(), nil)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		return add(name, info.ModTime(), f)
	})
}

// dataStep is what taking the data is called while it goes on.
const dataStep = "Taking the data"

// askBackup is what Android's question looks like on the phone, and how it is answered.
const askBackup = "Android asks on the phone whether to back the app up: leave the password empty and tap BACK UP MY DATA; " +
	"a phone that wants a password gets " + backup.Password

// askOpen is said for an app that Android leaves out of backups until it is opened.
const askOpen = "open %s on the phone, up to its first screen: Android leaves an app out of backups until it has been opened"

// openTime is how long that may take. A variable, so that a test need not wait that long.
var openTime = 3 * time.Minute

// fromAndroid takes the data Android backs up, once the person allows it on the phone. sealedOBBs says whether there are
// expansion files that only Android reads, and comes back true when they are still missing.
func (b *taking) fromAndroid(ctx context.Context, sealedOBBs bool) (bool, error) {
	serial, pkg := b.device.Serial, b.pkg.Name
	if b.user != 0 {
		// adb asks Android for the first user's, which is another person's data.
		b.miss("the data inside the app, which Android backs up for the first user of a phone alone")
		return sealedOBBs, b.shared(ctx)
	}
	if dataAccess(b.device, b.pkg, b.user) != core.DataAll || b.rules.None {
		b.miss("the data inside the app, which it keeps out of Android's backups")
		return sealedOBBs, b.shared(ctx)
	}
	if b.pkg.Stopped {
		if err := b.open(ctx); err != nil {
			return false, err
		}
	}
	// In the background: an app writes down what it has in hand when it goes there.
	if _, err := b.c.Shell(ctx, serial, "input keyevent 3"); err != nil {
		return false, err
	}
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(settleTime):
	}
	local := filepath.Join(b.work, "android.ab")
	if b.progress != nil {
		b.progress(core.Step{Name: dataStep, Asks: askBackup})
	}
	f, err := os.Create(local)
	if err != nil {
		return false, err
	}
	defer f.Close()
	// Bytes come once the person has allowed it. Nobody knows how many.
	if err := b.c.Backup(ctx, serial, b.device.SDK, pkg, sealedOBBs, &sink{w: f, report: func(n int64) { b.tell(dataStep, n, 0) }}); err != nil {
		return false, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	whole := func(area string) bool {
		folder, _ := areaFolder(pkg, area)
		return b.rules.Whole(folder)
	}
	entries, left, err := b.w.FromAndroid(f, pkg, sealedOBBs, whole, func(int64) {})
	switch {
	case errors.Is(err, backup.ErrNoBackup):
		return false, errors.New(notAllowed)
	case errors.Is(err, backup.ErrSealed):
		return false, fmt.Errorf("the backup came with another password: leave it empty on the phone, or type %s where the phone wants one "+
			"(a desktop backup password in the developer options is asked for above it)", backup.Password)
	case err != nil:
		return false, fmt.Errorf("reading Android's backup of %s: %w", pkg, err)
	}
	if entries == 0 {
		b.miss("the data inside the app, which Android left out of its backup")
		return sealedOBBs, b.shared(ctx)
	}
	// What the app's own rules left out is in the backup nowhere, and Android does not say so.
	if len(b.rules.Only) > 0 {
		b.miss("the app's data but for %s: the app lets Android back up nothing else", ruleNames(b.rules.Only))
	}
	if len(b.rules.Not) > 0 {
		b.miss("%s, which the app keeps out of Android's backups", ruleNames(b.rules.Not))
	}
	if len(left) > 0 {
		b.miss(missEarly)
	}
	// The expansion files came with it.
	return false, b.beside(ctx)
}

// ruleNames lists the files and folders that an app's rules for backups name.
func ruleNames(places []string) string {
	names := slices.Clone(places)
	if i := slices.Index(names, "."); i >= 0 {
		names[i] = "what is beside its files, databases and shared_prefs"
	}
	return strings.Join(names, ", ")
}

// beside takes what the app has in its folder in the shared storage beside the folder files, which is all of it that
// Android's backup takes.
func (b *taking) beside(ctx context.Context) error {
	dir := b.storage + "/Android/data/" + b.pkg.Name
	// A slash follows each folder's name, and one more in front tells the names from what the shell says of a failure.
	out, err := b.c.Shell(ctx, b.device.Serial, "cd "+adb.Quote(dir+"/")+` 2>&1 && for f in * .*; do if [ -d "$f" ]; then echo "/$f/"; elif [ -e "$f" ]; then echo "/$f"; fi; done; true`)
	if err != nil {
		return err
	}
	out = strings.ReplaceAll(out, "\r", "")
	if strings.Contains(out, "ermission denied") {
		b.miss("what the app may have in Android/data/%s beside the folder files, which Android %s keeps from adb", b.pkg.Name, b.device.Android)
		return nil
	}
	for _, line := range strings.Split(out, "\n") {
		name, ok := strings.CutPrefix(line, "/")
		folder := strings.HasSuffix(name, "/")
		if name = strings.TrimSuffix(name, "/"); !ok || name == "" || name == "." || name == ".." || name == "files" || name == "cache" {
			continue
		}
		step(b.progress, "Copying its files", 0, 0)
		add := func(inner string, changed time.Time, r io.Reader) error {
			return b.w.Data("er", path.Join(name, inner), changed, false, r)
		}
		if folder {
			err = b.folder(ctx, dir+"/"+name, add)
		} else {
			err = b.file(ctx, dir+"/"+name, add)
		}
		if err != nil {
			return fmt.Errorf("copying %s from Android/data/%s: %w", name, b.pkg.Name, err)
		}
	}
	return nil
}

// notAllowed is a backup that did not begin.
const notAllowed = "the phone gave no backup: tap BACK UP MY DATA on it when Android asks, within a minute, and run this again"

// settleTime is how long an app has for writing things down on its way to the background.
var settleTime = 1500 * time.Millisecond

// open starts an app that Android counts as never opened, and waits until it is.
func (b *taking) open(ctx context.Context) error {
	const name = "Waiting for the app to be opened"
	if b.progress != nil {
		b.progress(core.Step{Name: name, Asks: fmt.Sprintf(askOpen, b.info.Label)})
	}
	// Without a screen to start, the person finds the way.
	if err := b.c.Start(ctx, b.device.Serial, b.pkg.Name); err != nil && (ctx.Err() != nil || adb.Lost(err)) {
		return err
	}
	for end := time.Now().Add(openTime); ; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(openTime / 180):
		}
		p, there, err := b.c.PackageInfo(ctx, b.device.Serial, b.pkg.Name)
		if err != nil {
			return err
		}
		if !there {
			return fmt.Errorf("%s is gone from %s", b.pkg.Name, b.device.Serial)
		}
		if !p.Stopped {
			step(b.progress, name, 1, 1)
			return nil
		}
		if time.Now().After(end) {
			return errors.New(fmt.Sprintf(askOpen, b.info.Label) + "; then run this again")
		}
	}
}

// shared takes the app's folder in the shared storage, where the rest of its data is out of reach.
func (b *taking) shared(ctx context.Context) error {
	dir := b.storage + "/Android/data/" + b.pkg.Name
	_, err := b.c.List(ctx, b.device.Serial, dir)
	if errors.Is(err, adb.ErrNoFolder) {
		return nil
	}
	if errors.Is(err, adb.ErrKept) {
		b.miss("the app's files in Android/data/%s, which Android %s keeps from adb", b.pkg.Name, b.device.Android)
		return nil
	}
	if err != nil {
		return err
	}
	step(b.progress, "Copying its files", 0, 0)
	return b.folder(ctx, dir, func(name string, changed time.Time, r io.Reader) error {
		// Its folder "files" is an area, and so is the rest. The cache is made anew.
		first, rest, _ := strings.Cut(name, "/")
		switch first {
		case "cache":
			return nil
		case "files":
			return b.w.Data("ef", rest, changed, false, r)
		}
		return b.w.Data("er", name, changed, false, r)
	})
}

// appData is what a packed app says of its data.
type appData struct {
	files, bytes int64
	room         int64  // the bytes the device has room for
	restore      string // how the last restore ended: its name, then "ok" or what failed
}

// The facts in what the content tool prints for such a call. The last one is a sentence, up to the next fact or the end.
var (
	dataFiles   = regexp.MustCompile(`[{ ]files=([0-9]+)`)
	dataBytes   = regexp.MustCompile(`[{ ]bytes=([0-9]+)`)
	dataRestore = regexp.MustCompile(`[{ ]restore=(.*?)(?:, (?:files|bytes|room)=[0-9]+|\}\])`)
)

// errNoData is a packed app from before its runtime had a way to its data.
var errNoData = errors.New("the app has no way to its data")

// askData asks a packed app about its data.
func askData(ctx context.Context, c *adb.Client, serial, pkg string) (appData, error) {
	out, err := c.Content(ctx, serial, "call --uri content://"+pkg+bootstrap.AuthoritySuffix+" --method data")
	if err != nil {
		return appData{}, err
	}
	// An app packed by 0.2 and older knows no such call.
	m, n := dataFiles.FindStringSubmatch(out), dataBytes.FindStringSubmatch(out)
	if m == nil || n == nil {
		return appData{}, errNoData
	}
	d := appData{room: -1}
	d.files, _ = strconv.ParseInt(m[1], 10, 64)
	d.bytes, _ = strconv.ParseInt(n[1], 10, 64)
	if room := bundleRoom.FindStringSubmatch(out); room != nil {
		d.room, _ = strconv.ParseInt(room[1], 10, 64)
	}
	if r := dataRestore.FindStringSubmatch(out); r != nil {
		d.restore = r[1]
	}
	return d, nil
}

// fromApp takes the data a packed app hands out.
func (b *taking) fromApp(ctx context.Context) error {
	serial, pkg := b.device.Serial, b.pkg.Name
	properties, err := b.c.Shell(ctx, serial, "getprop")
	if err != nil {
		return err
	}
	st, err := readState(ctx, b.c, serial, pkg, properties)
	if err != nil {
		return err
	}
	for k, v := range st.device {
		if _, ok := core.Setting(k); ok {
			b.saved.Settings[k] = v
		}
	}
	// Ended first: the files are as they stay, and only what is asked here runs.
	if err := b.c.Stop(ctx, serial, pkg); err != nil {
		return err
	}
	about, err := askData(ctx, b.c, serial, pkg)
	if errors.Is(err, errNoData) {
		return &core.RefreshError{Package: pkg, Why: fmt.Sprintf("%s was packed by arm32on64 %s, which had no way to take data out", b.info.Label, st.facts.Packer)}
	}
	if errors.Is(err, adb.ErrNoProvider) {
		return silentApp(pkg)
	}
	if err != nil {
		return fmt.Errorf("reading the data of %s: %w", pkg, err)
	}
	local := filepath.Join(b.work, "data.zip")
	var unread []string
	for try := 0; ; try++ {
		if err = b.readData(ctx, local, about.bytes, stallTime<<try); err == nil {
			if unread, err = b.w.FromApp(local, func(int64) {}); err == nil {
				break
			}
		}
		// Begun again only as long as nothing of it is in the backup.
		if try+1 == stallTries || b.w.Files > 0 || ctx.Err() != nil || adb.Lost(err) || !errors.Is(err, errStalled) {
			return fmt.Errorf("taking the data of %s: %w", pkg, apk.TempRoom(err))
		}
	}
	if i := slices.Index(unread, unreadEarly); i >= 0 {
		b.miss(missEarly)
		unread = slices.Delete(unread, i, i+1)
	}
	switch n := len(unread); {
	case n == 1:
		b.miss("%s, which the app could not hand out", dataPath(pkg, unread[0]))
	case n > 1:
		b.miss("%s and %d more, which the app could not hand out", dataPath(pkg, unread[0]), n-1)
	}
	return nil
}

// missEarly is what no backup has of an app, packed or not: a phone has a storage of its own for it.
const missEarly = "what the app keeps for the time before the phone is unlocked"

// unreadEarly is how a packed app says that it has something there (AppData.java).
const unreadEarly = "early/"

// dataPath is a file of an app's data by its area, as it is called on the phone.
func dataPath(pkg, name string) string {
	area, rest, _ := strings.Cut(name, "/")
	folder, known := areaFolder(pkg, area)
	if !known {
		return name
	}
	return path.Join(folder, rest)
}

// areaFolder is the folder on the phone that an area of the data is, "" for what the app has beside its other folders.
func areaFolder(pkg, area string) (folder string, known bool) {
	folder, known = map[string]string{"f": "files", "db": "databases", "sp": "shared_prefs", "r": "",
		"ef": "Android/data/" + pkg + "/files", "er": "Android/data/" + pkg}[area]
	return folder, known
}

// readData reads the data a packed app hands out into a file.
func (b *taking) readData(ctx context.Context, local string, total int64, patience time.Duration) error {
	f, err := os.Create(local)
	if err != nil {
		return err
	}
	defer f.Close()
	out := &sink{w: f, report: func(n int64) { b.tell(dataStep, min(n, total), total) }}
	moving, done := out.watch(ctx, patience)
	defer done()
	err = b.c.ExecOut(moving, b.device.Serial, adb.ContentCommand("read --uri content://"+b.pkg.Name+bootstrap.AuthoritySuffix+"/data"), out)
	if err != nil && context.Cause(moving) == errStalled {
		return errStalled
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// sink passes writes through and reports how many bytes have gone, about every MiB.
type sink struct {
	w       io.Writer
	n, told int64
	report  func(int64)
	pulse
}

func (s *sink) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	s.n += int64(n)
	s.moves.Add(1)
	// The first ones too: where somebody had to allow it, they say that it goes on.
	if s.told == 0 || s.n-s.told >= 1<<20 {
		s.told = s.n
		s.report(s.n)
	}
	return n, err
}

// pulse tells a copy that goes on from one that stands still.
type pulse struct {
	moves atomic.Int64 // how often something went, for whoever watches from another goroutine
}

// watch returns a context that ends with errStalled once nothing has gone for the given time, and what ends the watching.
func (c *pulse) watch(ctx context.Context, patience time.Duration) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		// Started anew with each look that finds something gone.
		tick := time.NewTicker(patience / 10)
		defer tick.Stop()
		seen, since := c.moves.Load(), time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if n := c.moves.Load(); n != seen {
				seen, since = n, time.Now()
			} else if time.Since(since) >= patience {
				cancel(errStalled)
				return
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}
