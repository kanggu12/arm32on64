// Package live is the core.Service that does the real work: it reads and packs app files
// on this computer and talks to devices through adb.
package live

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/apksig"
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

// keyThere loads the signing key when there is one, and returns nil when there is none yet.
func (s *Service) keyThere() (*sign.Key, error) {
	p, err := s.keyPath()
	if err != nil {
		return nil, err
	}
	if there, err := sign.Exists(p); err != nil || !there {
		return nil, err
	}
	k, _, err := s.key()
	return k, err
}

// Devices lists the devices adb sees, and tells got of them as they answer.
func (s *Service) Devices(ctx context.Context, got func([]core.Device)) ([]core.Device, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	return c.Devices(ctx, got)
}

// Inspect reads an app file, with whether it needs Vulkan, which inspect and the choice of an app to pack show.
func (s *Service) Inspect(ctx context.Context, path string) (core.ApkInfo, error) {
	// No runtime or key needed: inspect works before either is set up.
	return apk.InspectWithVulkan(path)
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
	// No folder for the APKs: pack keeps only the file the person asked for. No phone says which certificate: the files
	// do.
	res, err := s.pack(ctx, opts, in, progress, "", signing{})
	return res.PackResult, err
}

// Plan says what Pack would do, with the runtime and the key Pack would use; without a
// key yet, it says one is made on the first pack rather than making it.
func (s *Service) Plan(ctx context.Context, opts core.PackOptions) (core.PackPlan, error) {
	b, err := s.bundle()
	if err != nil {
		return core.PackPlan{}, err
	}
	// Loaded only when it is there: a plan changes nothing on the computer.
	k, err := s.keyThere()
	if err != nil {
		return core.PackPlan{}, err
	}
	// For a device, signed as Install would sign it there.
	var how signing
	if opts.Device != "" {
		c, err := s.client(ctx)
		if err != nil {
			return core.PackPlan{}, err
		}
		d, err := s.device(ctx, c, opts.Device)
		if err != nil {
			return core.PackPlan{}, err
		}
		in, err := apk.Open(opts.Input)
		if err != nil {
			return core.PackPlan{}, err
		}
		pkg := in.Base().Info.Package
		in.Close()
		if how, err = s.signingFor(ctx, c, d, pkg); err != nil {
			return core.PackPlan{}, err
		}
	}
	return pack.Preview(ctx, pack.Options{PackOptions: opts, Runtime: b, Key: k, Cert: how.cert, CertWhy: how.why, Version: s.opts.Version})
}

// signing is which of the key's certificates an app is signed with, and why (pack.Options).
type signing struct {
	cert pack.Cert
	why  string
	// fromPhone says the APKs are those of the app on a phone (pack.Options.FromPhone).
	fromPhone bool
}

// pack packs the opened app file in with the runtime and key, keeping the signed APKs in
// workDir when given; with that and no output asked for, they are all it makes.
func (s *Service) pack(ctx context.Context, opts core.PackOptions, in *apk.Input, progress func(core.Step), workDir string, how signing) (pack.Result, error) {
	b, err := s.bundle()
	if err != nil {
		return pack.Result{}, err
	}
	k, err := s.keyThere()
	if err != nil {
		return pack.Result{}, err
	}
	// The first key's file, once the app has passed every check and is to be signed.
	made := ""
	makeKey := func() (k *sign.Key, err error) {
		k, made, err = s.key()
		return k, err
	}
	res, err := pack.Pack(ctx, pack.Options{PackOptions: opts, Runtime: b, Key: k, Cert: how.cert, CertWhy: how.why, FromPhone: how.fromPhone, MakeKey: makeKey,
		Version: s.opts.Version, Progress: progress, WorkDir: workDir, APKsOnly: workDir != "" && opts.Output == "", In: in})
	// Said once, with the first app signed: whoever loses the key cannot update the apps.
	res.NewKey = made
	return res, err
}

// device returns a device adb may talk to.
func (s *Service) device(ctx context.Context, c *adb.Client, serial string) (core.Device, error) {
	// Asked fresh each time: a phone can be unplugged between two commands.
	d, ok, err := c.Device(ctx, serial)
	if err != nil {
		return core.Device{}, err
	}
	if !ok {
		return core.Device{}, fmt.Errorf("adb sees no device %s: connect it, or pick another one", serial)
	}
	// Each state gets the step that gets it ready.
	if why := core.NotReady(d); why != "" {
		return d, errors.New(why)
	}
	return d, nil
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
	// The app of that package on the device, for any of its users, if there is one: what it was packed from, and how it
	// is signed.
	p, there, err := c.PackageOnDevice(ctx, d.Serial, in.Base().Info.Package)
	if err != nil {
		return core.InstallResult{}, err
	}
	// Someone else's copy of the app on the device would get its data: said before anything is done.
	if there && !opts.OtherPublisher {
		if err := s.samePublisher(ctx, c, d, p, in, opts.Input); err != nil {
			return core.InstallResult{}, err
		}
	}
	// Signed as the app on the device is, so that it updates it and keeps its data.
	how, err := s.signingWith(ctx, c, d, p, there, progress)
	if err != nil {
		return core.InstallResult{}, err
	}
	res, err := s.pack(ctx, opts, in, progress, work, how)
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
	if err := roomForOBBs(ctx, c, serial, pkg, in.OBBs); err != nil {
		return failed, err
	}
	// One install-multiple for a bundle: Android takes its parts together or not at all.
	if err := installTelling(ctx, c, serial, res.APKs, updated, progress); err != nil {
		return failed, takenProvider(ctx, c, serial, pkg, otherKey(ctx, c, serial, pkg, err))
	}
	step(progress, "Installing", 1, 1)
	out := core.InstallResult{Pack: res.PackResult, Serial: serial, Updated: updated}
	out.Shadowed = shadowed(ctx, c, serial, pkg, opts.Settings, updated)
	// An update leaves the permissions as the person has set them since.
	if !updated {
		if base, err := apk.OpenPart(res.APKs[0]); err == nil {
			out.Storage = grantStorage(ctx, c, serial, base.Base().Info)
			base.Close()
		}
	}
	// After the install: the provider that takes them is part of the new app.
	// The ones copied before a failure are still reported.
	out.OBBs, out.OBBsKept, err = s.pushOBBs(ctx, c, serial, pkg, in, work, updated, progress)
	return out, err
}

// signingFor is the certificate a plan says an app is signed with for a device: the key's own, shared one where the
// device says that an app that an arm32on64 before 0.4.1 packed with this key is there, and one of the app's own
// otherwise. The install itself checks what the device says (signingWith).
func (s *Service) signingFor(ctx context.Context, c *adb.Client, d core.Device, pkg string) (signing, error) {
	p, there, err := c.PackageOnDevice(ctx, d.Serial, pkg)
	if err != nil {
		return signing{cert: pack.CertOwn}, err
	}
	k, err := s.keyThere()
	if err != nil || k == nil || !there {
		return signing{cert: pack.CertOwn}, err
	}
	if len(p.Signatures) == 1 && p.Signatures[0] == adb.SignatureHash(k.Cert.Raw) {
		return signing{cert: pack.CertShared, why: "the app on " + d.Serial + " has it"}, nil
	}
	return signing{cert: pack.CertOwn}, nil
}

// signingWith is the certificate an app is signed with for a device: the key's own, shared one where an app that an
// arm32on64 before 0.4.1 packed with this key is there, and one of the app's own otherwise, for a new app and an update
// of one packed since. p is what the package manager said of the app, and there whether any user has it. What dumpsys
// says of a certificate is a hash anybody can work out from the certificate, which is in every app packed with it: the
// shared one is taken only when the app's APK on the device is of that package and signed by the key in it, as Android
// checks a signature. progress hears of the reading.
func (s *Service) signingWith(ctx context.Context, c *adb.Client, d core.Device, p adb.Package, there bool,
	progress func(core.Step)) (signing, error) {
	own := signing{cert: pack.CertOwn}
	k, err := s.keyThere()
	// No key yet: nothing on the device can be signed with it.
	if err != nil || k == nil || !there {
		return own, err
	}
	pkg := p.Name
	// What the package manager says rules out the shared certificate where it names another one.
	if len(p.Signatures) > 0 && (len(p.Signatures) != 1 || p.Signatures[0] != adb.SignatureHash(k.Cert.Raw)) {
		return own, nil
	}
	ok, err := s.sharedOnDevice(ctx, c, d, pkg, k, progress)
	if err != nil {
		return own, err
	}
	if ok {
		return signing{cert: pack.CertShared, why: "the app on " + d.Serial + " has it"}, nil
	}
	return own, nil
}

// sharedOnDevice reports whether the base APK of an app on a device is of that package and signed by k with its own,
// shared certificate, every byte of it, as Android checks it: the APK is read through, into the temporary folder.
func (s *Service) sharedOnDevice(ctx context.Context, c *adb.Client, d core.Device, pkg string, k *sign.Key, progress func(core.Step)) (bool, error) {
	apks, err := c.APKs(ctx, d.Serial, pkg)
	if err != nil || len(apks) == 0 {
		// Gone, or nothing to read: no certificate to keep.
		if ctx.Err() != nil || adb.Lost(err) {
			return false, err
		}
		return false, nil
	}
	work, err := tempFolder()
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(work)
	local := filepath.Join(work, "installed.apk")
	if err := c.ReadFile(ctx, d.Serial, d.SDK, apks[0], work, func(r io.Reader) error {
		f, err := os.Create(local)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := io.Copy(f, &counter{r: r, report: func(n int64) {
			if progress != nil {
				progress(core.Step{Name: "Reading", Done: n, Total: apks[0].Size, Bytes: true})
			}
		}}); err != nil {
			return err
		}
		return f.Close()
	}); err != nil {
		if ctx.Err() != nil || adb.Lost(err) {
			return false, err
		}
		return false, fmt.Errorf("reading %s on %s: %w", pkg, d.Serial, apk.TempRoom(err))
	}
	in, err := apk.OpenPart(local)
	if err != nil {
		// Not an APK at all: no certificate to keep.
		return false, nil
	}
	defer in.Close()
	signer, err := in.Signer(ctx)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return err == nil && in.Base().Info.Package == pkg && len(signer.Certs) == 1 && k.Shared(signer.Certs[0]), nil
}

// samePublisher refuses an app file that would go over a packed app made from another publisher's app: an app packed
// since 0.4.1 keeps who signed the app it was packed from, and the file has to say the same, as Android would see it had
// neither been packed. An app packed before keeps nothing, and takes any update, as it did. p is the app on the device,
// and file the app file's name.
func (s *Service) samePublisher(ctx context.Context, c *adb.Client, d core.Device, p adb.Package, in *apk.Input, file string) error {
	pkg := p.Name
	// What its packing kept, in its library folder, which the shell may read on every Android.
	out, readErr := c.Shell(ctx, d.Serial, "cat "+adb.Quote(p.CodePath)+"/lib/*/"+pack.SettingsLib)
	if ctx.Err() != nil || adb.Lost(readErr) {
		return readErr
	}
	k, err := s.keyThere()
	if err != nil {
		return err
	}
	facts, _ := pack.ParseSettingsFile([]byte(out))
	installed, kept := apksig.ParseRecord(facts.Signer, facts.Lineage)
	if readErr != nil || strings.TrimSpace(out) == "" {
		// Nothing there to read. An app with a certificate of its own was packed since 0.4.1, and kept whose app it was
		// packed from: its APK is gone, as after an uninstall that kept its data, which goes to whatever is installed now.
		if !ownOnDevice(p, k) {
			return nil
		}
		next, err := pack.Origin(ctx, in, k)
		if err != nil {
			return apk.Damaged(file, err)
		}
		there := "was packed by arm32on64 0.4.1 or later, and what it kept of whose app it was packed from cannot be read there"
		// The package manager knows it, and no longer lists it for the user: uninstalled with its data kept.
		if listed, err := c.Installed(ctx, d.Serial, pkg); err == nil && !listed {
			there = "was uninstalled with its data kept, and nothing there says any more whose app it was packed from"
		} else if ctx.Err() != nil || adb.Lost(err) {
			return err
		}
		return &core.PublisherError{Package: pkg, Serial: d.Serial, There: there, File: filepath.Base(file), Says: next.Says, Unsure: true}
	}
	// Not packed, which Android itself keeps from other publishers, or packed before such words were kept.
	if !kept {
		return nil
	}
	next, err := pack.Origin(ctx, in, k)
	if err != nil {
		return apk.Damaged(file, err)
	}
	// The same publisher's app; or the person's own app from their phone, packed before such words were kept and refreshed
	// since, which only their key signs.
	if next.Known && installed.Takes(next.Record) || next.Phone {
		return nil
	}
	there := "was packed from an app that is not signed"
	if installed.Signed() {
		there = "was packed from an app signed by " + installed.Short()
	}
	return &core.PublisherError{Package: pkg, Serial: d.Serial, There: there, File: filepath.Base(file), Says: next.Says, Unsure: !next.Known}
}

// ownOnDevice reports whether the package manager says that an app is signed with the certificate k makes for it, which
// only a pack since 0.4.1 gives.
func ownOnDevice(p adb.Package, k *sign.Key) bool {
	if k == nil {
		return false
	}
	own, err := k.ForPackage(p.Name)
	return err == nil && slices.Contains(p.Signatures, adb.SignatureHash(own.Cert.Raw))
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

// takenProvider names the app that has the name of the bootstrap's provider, when Android refuses a packed app for a
// provider's name: any app may give one of its own that name first, and no packed app of that package installs while it
// does. Other errors pass as they are.
func takenProvider(ctx context.Context, c *adb.Client, serial, pkg string, err error) error {
	var ie *adb.InstallError
	if !errors.As(err, &ie) || ie.Code != adb.ConflictingProvider {
		return err
	}
	out, derr := c.Shell(ctx, serial, "dumpsys package providers")
	if derr != nil {
		return err
	}
	// "  [org.example.game.arm32on64]:" and under it "    Provider{6768d29 org.example.other/org.example.other.Files}".
	// Either of the packed app's two providers.
	holder, authority := "", ""
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	for _, name := range []string{pkg + bootstrap.AuthoritySuffix, pkg + bootstrap.OwnerSuffix} {
		for i, l := range lines {
			if strings.TrimSpace(l) == "["+name+"]:" && i+1 < len(lines) {
				if m := providerHolder.FindStringSubmatch(lines[i+1]); m != nil && m[1] != pkg {
					holder, authority = m[1], name
				}
			}
		}
	}
	// The app itself, as Android words a conflict of another of its providers, or nobody: Android's words.
	if holder == "" || holder == pkg {
		return err
	}
	return &adb.InstallError{Code: ie.Code, Say: fmt.Sprintf("%s on the device has a content provider named %s, which is the name of the packed app's own: "+
		"uninstall %s first (its data goes with it)", holder, authority, holder)}
}

// providerHolder finds the package in a provider's line of `dumpsys package providers`.
var providerHolder = regexp.MustCompile(`^\s*Provider\{[0-9a-f]+ ([A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z0-9_]+)+)/`)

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
	if err := roomForOBBs(ctx, c, serial, info.Package, in.OBBs); err != nil {
		return core.InstallResult{}, err
	}
	if err := installTelling(ctx, c, serial, apks, updated, progress); err != nil {
		return core.InstallResult{}, err
	}
	step(progress, "Installing", 1, 1)
	out := core.InstallResult{Pack: core.PackResult{Info: info, Changes: []string{"installed as it is, without packing"}},
		Serial: serial, Updated: updated}
	if line := info.LeftOut(); line != "" {
		out.Pack.Changes = append(out.Pack.Changes, line)
	}
	if !updated {
		out.Storage = grantStorage(ctx, c, serial, in.Base().Info)
	}
	out.OBBs, out.OBBsKept, err = s.pushOBBs(ctx, c, serial, info.Package, in, work, updated, progress)
	return out, err
}

// What an app asks for to use the shared storage.
const readStorage, writeStorage = "android.permission.READ_EXTERNAL_STORAGE", "android.permission.WRITE_EXTERNAL_STORAGE"

// grantStorage gives a packed app from before Android 6 the shared storage it asks for, and
// reports whether it has it. Android gave it with the install, and such an app may unpack
// its data there before anyone can answer a question. The bootstrap asks for the rest on
// the app's first screen, and for this too where the device does not let adb give it.
func grantStorage(ctx context.Context, c *adb.Client, serial string, info axml.Info) bool {
	// Only an app whose target was raised from below 23 lost its permissions by it.
	if made, err := strconv.Atoi(info.MetaData[apk.TargetKey]); err != nil || made >= 23 {
		return false
	}
	writes := slices.Contains(info.Permissions, writeStorage)
	if !writes && !slices.Contains(info.Permissions, readStorage) {
		return false
	}
	// Android counts an app that writes there as one that reads there too.
	given := c.Grant(ctx, serial, info.Package, readStorage)
	if writes {
		given = c.Grant(ctx, serial, info.Package, writeStorage) && given
	}
	return given
}

// playProtectAsks is what Google Play Protect's question looks like to the person, and how they let the app in: it
// holds back an app built for an Android more than two versions older than the device's, as a packed app is
// (raisetarget raises the target SDK only as far as Android requires), and an install over USB waits for the answer.
const playProtectAsks = "Google Play Protect asks about the app on the device: choose More details, then Install anyway"

// installTelling installs as Install does, and tells through progress when the device holds the install back with a
// question to the person: they may be looking at the screen of the computer and not at the phone. updating says that the
// app is there already.
func installTelling(ctx context.Context, c *adb.Client, serial string, apks []string, updating bool, progress func(core.Step)) error {
	done := make(chan error, 1)
	go func() { done <- c.Install(ctx, serial, apks) }()
	// A look every two seconds: the question comes after the copy, and a look costs one short command.
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return roomToInstall(ctx, c, serial, installSize(apks, updating), err)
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

// installReserve is the most that Android keeps free of the storage of apps, which no install may take: 5% of it, at most
// 500 MB (StorageManager.getStorageLowBytes).
const installReserve, reservePercent = 500 << 20, 5

// installSize is about the room that installing APKs takes on a device: the files, the libraries Android unpacks from
// them, what it compiles of their code, and for an update the app that is there until the new one has taken its place.
func installSize(apks []string, updating bool) int64 {
	var n int64
	for _, f := range apks {
		if st, err := os.Stat(f); err == nil {
			n += st.Size()
		}
		// Unpacked: all of them, as the device's own ABIs are not known here.
		if z, err := zip.OpenReader(f); err == nil {
			for _, e := range z.File {
				if strings.HasPrefix(e.Name, "lib/") {
					n += int64(e.UncompressedSize64)
				}
			}
			z.Close()
		}
	}
	if updating {
		n *= 2
	}
	// What Android compiles of the code is a part of the rest, a tenth at most for an app with native code.
	return n + n/10
}

// roomToInstall says how much room an install that found none on the device lacks, when it would take need bytes there;
// other errors pass as they are.
func roomToInstall(ctx context.Context, c *adb.Client, serial string, need int64, err error) error {
	var ie *adb.InstallError
	if !errors.As(err, &ie) || ie.Say != adb.OutOfStorage {
		return err
	}
	// "/dev/block/dm-45 10167132 2197908 7821768 22% /data": the size, then what is free, as the third from the end.
	out, derr := c.Shell(ctx, serial, "df -k /data")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	df := strings.Fields(lines[len(lines)-1])
	if derr != nil || len(df) < 6 {
		return err
	}
	size, serr := strconv.ParseInt(df[len(df)-5], 10, 64)
	free, ferr := strconv.ParseInt(df[len(df)-3], 10, 64)
	if serr != nil || ferr != nil {
		return err
	}
	size, free = size<<10, free<<10
	reserve := min(size*reservePercent/100, installReserve)
	mb := func(n int64) int64 { return (n + 1<<20 - 1) >> 20 }
	if lack := need + reserve - free; lack > 0 {
		return &adb.InstallError{Code: ie.Code, Say: fmt.Sprintf("%s: the app takes about %d MB there, and Android keeps %d MB of it free: free %d MB more, then install again",
			ie.Say, mb(need), mb(reserve), mb(lack))}
	}
	// By the numbers it fits: what else takes the room, Android knows.
	return &adb.InstallError{Code: ie.Code, Say: fmt.Sprintf("%s, with %d MB free: free some more, then install again", ie.Say, free>>20)}
}

// deviceAsks reports whether the window in front on the device is Google Play Protect's question about an install.
func deviceAsks(ctx context.Context, c *adb.Client, serial string) bool {
	out, err := c.Shell(ctx, serial, "dumpsys window | grep mCurrentFocus")
	// The Play Store's app shows it, in an activity of its own whose name has stayed the same over its versions.
	return err == nil && strings.Contains(out, "com.android.vending/") && strings.Contains(strings.ToLower(out), "protect")
}

// step reports progress when someone listens.
func step(progress func(core.Step), name string, done, total int64) {
	// Tests and programs may pass no listener.
	if progress != nil {
		progress(core.Step{Name: name, Done: done, Total: total})
	}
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
