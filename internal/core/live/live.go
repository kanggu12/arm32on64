// Package live is the core.Service that does the real work: it reads and packs app files
// on this computer and talks to devices through adb.
package live

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
	"github.com/kanggu12/arm32on64/internal/runtime"
	"github.com/kanggu12/arm32on64/internal/sign"
)

// now is the clock, a variable so that tests can set it.
var now = time.Now

// Options sets up the service.
type Options struct {
	Version    string // this tool's version, written into packed apps
	RuntimeDir string // a runtime bundle folder; "" for the one built in
	KeyPath    string // the signing key file; "" for the default place
}

// Service is the real service. Its zero value is not ready: use New.
type Service struct {
	opts Options

	mu      sync.Mutex
	adb     *adb.Client     // found on first use
	runtime *runtime.Bundle // loaded on first use
}

// New returns the service. Nothing is looked up until a method needs it, so a command
// that needs no adb works without one.
func New(o Options) *Service {
	// A build without a version says so, rather than showing nothing.
	if o.Version == "" {
		o.Version = "dev"
	}
	return &Service{opts: o}
}

// The service does everything core.Service asks.
var _ core.Service = (*Service)(nil)

// client returns the adb client, finding adb and checking its version on first use.
func (s *Service) client(ctx context.Context) (*adb.Client, error) {
	// The interface may ask from several goroutines at once: adb is looked for once.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.adb == nil {
		c, err := adb.Find()
		if err != nil {
			return nil, err
		}
		// Before any command that would start adb's server: an old adb would replace a
		// newer server another program started.
		if err := c.Check(ctx); err != nil {
			return nil, err
		}
		if err := c.EnsureServer(ctx); err != nil {
			return nil, err
		}
		s.adb = c
	}
	return s.adb, nil
}

// bundle returns the runtime bundle, loading it on first use.
func (s *Service) bundle() (*runtime.Bundle, error) {
	// Loaded once: the embedded bundle is large, and checking it every pack wastes time.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runtime == nil {
		b, err := runtime.Load(s.opts.RuntimeDir)
		if err != nil {
			return nil, err
		}
		s.runtime = b
	}
	return s.runtime, nil
}

// keyPath returns where the signing key lives.
func (s *Service) keyPath() (string, error) {
	// Tests and $ARM32ON64_KEY name their own; otherwise the one in the user's config folder.
	if s.opts.KeyPath != "" {
		return s.opts.KeyPath, nil
	}
	return sign.DefaultPath()
}

// key loads the signing key, making one on first use; made is its file when it was made
// now, and "" otherwise.
func (s *Service) key() (k *sign.Key, made string, err error) {
	p, err := s.keyPath()
	if err != nil {
		return nil, "", err
	}
	// The same key every time: an update must be signed like the app it replaces.
	k, created, err := sign.LoadOrCreate(p)
	if created {
		made = p
	}
	return k, made, err
}

// Devices lists the devices adb sees.
func (s *Service) Devices(ctx context.Context) ([]core.Device, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	return c.Devices(ctx)
}

// Inspect reads an app file.
func (s *Service) Inspect(ctx context.Context, path string) (core.ApkInfo, error) {
	// No runtime or key needed: inspect works before either is set up.
	return apk.Inspect(path)
}

// tempFolder makes a folder for an install's files; whoever asks for it removes it.
func tempFolder() (string, error) {
	work, err := os.MkdirTemp("", "arm32on64-install-")
	if err == nil {
		return work, nil
	}
	// A full disk and a folder that is not there or not for writing get the same cure.
	if full := apk.TempRoom(err); full != err {
		return "", full
	}
	return "", fmt.Errorf("the temporary folder cannot be used: %w", err)
}

// Pack writes a packed copy of an app file.
func (s *Service) Pack(ctx context.Context, opts core.PackOptions, progress func(core.Step)) (core.PackResult, error) {
	in, err := apk.Open(opts.Input)
	if err != nil {
		return core.PackResult{}, err
	}
	defer in.Close()
	// No folder for the APKs: pack keeps only the file the person asked for.
	res, err := s.pack(ctx, opts, in, progress, "")
	return res.PackResult, err
}

// Plan says what Pack would do, with the runtime and the key Pack would use; without a
// key yet, it says one is made on the first pack rather than making it.
func (s *Service) Plan(ctx context.Context, opts core.PackOptions) (core.PackPlan, error) {
	b, err := s.bundle()
	if err != nil {
		return core.PackPlan{}, err
	}
	var k *sign.Key
	p, err := s.keyPath()
	if err != nil {
		return core.PackPlan{}, err
	}
	// Loaded only when it is there: a plan changes nothing on the computer.
	there, err := sign.Exists(p)
	if err != nil {
		return core.PackPlan{}, err
	}
	if there {
		if k, _, err = s.key(); err != nil {
			return core.PackPlan{}, err
		}
	}
	return pack.Preview(ctx, pack.Options{PackOptions: opts, Runtime: b, Key: k, Version: s.opts.Version})
}

// pack packs the opened app file in with the runtime and key, keeping the signed APKs in
// workDir when given; with that and no output asked for, they are all it makes.
func (s *Service) pack(ctx context.Context, opts core.PackOptions, in *apk.Input, progress func(core.Step), workDir string) (pack.Result, error) {
	// The runtime first, and the app file was opened: a broken bundle or a file that is not
	// an app is found before a key is made, so a new key is reported with the app it signed.
	b, err := s.bundle()
	if err != nil {
		return pack.Result{}, err
	}
	k, made, err := s.key()
	if err != nil {
		return pack.Result{}, err
	}
	res, err := pack.Pack(ctx, pack.Options{PackOptions: opts, Runtime: b, Key: k, Version: s.opts.Version,
		Progress: progress, WorkDir: workDir, APKsOnly: workDir != "" && opts.Output == "", In: in})
	// Said once, with the first app signed: whoever loses the key cannot update the apps.
	res.NewKey = made
	return res, err
}

// device returns a device adb may talk to.
func (s *Service) device(ctx context.Context, c *adb.Client, serial string) (core.Device, error) {
	// Asked fresh each time: a phone can be unplugged between two commands.
	devices, err := c.Devices(ctx)
	if err != nil {
		return core.Device{}, err
	}
	for _, d := range devices {
		if d.Serial != serial {
			continue
		}
		// Each state adb knows gets the step that gets it ready.
		if why := core.NotReady(d); why != "" {
			return d, errors.New(why)
		}
		return d, nil
	}
	return core.Device{}, fmt.Errorf("adb sees no device %s: connect it, or pick one that `arm32on64 devices` lists", serial)
}

// hostABI is the 64-bit ABI to pack for, the one Devices names (core.PackABIFor). An
// x86_64 emulator gets an x86_64 test build, which leaves the 32-bit folders out.
func hostABI(d core.Device) (string, error) {
	// Said before packing, which Android's own refusal would come after.
	if d.SDK < bootstrap.MinSDK {
		return "", fmt.Errorf("%s has Android %s, and every phone before Android 7 runs 32-bit apps itself: install the original app with --as-is",
			d.Serial, d.Android)
	}
	if d.PackABI != "" {
		return d.PackABI, nil
	}
	// A 32-bit phone runs the app's own code: the app needs nothing from arm32on64 there.
	return "", fmt.Errorf("%s is a 32-bit device (it runs %s): install the original app on it as it is",
		d.Serial, strings.Join(d.ABIs, ", "))
}

// Install packs an app file and installs it with its expansion files.
func (s *Service) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	c, err := s.client(ctx)
	if err != nil {
		return core.InstallResult{}, err
	}
	d, err := s.device(ctx, c, serial)
	if err != nil {
		return core.InstallResult{}, err
	}
	// Opened once for the whole install: a bundle's compressed APKs are unpacked when it is
	// opened, and packing and the copy of the expansion files read the same.
	step(progress, "Reading", 0, 0)
	in, err := apk.Open(opts.Input)
	if err != nil {
		return core.InstallResult{}, err
	}
	defer in.Close()
	if opts.AsIs {
		return s.installAsIs(ctx, c, serial, in, progress)
	}
	// Packed for the device at hand, unless --host-abi chose.
	if opts.HostABI == "" {
		if opts.HostABI, err = hostABI(d); err != nil {
			return core.InstallResult{}, err
		}
	}
	// The packed APKs as separate files, for the install; removed after.
	work, err := tempFolder()
	if err != nil {
		return core.InstallResult{}, err
	}
	defer os.RemoveAll(work)
	res, err := s.pack(ctx, opts, in, progress, work)
	// A key made on the way is told with every failure below: no later pack tells it again.
	failed := core.InstallResult{Pack: core.PackResult{NewKey: res.NewKey}}
	if err != nil {
		return failed, err
	}
	pkg := res.Info.Package
	// Asked before installing: afterwards the app is there either way.
	updated, err := c.Installed(ctx, serial, pkg)
	if err != nil {
		return failed, err
	}
	// No total: adb does not say how far an install is.
	step(progress, "Installing", 0, 0)
	// One install-multiple for a bundle: Android takes its parts together or not at all.
	if err := installTelling(ctx, c, serial, res.APKs, progress); err != nil {
		return failed, otherKey(ctx, c, serial, pkg, err)
	}
	step(progress, "Installing", 1, 1)
	out := core.InstallResult{Pack: res.PackResult, Serial: serial, Updated: updated}
	// An update leaves the permissions as the person has set them since.
	if !updated {
		if base, err := apk.OpenPart(res.APKs[0]); err == nil {
			out.Storage = grantStorage(ctx, c, serial, base.Base().Info)
			base.Close()
		}
	}
	// After the install: the provider that takes them is part of the new app.
	obbs, err := s.pushOBBs(ctx, c, serial, pkg, in, work, progress)
	// The ones copied before a failure are still reported.
	out.OBBs = obbs
	return out, err
}

// otherKey says what is in the way when Android refuses a packed app for its key: the
// original app, which no key of this computer updates, or one packed with another key,
// which the key it was packed with does. Other errors pass as they are.
func otherKey(ctx context.Context, c *adb.Client, serial, pkg string, err error) error {
	var ie *adb.InstallError
	if !errors.As(err, &ie) || ie.Code != adb.OtherKey {
		return err
	}
	// A packed app has the bootstrap's provider; what has none came from somewhere else.
	pkgs, lerr := packedPackages(ctx, c, serial)
	if lerr != nil {
		// Not known: the refusal as the device gave it.
		return err
	}
	if contains(pkgs, pkg) {
		return &adb.InstallError{Code: ie.Code, Say: "the app is installed already, packed with another key: import the key it was packed with " +
			"(arm32on64 key import), or uninstall it first (its data goes with it)"}
	}
	return &adb.InstallError{Code: ie.Code, Say: "the original app is installed, and Android updates an app only with one signed by the same key: " +
		"uninstall it first (its data goes with it)"}
}

// installAsIs installs an app file unchanged, with its expansion files: for an app that
// needs no packing. Without the bootstrap, expansion files go where the shell may write
// them.
func (s *Service) installAsIs(ctx context.Context, c *adb.Client, serial string, in *apk.Input, progress func(core.Step)) (core.InstallResult, error) {
	input := in.Path
	// A bundle's APKs as files for install-multiple; removed after.
	work, err := tempFolder()
	if err != nil {
		return core.InstallResult{}, err
	}
	defer os.RemoveAll(work)
	apks, err := in.APKFiles(work)
	if err != nil {
		return core.InstallResult{}, apk.TempRoom(apk.Damaged(input, err))
	}
	info := in.Info()
	updated, err := c.Installed(ctx, serial, info.Package)
	if err != nil {
		return core.InstallResult{}, err
	}
	step(progress, "Installing", 0, 0)
	if err := installTelling(ctx, c, serial, apks, progress); err != nil {
		return core.InstallResult{}, err
	}
	step(progress, "Installing", 1, 1)
	out := core.InstallResult{Pack: core.PackResult{Info: info, Changes: []string{"installed as it is, without packing"}},
		Serial: serial, Updated: updated}
	if !updated {
		out.Storage = grantStorage(ctx, c, serial, in.Base().Info)
	}
	out.OBBs, err = s.pushOBBs(ctx, c, serial, info.Package, in, work, progress)
	return out, err
}

// grantStorage gives a packed app from before Android 6 the shared storage it asks for, and
// reports whether it has it. Android gave it with the install, and such an app may unpack
// its data there before anyone can answer a question. The bootstrap asks for the rest on
// the app's first screen, and for this too where the device does not let adb give it.
func grantStorage(ctx context.Context, c *adb.Client, serial string, info axml.Info) bool {
	// Only an app whose target was raised from below 23 lost its permissions by it.
	if made, err := strconv.Atoi(info.MetaData[apk.TargetKey]); err != nil || made >= 23 {
		return false
	}
	const read, write = "android.permission.READ_EXTERNAL_STORAGE", "android.permission.WRITE_EXTERNAL_STORAGE"
	writes := slices.Contains(info.Permissions, write)
	if !writes && !slices.Contains(info.Permissions, read) {
		return false
	}
	// Android counts an app that writes there as one that reads there too.
	given := c.Grant(ctx, serial, info.Package, read)
	if writes {
		given = c.Grant(ctx, serial, info.Package, write) && given
	}
	return given
}

// step reports progress when someone listens.
// playProtectAsks is what Google Play Protect's question looks like to the person, and how they let the app in: it
// holds back an app built for an Android more than two versions older than the device's, as a packed app is
// (raisetarget raises the target SDK only as far as Android requires), and an install over USB waits for the answer.
const playProtectAsks = "Google Play Protect asks about the app on the device: choose More details, then Install anyway"

// installTelling installs as Install does, and tells through progress when the device holds the install back with a
// question to the person: they may be looking at the screen of the computer and not at the phone.
func installTelling(ctx context.Context, c *adb.Client, serial string, apks []string, progress func(core.Step)) error {
	done := make(chan error, 1)
	go func() { done <- c.Install(ctx, serial, apks) }()
	// A look every two seconds: the question comes after the copy, and a look costs one short command.
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-tick.C:
			if !deviceAsks(ctx, c, serial) {
				continue
			}
			if progress != nil {
				progress(core.Step{Name: "Installing", Asks: playProtectAsks})
			}
			// Told once; the install itself says how it ended.
			tick.Stop()
		}
	}
}

// deviceAsks reports whether the window in front on the device is Google Play Protect's question about an install.
func deviceAsks(ctx context.Context, c *adb.Client, serial string) bool {
	out, err := c.Shell(ctx, serial, "dumpsys window | grep mCurrentFocus")
	// The Play Store's app shows it, in an activity of its own whose name has stayed the same over its versions.
	return err == nil && strings.Contains(out, "com.android.vending/") && strings.Contains(strings.ToLower(out), "protect")
}

func step(progress func(core.Step), name string, done, total int64) {
	// Tests and programs may pass no listener.
	if progress != nil {
		progress(core.Step{Name: name, Done: done, Total: total})
	}
}

// stepBytes reports the progress of a copy, counted in bytes, when someone listens.
func stepBytes(progress func(core.Step), name string, done, total int64) {
	if progress != nil {
		progress(core.Step{Name: name, Done: done, Total: total, Bytes: true})
	}
}

// pushOBBs copies the app's expansion files to its folder, /sdcard/Android/obb/<package>/.
// Android 11 and later keep that folder from the shell, so the file goes through the
// app's bootstrap provider; older Android takes a plain copy.
func (s *Service) pushOBBs(ctx context.Context, c *adb.Client, serial, pkg string, in *apk.Input, work string, progress func(core.Step)) ([]string, error) {
	// The original input: expansion files are not part of the packed APKs.
	input := in.Path
	if len(in.OBBs) == 0 {
		return nil, nil
	}
	// Progress in bytes, not files: expansion files can be gigabytes each, and one of them
	// is often most of the wait.
	const name = "Copying expansion files"
	var total, sent int64
	for _, o := range in.OBBs {
		total += o.Size
	}
	stepBytes(progress, name, 0, total)
	var done []string
	for _, o := range in.OBBs {
		// Each file's bytes as they go, on top of the files before it.
		before := sent
		if err := pushOBB(ctx, c, serial, pkg, work, o, func(n int64) { stepBytes(progress, name, before+n, total) }); err != nil {
			return done, apk.Damaged(input, err)
		}
		sent += o.Size
		stepBytes(progress, name, sent, total)
		done = append(done, o.Name)
	}
	return done, nil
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
func pushOBB(ctx context.Context, c *adb.Client, serial, pkg, work string, o apk.OBB, sent func(int64)) error {
	// Read straight from the bundle when it is in one: expansion files can be gigabytes,
	// and a copy on this computer would need as much room again.
	rc, err := o.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	base := "content://" + pkg + bootstrap.AuthoritySuffix
	// The file goes in on stdin: exec-in passes the bytes as they are, counted on the way.
	in := &counter{r: rc, report: sent}
	// The name goes as in a URI, which is plain ASCII, whatever the device's shell and this computer's make of other
	// letters.
	out, viaProvider := c.ExecIn(ctx, serial, adb.ContentCommand("write --uri "+adb.Quote(base+"/obb/"+url.PathEscape(o.Name))), in)
	// Stopped by the person: no other way of copying is tried.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// A file that cannot be read stops here: no other way of copying it reads more.
	if in.err != nil {
		return fmt.Errorf("reading %s: %w", o.Name, in.err)
	}
	if viaProvider == nil {
		// exec-in reports no exit status, and may return before the device has written
		// the last bytes: the copy counts when the app lists the file with its whole
		// size, within a few seconds.
		for try := 0; try < 20; try++ {
			files, err := providerFiles(ctx, c, serial, base+"/obb")
			if err == nil && files[o.Name] == o.Size {
				return nil
			}
			// exec-in ends without a word when the device goes: this is where it shows.
			if adb.Lost(err) {
				return lostCopying(o.Name)
			}
			// An app installed as it is has no provider, which waiting does not change.
			if errors.Is(err, adb.ErrNoProvider) {
				viaProvider = err
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
		if viaProvider == nil {
			viaProvider = fmt.Errorf("it did not list the file: %s", strings.TrimSpace(out))
		}
	}
	if adb.Lost(viaProvider) {
		return lostCopying(o.Name)
	}
	// Android 10 and older: the shell may write the folder itself. Android 11 and later keep
	// it from the shell (a folder is made there, a file is refused), and only the app may.
	dir := "/sdcard/Android/obb/" + pkg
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
	if err := c.Push(ctx, serial, local, dir+"/"+o.Name); err != nil {
		// The folder made, the file refused: Android 11 and later.
		if strings.Contains(err.Error(), "Permission denied") {
			return refused()
		}
		return fmt.Errorf("copying %s: %w", o.Name, err)
	}
	return nil
}

// lostCopying says the device went away during an expansion file's copy. The app is
// installed by then: installing it again keeps its data, and copies what is missing.
func lostCopying(name string) error {
	return fmt.Errorf("the connection to the device was lost while copying %s: connect it again, then install again", name)
}

// providerFiles lists files through the bootstrap provider's query: name to size.
func providerFiles(ctx context.Context, c *adb.Client, serial, uri string) (map[string]int64, error) {
	// The size is the last column, so a name with ", " in it is read whole.
	rows, err := providerRows(ctx, c, serial, uri, "name", "size")
	if err != nil {
		return nil, err
	}
	files := map[string]int64{}
	for _, r := range rows {
		// A size that is not a number is a row this version cannot use.
		if n, err := strconv.ParseInt(r["size"], 10, 64); err == nil {
			files[r["name"]] = n
		}
	}
	return files, nil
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

// Start opens an app's launcher activity, and says so when the app ends at once.
func (s *Service) Start(ctx context.Context, serial, pkg string) error {
	c, err := s.client(ctx)
	if err != nil {
		return err
	}
	// A device that is not ready says why, rather than calling the app not installed.
	if _, err := s.device(ctx, c, serial); err != nil {
		return err
	}
	since, timeErr := c.Now(ctx, serial)
	if err := c.Start(ctx, serial, pkg); err != nil {
		return err
	}
	// Without the device's time there is nothing to look from; the app was started all the same.
	if timeErr != nil {
		return nil
	}
	ended, err := c.EndedAtOnce(ctx, serial, pkg, since)
	// Only the person stopping the look, or the device leaving, is worth an error.
	if err != nil && (ctx.Err() != nil || adb.Lost(err)) {
		return err
	}
	if ended {
		return fmt.Errorf("%s stopped right after it started: `arm32on64 report %s` collects what its log says", pkg, pkg)
	}
	return nil
}

// KeyInfo describes the signing key, without making one.
func (s *Service) KeyInfo(ctx context.Context) (core.KeyInfo, error) {
	p, err := s.keyPath()
	if err != nil {
		return core.KeyInfo{}, err
	}
	info := core.KeyInfo{Path: p}
	if there, err := sign.Exists(p); err != nil || !there {
		return info, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return info, err
	}
	k, _, err := sign.LoadOrCreate(p)
	if err != nil {
		return info, err
	}
	info.Exists = true
	info.Fingerprint = k.Fingerprint()
	info.Algorithm = fmt.Sprintf("RSA %d", k.Private.N.BitLen())
	// The file's time: when the key was made or imported.
	info.Created = st.ModTime().UTC().Truncate(time.Second)
	return info, nil
}

// ExportKey writes the key, sealed with a password. A key is made first if there is none,
// so that it can be kept before the first app is packed.
func (s *Service) ExportKey(ctx context.Context, path, password string) error {
	k, _, err := s.key()
	if err != nil {
		return err
	}
	return k.Export(path, password)
}

// ImportKey makes the exported key at path this computer's key, and returns where the one
// it replaced is kept.
func (s *Service) ImportKey(ctx context.Context, path, password string) (string, error) {
	dest, err := s.keyPath()
	if err != nil {
		return "", err
	}
	_, old, err := sign.Import(path, password, dest)
	return old, err
}
