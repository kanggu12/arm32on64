// Package pack adds the runtime to an app with only 32-bit ARM code, so that phones
// without 32-bit support run it.
//
// The packed app is still one app for every phone. Its 32-bit library folder stays as it
// was, and the manifest asks for multiArch with use32bitAbi, so a phone that runs 32-bit
// code installs it as a 32-bit app, as before. A phone that only runs 64-bit code only
// matches lib/arm64-v8a, which packing fills with:
//
//	libarm32.so                    the runtime
//	<name>                         for each 32-bit library: a proxy that loads it in the runtime
//	libarm32g-<name>               the 32-bit library itself
//	libarm32s-<name>               the 32-bit guest system: linker, C library, agent
//	libarm32on64-settings.so       the runtime's settings for this app
//
// The manifest also gets a bootstrap provider (the next classesN.dex) and a marker, and,
// when the target SDK is too low for new Android to install, a higher one.
package pack

import (
	"archive/zip"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime"
	"github.com/kanggu12/arm32on64/internal/sign"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// MinTargetSDK is the lowest target SDK every Android installs: Android 14 refuses apps
// below 23, and Android 15 and later can be set to refuse those below 24.
const MinTargetSDK = 24

// NoticesDir is where the app carries the licenses of the parts packing adds.
const NoticesDir = "assets/arm32on64/"

// The prefixes of the files packing adds to the library folder.
const (
	guestPrefix  = "libarm32g-" // a 32-bit library of the app
	systemPrefix = "libarm32s-" // a file of the 32-bit guest system
)

// Options says what to pack and how.
type Options struct {
	core.PackOptions
	Runtime  *runtime.Bundle // the runtime to add
	Key      *sign.Key       // the key to sign with
	Version  string          // this tool's version, for the marker
	Progress func(core.Step) // called as the work goes on; may be nil
	WorkDir  string          // where to keep the signed APKs as separate files; "" for none
}

// Result is what Pack made.
type Result struct {
	core.PackResult
	APKs []string // the signed APKs as separate files in WorkDir, base first
}

// step reports progress when someone listens.
func (o *Options) step(name string, done, total int64) {
	if o.Progress != nil {
		o.Progress(core.Step{Name: name, Done: done, Total: total})
	}
}

// OnlyHost reports whether the host ABI is a test one, where the 32-bit folders are left
// out so that the runtime is used even on a machine that could run them otherwise.
func OnlyHost(hostABI string) bool { return hostABI != "arm64-v8a" }

// DefaultOutput returns the output path for an input: next to it, with -arm32on64 (and
// the host ABI, for test builds) before the extension.
func DefaultOutput(input, hostABI string, bundle bool) string {
	ext := filepath.Ext(input)
	base := strings.TrimSuffix(input, ext)
	suffix := "-arm32on64"
	if hostABI != "arm64-v8a" {
		suffix += "-" + hostABI
	}
	if bundle {
		return base + suffix + ".apks"
	}
	return base + suffix + ".apk"
}

// plan is what to do with each APK of the input.
type plan struct {
	in       *apk.Input
	guestABI string   // the 32-bit folder the libraries come from
	host     string   // the 64-bit folder they go to
	onlyHost bool     // drop the 32-bit folders
	runtime  int      // the index of the APK that gets the runtime: the first with libraries
	changes  []string // what was changed, in words
}

// Pack writes the packed app. An app file whose contents cannot be read says it is
// damaged, whichever entry that is found in.
func Pack(ctx context.Context, o Options) (Result, error) {
	res, err := packApp(ctx, o)
	return res, apk.Damaged(o.Input, err)
}

// packApp is Pack.
func packApp(ctx context.Context, o Options) (Result, error) {
	if o.HostABI == "" {
		o.HostABI = "arm64-v8a"
	}
	settings, err := o.Settings.Validate()
	if err != nil {
		return Result{}, err
	}
	if o.Runtime == nil || o.Key == nil {
		return Result{}, errors.New("packing needs a runtime and a signing key")
	}
	o.step("Reading", 0, 0)
	in, err := apk.Open(o.Input)
	if err != nil {
		return Result{}, err
	}
	defer in.Close()
	p, err := newPlan(in, o.HostABI)
	if err != nil {
		return Result{}, err
	}
	if o.Output == "" {
		o.Output = DefaultOutput(o.Input, o.HostABI, in.Bundle)
	}
	if same(o.Input, o.Output) {
		return Result{}, errors.New("the output would replace the input: give another output file")
	}
	// The work folder sits next to the output, so that a large app is not copied across
	// disks, and it goes when packing is done.
	work, err := os.MkdirTemp(filepath.Dir(o.Output), ".arm32on64-")
	if err != nil {
		return Result{}, fmt.Errorf("making a work folder next to the output: %w", err)
	}
	defer os.RemoveAll(work)
	runtimeLib, proxy, err := o.Runtime.HostFiles(o.HostABI)
	if err != nil {
		return Result{}, err
	}
	guestFiles := o.Runtime.GuestFiles(o.HostABI)
	base := in.Base()
	if err := checkNativeStarts(base.Manifest, in.Info().Label, p.guestLibs(), proxy, o.Runtime.Version); err != nil {
		return Result{}, err
	}

	// The base manifest's edits, before anything is written.
	minSDK, err := p.editManifest(base.Manifest, settings, o.Version)
	if err != nil {
		return Result{}, err
	}
	label := in.Info().Label
	settingsFile := SettingsFile(Facts{App: label, Packer: o.Version, Runtime: o.Runtime.Version, Engine: in.Engine()}, settings)

	var signed []string
	libCount := 0
	for i, a := range in.APKs {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		o.step("Adding the runtime", int64(i), int64(len(in.APKs)))
		unsigned := filepath.Join(work, fmt.Sprintf("%02d-unsigned.apk", i))
		add := adds{}
		if i == 0 {
			manifest, err := base.Manifest.Bytes()
			if err != nil {
				return Result{}, err
			}
			add.manifest = manifest
			add.dex = nextDex(a.Zip)
			add.notices = true
		}
		if i == p.runtime {
			add.runtime = true
		}
		n, err := p.writeAPK(ctx, a, unsigned, add, apkFiles{
			runtime: runtimeLib, proxy: proxy, guest: guestFiles, bundle: o.Runtime, settings: settingsFile,
		})
		if err != nil {
			return Result{}, err
		}
		libCount += n
		o.step("Signing", int64(i), int64(len(in.APKs)))
		out := filepath.Join(work, apkName(in, a))
		// The v1 digest goes by the APK's own minimum SDK: a split names none, and
		// verifiers then check it from the oldest Android.
		signMin := a.Info.MinSDK
		if i == 0 {
			signMin = minSDK
		}
		if err := sign.File(unsigned, out, o.Key, signMin); err != nil {
			return Result{}, fmt.Errorf("signing %s: %w", a.Name, err)
		}
		os.Remove(unsigned)
		signed = append(signed, out)
	}
	o.step("Signing", int64(len(in.APKs)), int64(len(in.APKs)))

	p.changes = p.summary(o, libCount)

	o.step("Writing", 0, 0)
	if err := writeOutput(in, signed, o.Output); err != nil {
		return Result{}, err
	}
	// The kept copies, when asked for: moved out of the work folder before it goes.
	var kept []string
	if o.WorkDir != "" {
		for _, s := range signed {
			dst := filepath.Join(o.WorkDir, filepath.Base(s))
			if err := os.Rename(s, dst); err != nil {
				return Result{}, err
			}
			kept = append(kept, dst)
		}
	}
	res := Result{APKs: kept}
	res.Output = o.Output
	for _, s := range signed {
		res.Files = append(res.Files, filepath.Base(s))
	}
	res.Changes = p.changes
	// The output read back, as inspect reads it: this also checks it opens.
	res.Info, err = apk.Inspect(o.Output)
	if err != nil {
		return Result{}, fmt.Errorf("the packed app cannot be read back: %w", err)
	}
	return res, nil
}

// summary is every change in words, in the order people read them: the runtime, the
// manifest's changes, a test build's missing folders, and the key. Pack prints it after
// packing and Preview before, in the same words.
func (p *plan) summary(o Options, libCount int) []string {
	out := []string{fmt.Sprintf("added the runtime %s for %s, to run %d %s of 32-bit code",
		o.Runtime.Version, o.HostABI, libCount, plural(libCount, "library", "libraries"))}
	out = append(out, p.changes...)
	if p.onlyHost {
		out = append(out, "left the 32-bit library folders out (a test build for "+o.HostABI+")")
	}
	// No key yet: the first pack makes it, and Preview says so instead of making one.
	if o.Key == nil {
		return append(out, "signed with this computer's key, made on the first pack")
	}
	return append(out, "signed with the key "+shortFingerprint(o.Key))
}

// Preview says what Pack would do with the same options, and writes nothing: what the app
// is packed for, its minimum and target SDK once packed, and the lines Pack would print.
// It refuses what Pack refuses, with the same words. o.Key may be nil when there is no
// key yet; o.Output is not used.
func Preview(ctx context.Context, o Options) (core.PackPlan, error) {
	if o.HostABI == "" {
		o.HostABI = "arm64-v8a"
	}
	settings, err := o.Settings.Validate()
	if err != nil {
		return core.PackPlan{}, err
	}
	if o.Runtime == nil {
		return core.PackPlan{}, errors.New("packing needs a runtime")
	}
	in, err := apk.Open(o.Input)
	if err != nil {
		return core.PackPlan{}, err
	}
	defer in.Close()
	p, err := newPlan(in, o.HostABI)
	if err != nil {
		return core.PackPlan{}, err
	}
	_, proxy, err := o.Runtime.HostFiles(o.HostABI)
	if err != nil {
		return core.PackPlan{}, err
	}
	base := in.Base()
	if err := checkNativeStarts(base.Manifest, in.Info().Label, p.guestLibs(), proxy, o.Runtime.Version); err != nil {
		return core.PackPlan{}, err
	}
	// The manifest's edits, made on the copy read into memory: the file stays as it is.
	minSDK, err := p.editManifest(base.Manifest, settings, o.Version)
	if err != nil {
		return core.PackPlan{}, err
	}
	edited, err := base.Manifest.Info()
	if err != nil {
		return core.PackPlan{}, err
	}
	if err := ctx.Err(); err != nil {
		return core.PackPlan{}, err
	}
	return core.PackPlan{HostABI: o.HostABI, MinSDK: minSDK, TargetSDK: edited.TargetSDK,
		Changes: p.summary(o, p.guestCount())}, nil
}

// guestCount is how many 32-bit libraries packing carries: each lib*.so right in the
// 32-bit folder of each APK, as writeAPK finds them.
func (p *plan) guestCount() int {
	dir := "lib/" + p.guestABI + "/"
	n := 0
	for _, a := range p.in.APKs {
		for _, e := range a.Zip.File {
			if strings.HasPrefix(e.Name, dir) && isLib(e.Name, dir) {
				n++
			}
		}
	}
	return n
}

// newPlan checks the app can be packed and decides where things go.
func newPlan(in *apk.Input, hostABI string) (*plan, error) {
	if packed, v := in.Packed(); packed {
		if v != "" {
			return nil, fmt.Errorf("%s was packed already (by arm32on64 %s): pack the original app, or install this one with `arm32on64 install --as-is %s`",
				filepath.Base(in.Path), v, in.Path)
		}
		return nil, fmt.Errorf("%s was packed already: pack the original app, or install this one with `arm32on64 install --as-is %s`",
			filepath.Base(in.Path), in.Path)
	}
	p := &plan{in: in, host: hostABI, onlyHost: OnlyHost(hostABI), runtime: -1}
	p.guestABI = in.GuestABI()
	if p.guestABI == "" {
		if len(in.ABIs()) == 0 {
			return nil, fmt.Errorf("%s has no native code and needs no packing: install it as it is with `arm32on64 install --as-is %s`",
				filepath.Base(in.Path), in.Path)
		}
		return nil, fmt.Errorf("%s has no 32-bit ARM code (it has %s): there is nothing to pack",
			filepath.Base(in.Path), strings.Join(in.ABIs(), ", "))
	}
	if in.HasABI(hostABI) {
		return nil, fmt.Errorf("%s already has %s code and needs no packing: install it as it is with `arm32on64 install --as-is %s`",
			filepath.Base(in.Path), hostABI, in.Path)
	}
	for i, a := range in.APKs {
		if len(a.Libs[p.guestABI]) > 0 {
			p.runtime = i
			break
		}
	}
	return p, nil
}

// guestLibs lists the app's 32-bit libraries by file name, in every APK of it.
func (p *plan) guestLibs() []string {
	var out []string
	for _, a := range p.in.APKs {
		out = append(out, a.Libs[p.guestABI]...)
	}
	return out
}

// editManifest makes the base manifest's changes and returns the minimum SDK it ends with.
func (p *plan) editManifest(d *axml.Document, s core.Settings, version string) (int, error) {
	info, err := d.Info()
	if err != nil {
		return 0, err
	}
	app := d.First("application")
	if app == nil {
		return 0, errors.New("the manifest has no <application> element")
	}
	if !p.onlyHost {
		// A phone with 32-bit support keeps running the app's own libraries.
		d.SetBool(app, axml.AttrMultiArch, true)
		d.SetBool(app, axml.AttrUse32bitAbi, true)
	}
	// The runtime loads the libraries from the library folder: they must be extracted.
	d.SetBool(app, axml.AttrExtractNativeLibs, true)
	// An app of native code only says it has no code; the bootstrap is code.
	if !info.HasCode {
		d.SetBool(app, axml.AttrHasCode, true)
		p.changes = append(p.changes, "marked the app as having code, for the bootstrap")
	}
	minSDK, target := info.MinSDK, info.TargetSDK
	if minSDK < bootstrap.MinSDK {
		if err := d.SetMinSDK(bootstrap.MinSDK); err != nil {
			return 0, err
		}
		p.changes = append(p.changes, fmt.Sprintf("minimum SDK %d raised to %d (the bootstrap needs Android 5)", minSDK, bootstrap.MinSDK))
		minSDK = bootstrap.MinSDK
		// A target below the new minimum would change with it unnoticed: say it.
		if target < minSDK {
			if err := d.SetTargetSDK(minSDK); err != nil {
				return 0, err
			}
			target = minSDK
		} else if !info.TargetSet {
			// Without its own target, the app targeted its old minimum.
			if err := d.SetTargetSDK(target); err != nil {
				return 0, err
			}
		}
	}
	if info.TargetSDK < MinTargetSDK && s[core.KeyRaiseTarget] != "off" {
		if err := d.SetTargetSDK(MinTargetSDK); err != nil {
			return 0, err
		}
		// The bootstrap reads the old target to make up for the raise.
		if err := d.AddMetaData(apk.TargetKey, strconv.Itoa(info.TargetSDK)); err != nil {
			return 0, err
		}
		p.changes = append(p.changes, fmt.Sprintf("target SDK %d raised to %d, so that new Android installs it", info.TargetSDK, MinTargetSDK))
	}
	if err := d.AddProvider(bootstrap.Class, info.Package+bootstrap.AuthoritySuffix, bootstrap.Permission, 0x7fffffff); err != nil {
		return 0, err
	}
	if err := d.AddMetaData(apk.MarkerKey, version); err != nil {
		return 0, err
	}
	return minSDK, nil
}

// adds says what goes into one APK besides its own entries.
type adds struct {
	manifest []byte // the edited manifest, for the base
	dex      string // the bootstrap's dex name, for the base
	notices  bool   // the licenses, for the base
	runtime  bool   // the runtime, guest system and settings, for the first APK with libraries
}

// apkFiles are the bytes packing adds.
type apkFiles struct {
	runtime, proxy []byte
	guest          []runtime.GuestFile
	bundle         *runtime.Bundle
	settings       []byte
}

// writeAPK writes one APK with its additions, unsigned, and returns how many 32-bit
// libraries it carries.
func (p *plan) writeAPK(ctx context.Context, a *apk.APK, out string, add adds, files apkFiles) (int, error) {
	f, err := os.Create(out)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	w := zipx.NewWriter(f, flate.DefaultCompression)
	hostDir := "lib/" + p.host + "/"
	guestDir := "lib/" + p.guestABI + "/"
	var guests []*zip.File
	for _, e := range a.Zip.File {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		name := e.Name
		switch {
		case signatureFile(name):
			// Signing writes a new signature.
			continue
		case p.onlyHost && (strings.HasPrefix(name, "lib/armeabi-v7a/") || strings.HasPrefix(name, "lib/armeabi/")):
			// A test build leaves the 32-bit folders out: but the libraries still go
			// along as guests below.
			if strings.HasPrefix(name, guestDir) && isLib(name, guestDir) {
				guests = append(guests, e)
			}
			continue
		case name == "AndroidManifest.xml" && add.manifest != nil:
			if err := w.Add(name, add.manifest, zipx.Deflate); err != nil {
				return 0, err
			}
			continue
		}
		if strings.HasPrefix(name, guestDir) && isLib(name, guestDir) {
			guests = append(guests, e)
		}
		if err := w.Copy(e, name); err != nil {
			return 0, err
		}
	}
	if add.dex != "" {
		if err := w.Add(add.dex, bootstrap.Dex, zipx.Deflate); err != nil {
			return 0, err
		}
	}
	// Each 32-bit library: a proxy under its name, and itself under the guest prefix,
	// copied as its bytes were.
	for _, g := range guests {
		lib := strings.TrimPrefix(g.Name, guestDir)
		if err := w.Add(hostDir+lib, files.proxy, zipx.Deflate); err != nil {
			return 0, err
		}
		if err := w.Copy(g, hostDir+guestPrefix+lib); err != nil {
			return 0, err
		}
	}
	if add.runtime {
		if err := w.Add(hostDir+apk.RuntimeLib, files.runtime, zipx.Deflate); err != nil {
			return 0, err
		}
		for _, g := range files.guest {
			data, err := fs.ReadFile(files.bundle.FS, g.Path)
			if err != nil {
				return 0, fmt.Errorf("the runtime bundle: %w", err)
			}
			if err := w.Add(hostDir+g.Name, data, zipx.Deflate); err != nil {
				return 0, err
			}
		}
		if err := w.Add(hostDir+SettingsLib, files.settings, zipx.Deflate); err != nil {
			return 0, err
		}
	}
	if add.notices {
		for _, n := range files.bundle.Notices() {
			data, err := fs.ReadFile(files.bundle.FS, n.Path)
			if err != nil {
				return 0, err
			}
			// An app that carries a file of that name already keeps its own.
			if w.Has("assets/" + n.Name) {
				continue
			}
			if err := w.Add("assets/"+n.Name, data, zipx.Deflate); err != nil {
				return 0, err
			}
		}
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	return len(guests), f.Close()
}

// isLib reports whether name is a library file right in dir: lib*.so, which is what the
// installer extracts.
func isLib(name, dir string) bool {
	base := strings.TrimPrefix(name, dir)
	return !strings.Contains(base, "/") && strings.HasPrefix(base, "lib") && strings.HasSuffix(base, ".so")
}

// signatureFile reports whether an entry is part of a JAR signature.
func signatureFile(name string) bool {
	if !strings.HasPrefix(name, "META-INF/") || strings.Count(name, "/") != 1 {
		return false
	}
	upper := strings.ToUpper(name)
	for _, ext := range []string{".SF", ".RSA", ".DSA", ".EC", ".MF"} {
		if strings.HasSuffix(upper, ext) {
			return true
		}
	}
	return strings.HasPrefix(upper, "META-INF/SIG-")
}

// nextDex returns the name of the next dex file: classes.dex when there is none, else
// classesN.dex after the last one.
func nextDex(z *zip.Reader) string {
	have := map[string]bool{}
	for _, e := range z.File {
		have[e.Name] = true
	}
	if !have["classes.dex"] {
		return "classes.dex"
	}
	for n := 2; ; n++ {
		name := fmt.Sprintf("classes%d.dex", n)
		if !have[name] {
			return name
		}
	}
}

// apkName is the file name a packed APK gets: the plain APK's own, or the split's name in
// the bundle.
func apkName(in *apk.Input, a *apk.APK) string {
	if !in.Bundle {
		return strings.TrimSuffix(filepath.Base(in.Path), filepath.Ext(in.Path)) + ".apk"
	}
	return a.Name
}

// writeOutput puts the signed APKs where they go: a plain APK as the output itself, a
// bundle's APKs and expansion files in an .apks archive. Nothing large is held in memory.
func writeOutput(in *apk.Input, signed []string, output string) error {
	tmp := output + ".part"
	defer os.Remove(tmp)
	if !in.Bundle {
		if err := copyFile(signed[0], tmp); err != nil {
			return err
		}
		return os.Rename(tmp, output)
	}
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	// Stored: an APK is compressed inside already, and stored splits are read in place.
	w := zipx.NewWriter(f, flate.NoCompression)
	for _, s := range signed {
		if err := w.AddFile(filepath.Base(s), s); err != nil {
			return err
		}
	}
	// The expansion files, under the folder Android keeps them in, copied as they were.
	pkg := in.Base().Info.Package
	for _, o := range in.OBBs {
		if o.Entry == nil {
			continue
		}
		if err := w.Copy(o.Entry, "Android/obb/"+pkg+"/"+o.Name); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, output)
}

// copyFile copies a file.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// same reports whether two paths name the same file.
func same(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	if err1 == nil && err2 == nil {
		return os.SameFile(sa, sb)
	}
	aa, _ := filepath.Abs(a)
	bb, _ := filepath.Abs(b)
	return aa == bb
}

// plural picks the word for n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// shortFingerprint is the start of the key's fingerprint, enough to tell keys apart.
func shortFingerprint(k *sign.Key) string { return k.Fingerprint()[:16] }
