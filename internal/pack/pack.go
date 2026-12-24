// Package pack adds the runtime to an app with only 32-bit ARM code, so that phones
// without 32-bit support run it. An app that was packed before gets this runtime in
// place of the one it has (again.go).
//
// The packed app is still one app for every phone. Its 32-bit library folder stays as it
// was, and the manifest asks for multiArch with use32bitAbi, so a phone that runs 32-bit
// code installs it as a 32-bit app, as before. A phone that only runs 64-bit code only
// matches lib/arm64-v8a, which packing fills with:
//
//	libarm32.so                    the runtime
//	<name>                         for each 32-bit library: a proxy that loads it in the runtime, with the name at its end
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
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime"
	"github.com/kanggu12/arm32on64/internal/sign"
	"github.com/kanggu12/arm32on64/internal/stopio"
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

// proxyMark comes after the proxy's own bytes, where no linker looks, and before the name of
// the library it stands for. An app may copy its libraries to another folder under other
// names, as Qt's do with their plugins: the runtime reads here which one a copy is
// (runtime/src/app.cpp has the same words).
const proxyMark = "\narm32on64 proxy for "

// Cert is the certificate a packed app is signed with, of the two that one key gives it.
type Cert int

const (
	// CertFromFiles is the one the files say: the key's own when the app was packed with it before, or the packed file
	// that this one replaces was, and the app's own otherwise. Packing that knows of no phone goes by it.
	CertFromFiles Cert = iota
	// CertOwn is a certificate of the app's own, made from the key and its package (sign.Key.ForPackage): what every app
	// gets that no phone has with the other.
	CertOwn
	// CertShared is the key's own certificate, which every app packed before 0.4.1 is signed with: an update of such an
	// app has to be signed with it too.
	CertShared
)

// Options says what to pack and how.
type Options struct {
	core.PackOptions
	Runtime *runtime.Bundle // the runtime to add
	Key     *sign.Key       // the key to sign with; nil when there is none yet
	Cert    Cert            // which of the key's certificates
	// CertWhy says why CertShared is taken, after "as": "the app on emulator-5554 has it".
	CertWhy string
	// FromPhone says the app's APKs are those of the app on a phone, which refresh packs again: one this key packed before
	// 0.4.1, which keeps no word of whose app it was packed from, is marked as the person's own from their phone.
	FromPhone bool
	// MakeKey makes the key when there is none. It is called once nothing is left that could refuse the app, so that a
	// first key comes with the first packed app.
	MakeKey  func() (*sign.Key, error)
	Version  string          // this tool's version, for the marker
	Progress func(core.Step) // called as the work goes on; may be nil
	WorkDir  string          // where to keep the signed APKs as separate files; "" for none
	APKsOnly bool            // the files in WorkDir are all that is wanted: no packed file is written
	// In is Input opened already, which Pack uses as it is and leaves open: a bundle's
	// compressed APKs are unpacked when it is opened, and once is enough. nil opens Input.
	In *apk.Input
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
	guestABI string    // the 32-bit folder the libraries come from
	host     string    // the 64-bit folder they go to
	onlyHost bool      // drop the 32-bit folders
	runtime  int       // the index of the APK that gets the runtime: the first with libraries
	libs     int       // how many 32-bit libraries the runtime is to run
	changes  []string  // what was changed, in words
	before   *earlier  // what an earlier packing left in the app, nil for one that was not packed
	files    [][]entry // each APK's files that are the app's own
	vulkan   string    // why the app's 32-bit code needs Vulkan (apk.Input.Vulkan), "" when it does not
}

// needsVulkan finds whether the app's 32-bit code needs Vulkan, which its runtime then offers it with the vulkan setting
// at auto, and says so among the changes where the setting is not off. A runtime without Vulkan (reads, from its bundle)
// has none to offer.
func (p *plan) needsVulkan(s core.Settings, reads []string) error {
	if !slices.Contains(reads, core.KeyVulkan) {
		return nil
	}
	why, err := p.in.Vulkan()
	if err != nil {
		return err
	}
	p.vulkan = why
	if why != "" && s[core.KeyVulkan] != "off" {
		p.changes = append(p.changes, "offered the Vulkan library to its 32-bit code, which needs it: "+why)
	}
	return nil
}

// Pack writes the packed app. An app file whose contents cannot be read says it is
// damaged, whichever entry that is found in, and a full disk says which.
func Pack(ctx context.Context, o Options) (Result, error) {
	res, err := packApp(ctx, &o)
	if o.APKsOnly {
		return res, apk.TempRoom(apk.Damaged(o.Input, err))
	}
	return res, apk.NoRoom(apk.Damaged(o.Input, err), filepath.Dir(o.Output), "free some, or give a file in another folder with -o")
}

// workFolder makes the folder the APKs are written in on their way to dir. It sits in
// dir itself, so that a large app is not copied across disks.
func workFolder(dir string) (string, error) {
	work, err := os.MkdirTemp(dir, ".arm32on64-")
	switch {
	case err == nil:
		return work, nil
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("there is no folder %s: make it first, or give a file in another folder with -o", dir)
	}
	// A full disk keeps its error, which Pack puts in words; the rest is a folder that is
	// not for writing.
	var pe *fs.PathError
	if errors.As(err, &pe) && apk.NoRoom(err, "", "") == err {
		return "", fmt.Errorf("nothing can be written in %s (%v): give a file in another folder with -o", dir, pe.Err)
	}
	return "", err
}

// packApp is Pack. It fills in what o leaves open, the output among it.
func packApp(ctx context.Context, o *Options) (Result, error) {
	if o.HostABI == "" {
		o.HostABI = "arm64-v8a"
	}
	given, err := o.Settings.Validate()
	if err != nil {
		return Result{}, err
	}
	if o.Runtime == nil || o.Key == nil && o.MakeKey == nil {
		return Result{}, errors.New("packing needs a runtime and a signing key")
	}
	o.step("Reading", 0, 0)
	in := o.In
	if in == nil {
		var err error
		if in, err = apk.Open(o.Input); err != nil {
			return Result{}, err
		}
		defer in.Close()
	}
	p, err := newPlan(in, o.HostABI, o.Version)
	if err != nil {
		return Result{}, err
	}
	settings, err := p.settings(given)
	if err != nil {
		return Result{}, err
	}
	if o.Output == "" {
		o.Output = DefaultOutput(o.Input, o.HostABI, in.Bundle)
	}
	// Said before the work, not after it: a file cannot take a folder's place.
	if st, err := os.Stat(o.Output); err == nil && st.IsDir() && !o.APKsOnly {
		return Result{}, fmt.Errorf("%s is a folder: give the file to write, such as %s", o.Output,
			filepath.Join(o.Output, filepath.Base(DefaultOutput(o.Input, o.HostABI, in.Bundle))))
	}
	if !o.APKsOnly && same(o.Input, o.Output) {
		return Result{}, errors.New("the output would replace the input: give another output file")
	}
	// The name says what kind of file it is, and what is there already may only be a
	// packed app: both found before the work.
	replaced := false
	if !o.APKsOnly {
		if err := checkExtension(o.Output, in.Bundle); err != nil {
			return Result{}, err
		}
		if replaced, err = replaceable(o.Output); err != nil {
			return Result{}, err
		}
	}
	// Beside what is made, and gone when packing is done.
	dir := filepath.Dir(o.Output)
	if o.APKsOnly {
		dir = o.WorkDir
	}
	work, err := workFolder(dir)
	if err != nil {
		return Result{}, err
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
	if err := p.checkNames(guestFiles); err != nil {
		return Result{}, err
	}

	// The base manifest's edits, before anything is written.
	minSDK, err := p.editManifest(base.Manifest, settings, o.Version)
	if err != nil {
		return Result{}, err
	}
	if err := p.needsVulkan(settings, o.Runtime.Reads()); err != nil {
		return Result{}, err
	}
	// Nothing is left to refuse: from here on there is something to sign.
	if o.Key == nil {
		if o.Key, err = o.MakeKey(); err != nil {
			return Result{}, err
		}
	}
	// The certificate, once the key is there to say whose it is.
	o.Cert, o.CertWhy = p.cert(ctx, o, o.Output, replaced)
	signer := o.Key
	if o.Cert == CertOwn {
		if signer, err = o.Key.ForPackage(base.Info.Package); err != nil {
			return Result{}, err
		}
	}
	// Who signed the app, kept in it for whatever installs over it.
	origin, err := Origin(ctx, in, o.Key)
	if err != nil {
		return Result{}, err
	}
	facts := Facts{App: in.Info().Label, Packer: o.Version, Runtime: o.Runtime.Version, Engine: in.Engine(), Vulkan: p.vulkan,
		Reads: strings.Join(o.Runtime.Reads(), " ")}
	switch {
	case origin.Known:
		facts.Signer, facts.Lineage = origin.Record.SignerLine(), origin.Record.LineageLine()
	case origin.Phone || o.FromPhone && origin.Own:
		// The person's own app from their phone, packed before such words were kept: it stays theirs.
		facts.From = FromPhone
	}
	settingsFile := SettingsFile(facts, settings)

	var signed []string
	for i, a := range in.APKs {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		o.step("Adding the runtime", int64(i), int64(len(in.APKs)))
		add := adds{}
		// A split counts from the same Android as the base. One that says an older one, or none, is
		// checked for the signature that only older Android reads.
		if i > 0 && a.Info.MinSDK < minSDK {
			if err := a.Manifest.SetMinSDK(minSDK); err != nil {
				return Result{}, err
			}
		}
		if i == 0 || a.Info.MinSDK < minSDK {
			if add.manifest, err = a.Manifest.Bytes(); err != nil {
				return Result{}, err
			}
		}
		if i == 0 {
			add.dex = nextDex(p.files[i])
			add.notices = true
		}
		if i == p.runtime {
			add.runtime = true
		}
		// Written signed, in one pass: no unsigned copy needs the room of another APK.
		out := filepath.Join(work, apkName(in, a))
		if err := p.writeAPK(ctx, a, p.files[i], out, add, apkFiles{
			runtime: runtimeLib, proxy: proxy, guest: guestFiles, bundle: o.Runtime, settings: settingsFile,
		}, signer, minSDK); err != nil {
			return Result{}, err
		}
		o.step("Signing", int64(i), int64(len(in.APKs)))
		signed = append(signed, out)
	}
	o.step("Signing", int64(len(in.APKs)), int64(len(in.APKs)))

	p.changes = p.summary(*o)
	res := Result{}
	res.Replaced = replaced
	res.Changes = p.changes
	for _, s := range signed {
		res.Files = append(res.Files, filepath.Base(s))
	}

	// Stopped at the last moment is stopped: nothing is put where the person asked for it.
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !o.APKsOnly {
		o.step("Writing", 0, 0)
		if err := writeOutput(ctx, in, signed, work, o.Output, o.WorkDir != ""); err != nil {
			return Result{}, err
		}
		res.Output = o.Output
	}
	// The kept copies, when asked for: moved out of the work folder before it goes.
	if o.WorkDir != "" {
		for _, s := range signed {
			dst := filepath.Join(o.WorkDir, filepath.Base(s))
			if err := moveFile(ctx, s, dst); err != nil {
				return Result{}, apk.TempRoom(err)
			}
			res.APKs = append(res.APKs, dst)
		}
	}
	// What was made read back, as inspect reads it: this also checks it opens.
	if o.APKsOnly {
		res.Info, err = p.readBack(res.APKs)
	} else {
		res.Info, err = apk.Inspect(o.Output)
	}
	if err != nil {
		return Result{}, fmt.Errorf("the packed app cannot be read back: %w", err)
	}
	return res, nil
}

// checkExtension refuses an output named for another kind of file than the one written:
// one APK goes to an .apk file, a bundle's APKs to an .apks archive. Installers and other
// tools go by the name.
func checkExtension(output string, bundle bool) error {
	want := ".apk"
	if bundle {
		want = ".apks"
	}
	// Upper case is the same name to a person, and to Windows.
	if strings.EqualFold(filepath.Ext(output), want) {
		return nil
	}
	what := "one APK"
	if bundle {
		what = "a bundle of APKs"
	}
	return fmt.Errorf("the packed app is %s: give an output name that ends in %s, such as %s", what, want,
		strings.TrimSuffix(output, filepath.Ext(output))+want)
}

// replaceable reports whether a file is at output and may be replaced: a packed app is
// the earlier result of the same work; any other file is someone's, and is refused.
func replaceable(output string) (bool, error) {
	if _, err := os.Lstat(output); err != nil {
		// Nothing there; anything else that stops the check stops the writing too, later.
		return false, nil
	}
	refused := fmt.Errorf("%s exists and is not a packed app: remove it or choose another name", output)
	in, err := apk.Open(output)
	if err != nil {
		return false, refused
	}
	defer in.Close()
	if packed, _ := in.Packed(); !packed {
		return false, refused
	}
	return true, nil
}

// readBack is what the packed app is, from its APKs as separate files: what the app was,
// with what packing changed. It has no path, as no one file holds the app.
func (p *plan) readBack(apks []string) (core.ApkInfo, error) {
	in, err := apk.OpenPart(apks[0])
	if err != nil {
		return core.ApkInfo{}, err
	}
	defer in.Close()
	base := in.Info()
	info := p.in.Info()
	info.Path, info.Packed, info.PackedBy = "", base.Packed, base.PackedBy
	info.MinSDK, info.TargetSDK = base.MinSDK, base.TargetSDK
	// The runtime's folder beside the app's own, or alone in a test build.
	if p.onlyHost {
		info.ABIs = nil
	}
	if !slices.Contains(info.ABIs, p.host) {
		// A list of its own: the app's is still what the original has.
		info.ABIs = append(slices.Clone(info.ABIs), p.host)
		slices.Sort(info.ABIs)
	}
	// The packed APKs' sizes, with the expansion files as they were.
	info.SizeBytes = 0
	for _, f := range apks {
		st, err := os.Stat(f)
		if err != nil {
			return core.ApkInfo{}, err
		}
		info.SizeBytes += st.Size()
	}
	for _, o := range p.in.OBBs {
		info.SizeBytes += o.Size
	}
	return info, nil
}

// summary is every change in words, in the order people read them: the runtime, the
// manifest's changes, a test build's missing folders, and the key. Pack prints it after
// packing and Preview before, in the same words.
func (p *plan) summary(o Options) []string {
	added := "added the runtime " + o.Runtime.Version
	if p.before != nil && p.before.facts.Runtime != "" {
		added = "replaced the runtime " + p.before.facts.Runtime + " with " + o.Runtime.Version
		if p.before.facts.Runtime == o.Runtime.Version {
			added = "renewed the runtime " + o.Runtime.Version
		}
	}
	out := []string{fmt.Sprintf("%s for %s, to run %d %s of 32-bit code", added, o.HostABI, p.libs, plural(p.libs, "library", "libraries"))}
	out = append(out, p.changes...)
	if p.onlyHost {
		out = append(out, "left the 32-bit library folders out (a test build for "+o.HostABI+")")
	}
	// What the app has here and will lack there.
	if line := staysBehind(p.in, o.Output); line != "" {
		out = append(out, line)
	}
	if line := p.in.Info().LeftOut(); line != "" {
		out = append(out, line)
	}
	// No key yet: the first pack makes it, and Preview says so instead of making one.
	if o.Key == nil {
		return append(out, "signed with this computer's key, made on the first pack, in a certificate for this app alone")
	}
	if o.Cert == CertShared {
		return append(out, "signed with the key "+shortFingerprint(o.Key)+", in the certificate of the apps packed before 0.4.1, as "+o.CertWhy)
	}
	return append(out, "signed with the key "+shortFingerprint(o.Key)+", in a certificate for this app alone")
}

// cert is the certificate the app is to be signed with, and why when it is the key's own, shared one. replaced says the
// output replaces a packed file.
func (p *plan) cert(ctx context.Context, o *Options, output string, replaced bool) (Cert, string) {
	switch {
	case o.Cert != CertFromFiles:
		return o.Cert, o.CertWhy
	case o.Key == nil:
		// No app can have the certificate of a key that is not there yet.
		return CertOwn, ""
	case p.before != nil && signedShared(ctx, p.in, o.Key):
		// An app packed before that is packed again, to renew its runtime, updates itself.
		return CertShared, "the packed file has it"
	case replaced:
		// A newer version packed in place of the one packed before updates that one, wherever it went.
		if earlier, err := apk.Open(output); err == nil {
			defer earlier.Close()
			if earlier.Base().Info.Package == p.in.Base().Info.Package && signedShared(ctx, earlier, o.Key) {
				return CertShared, "the packed file it replaces has it"
			}
		}
	}
	return CertOwn, ""
}

// signedShared reports whether an app was signed with the key's own certificate, and by the key: its signature holds, as
// Android checks it, for every byte of every APK of it. The certificate is in every app packed before 0.4.1, and anybody
// can put it in a signing block of theirs: what it signs counts, not that it is there.
func signedShared(ctx context.Context, in *apk.Input, k *sign.Key) bool {
	s, err := in.Signer(ctx)
	return err == nil && len(s.Certs) == 1 && k.Shared(s.Certs[0])
}

// staysBehind names the expansion files beside a plain APK that is packed into another folder, and "" when there are
// none: they count as part of the app by lying beside it, and no file of packing holds them.
func staysBehind(in *apk.Input, output string) string {
	from := filepath.Dir(in.Path)
	if in.Bundle || output == "" || same(from, filepath.Dir(output)) {
		return ""
	}
	var names []string
	for _, o := range in.OBBs {
		// Copied there before, perhaps by an earlier pack's advice.
		if _, err := os.Stat(filepath.Join(filepath.Dir(output), o.Name)); err != nil {
			names = append(names, o.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	// A command line that names the file alone leaves its folder unnamed.
	if abs, err := filepath.Abs(from); err == nil && from == "." {
		from = abs
	}
	return fmt.Sprintf("%s %s in %s: install finds %s beside the packed app", strings.Join(names, " and "),
		plural(len(names), "stays", "stay"), from, plural(len(names), "it only", "them only"))
}

// Preview says what Pack would do with the same options, and writes nothing: what the app
// is packed for, its minimum and target SDK once packed, and the lines Pack would print.
// It refuses what Pack refuses, with the same words. It makes no key when there is none
// yet; o.Output only says what stays in another folder.
func Preview(ctx context.Context, o Options) (core.PackPlan, error) {
	if o.HostABI == "" {
		o.HostABI = "arm64-v8a"
	}
	given, err := o.Settings.Validate()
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
	p, err := newPlan(in, o.HostABI, o.Version)
	if err != nil {
		return core.PackPlan{}, err
	}
	settings, err := p.settings(given)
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
	if err := p.checkNames(o.Runtime.GuestFiles(o.HostABI)); err != nil {
		return core.PackPlan{}, err
	}
	// The manifest's edits, made on the copy read into memory: the file stays as it is.
	minSDK, err := p.editManifest(base.Manifest, settings, o.Version)
	if err != nil {
		return core.PackPlan{}, err
	}
	if err := p.needsVulkan(settings, o.Runtime.Reads()); err != nil {
		return core.PackPlan{}, err
	}
	edited, err := base.Manifest.Info()
	if err != nil {
		return core.PackPlan{}, err
	}
	if err := ctx.Err(); err != nil {
		return core.PackPlan{}, err
	}
	// The packed file there now is the one Pack would replace, if it is one.
	output := o.Output
	if output == "" {
		output = DefaultOutput(o.Input, o.HostABI, in.Bundle)
	}
	replaced, _ := replaceable(output)
	o.Cert, o.CertWhy = p.cert(ctx, &o, output, replaced)
	return core.PackPlan{HostABI: o.HostABI, MinSDK: minSDK, TargetSDK: edited.TargetSDK,
		Changes: core.Planned(p.summary(o))}, nil
}

// guestCount is how many 32-bit libraries the runtime is to run: the files in the 32-bit
// folder of each APK that are libraries by their contents too, as writeAPK finds them.
func (p *plan) guestCount() (int, error) {
	n := 0
	for _, files := range p.files {
		for _, e := range files {
			if abi, _, ok := apk.Library(e.name); !ok || abi != p.guestABI {
				continue
			}
			elf, err := isELF(e.File)
			if err != nil {
				return 0, err
			}
			if elf {
				n++
			}
		}
	}
	return n, nil
}

// newPlan checks the app can be packed and decides where things go.
func newPlan(in *apk.Input, hostABI, tool string) (*plan, error) {
	p := &plan{in: in, host: hostABI, onlyHost: OnlyHost(hostABI), runtime: -1}
	var err error
	if p.before, err = readEarlier(in, tool); err != nil {
		return nil, err
	}
	for _, a := range in.APKs {
		files, err := p.ownFiles(a)
		if err != nil {
			return nil, err
		}
		p.files = append(p.files, files)
	}
	p.guestABI = in.GuestABI()
	if p.before != nil && p.guestABI == "" {
		// Where ownFiles puts the libraries of a test build.
		p.guestABI = "armeabi-v7a"
	}
	// The host's code beside the 32-bit code, or a phone's code and nothing to pack: the app runs as it is.
	for _, abi := range []string{hostABI, "arm64-v8a"} {
		if p.before == nil && in.HasABI(abi) && (abi == hostABI || p.guestABI == "") {
			return nil, fmt.Errorf("%s already has %s code and needs no packing: install it as it is with %s",
				filepath.Base(in.Path), abi, asIsCommand(in.Path))
		}
	}
	if p.guestABI == "" {
		if in.Partial() {
			return nil, fmt.Errorf("%s has no native code, but was made as the base of an app in several APKs, and that code may be in another of them: "+
				"give them all as one .apks, .xapk or .apkm file", filepath.Base(in.Path))
		}
		if len(in.ABIs()) == 0 {
			return nil, fmt.Errorf("%s has no native code and needs no packing: install it as it is with %s",
				filepath.Base(in.Path), asIsCommand(in.Path))
		}
		return nil, fmt.Errorf("%s has no ARM code (only %s), and packing cannot make it run on a phone",
			filepath.Base(in.Path), strings.Join(in.ABIs(), ", "))
	}
	p.runtime = slices.IndexFunc(p.files, func(files []entry) bool { return len(p.libsIn(files)) > 0 })
	// A packed app with no library would be reported as done, and run nothing.
	if p.libs, err = p.guestCount(); err != nil {
		return nil, err
	}
	if p.libs == 0 {
		return nil, fmt.Errorf("%s has no 32-bit code to run: its lib/%s folder holds only data files named as libraries",
			filepath.Base(in.Path), p.guestABI)
	}
	return p, nil
}

// plainPath is a path that every shell reads as one word as it is.
var plainPath = regexp.MustCompile(`^[\pL\pN_./\\:@+=,-]+$`)

// asIsCommand is the command that installs a file unchanged, to be pasted as it is: a path with a space or a bracket is
// in double quotes, which sh, PowerShell and cmd.exe all take.
func asIsCommand(path string) string {
	if !plainPath.MatchString(path) {
		path = `"` + path + `"`
	}
	return "`arm32on64 install --as-is " + path + "`"
}

// checkNames refuses an app with a 32-bit library under a name of the files packing adds
// to the 64-bit folder, where its proxy goes: the two would be one file there.
func (p *plan) checkNames(guest []runtime.GuestFile) error {
	taken := map[string]bool{apk.RuntimeLib: true, SettingsLib: true}
	for _, g := range guest {
		taken[g.Name] = true
	}
	for _, lib := range p.guestLibs() {
		// The libraries' own copies, and the guest system's files, all start with a prefix.
		if taken[lib] || strings.HasPrefix(lib, guestPrefix) || strings.HasPrefix(lib, systemPrefix) {
			return fmt.Errorf("%s cannot be packed: the app has its own %s, a name the runtime uses", filepath.Base(p.in.Path), lib)
		}
	}
	return nil
}

// guestLibs lists the app's 32-bit libraries by file name, in every APK of it.
func (p *plan) guestLibs() []string {
	var out []string
	for _, files := range p.files {
		out = append(out, p.libsIn(files)...)
	}
	return out
}

// libsIn lists the 32-bit libraries among an APK's files, by file name and sorted.
func (p *plan) libsIn(files []entry) []string {
	var out []string
	for _, e := range files {
		if abi, lib, ok := apk.Library(e.name); ok && abi == p.guestABI {
			out = append(out, lib)
		}
	}
	slices.Sort(out)
	return out
}

// settings are the ones to pack: the ones the person gave, over those of an earlier packing.
func (p *plan) settings(s core.Settings) (core.Settings, error) {
	if p.before != nil {
		s = p.before.with(s)
		// It left a low target as it was, which only raisetarget=off does: that stays so too.
		if p.in.Base().Info.TargetSDK < MinTargetSDK && s[core.KeyRaiseTarget] == "" {
			s[core.KeyRaiseTarget] = "off"
		}
	}
	return s.Validate()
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
		p.changes = append(p.changes, "marked the app as having code, as the runtime adds some")
	}
	minSDK := info.MinSDK
	if minSDK < bootstrap.MinSDK {
		if err := d.SetMinSDK(bootstrap.MinSDK); err != nil {
			return 0, err
		}
		p.changes = append(p.changes, fmt.Sprintf("minimum SDK %d raised to %d (older phones run the original app)", minSDK, bootstrap.MinSDK))
		minSDK = bootstrap.MinSDK
		if !info.TargetSet {
			// Without its own target, the app targeted its old minimum.
			if err := d.SetTargetSDK(info.TargetSDK); err != nil {
				return 0, err
			}
		}
	}
	// Off, the app keeps its target, also below the new minimum: Android takes the two as they are.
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
	// The door for whoever holds the key, the app on the phone, which no permission could let in alone: it asks for the
	// key first.
	if err := d.AddOpenProvider(bootstrap.OwnerClass, info.Package+bootstrap.OwnerSuffix); err != nil {
		return 0, err
	}
	// The settings screen, for the shell as the provider is, and for the app's own shortcut: it lies over the app's
	// screens, takes their orientation, and is never listed or kept by itself.
	panel := axml.Activity{Theme: bootstrap.PanelTheme, Permission: bootstrap.Permission, Orientation: bootstrap.PanelOrientation,
		Changes: bootstrap.PanelChanges, NoHistory: true, NoRecents: true, Accelerated: true}
	if err := d.AddActivity(bootstrap.PanelClass, panel); err != nil {
		return 0, err
	}
	if err := d.AddMetaData(apk.MarkerKey, version); err != nil {
		return 0, err
	}
	return minSDK, nil
}

// adds says what goes into one APK besides its own entries.
type adds struct {
	manifest []byte // the edited manifest, for the base, and for a split whose minimum SDK was raised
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

// writeAPK writes one APK, the app's own files of it and its additions, signed with k for Android from minSDK on.
func (p *plan) writeAPK(ctx context.Context, a *apk.APK, own []entry, out string, add adds, files apkFiles, k *sign.Key, minSDK int) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	// The signature is made from the file as written, at the end.
	w := sign.NewWriter(ctx, f, k, minSDK)
	hostDir := "lib/" + p.host + "/"
	// The 32-bit libraries, which go into the 64-bit folder once the app's own files are in.
	var guests []entry
	for _, e := range own {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := e.name
		if abi, _, ok := apk.Library(name); ok && abi == p.guestABI {
			guests = append(guests, e)
		}
		switch {
		case sign.SignatureFile(name):
			// Signing writes a new signature.
			continue
		case p.onlyHost && (strings.HasPrefix(name, "lib/armeabi-v7a/") || strings.HasPrefix(name, "lib/armeabi/")):
			// A test build leaves the 32-bit folders out: the libraries still go along below.
			continue
		case name == "AndroidManifest.xml" && add.manifest != nil:
			if err := w.Add(name, add.manifest, zipx.Deflate); err != nil {
				return err
			}
			continue
		}
		if err := w.Copy(e.File, name); err != nil {
			return err
		}
	}
	if add.dex != "" {
		if err := w.Add(add.dex, bootstrap.Dex, zipx.Deflate); err != nil {
			return err
		}
	}
	// Each 32-bit library: a proxy under its name, and itself under the guest prefix,
	// copied as its bytes were.
	for _, g := range guests {
		_, lib, _ := apk.Library(g.name)
		elf, err := isELF(g.File)
		if err != nil {
			return err
		}
		// Data under a library's name, which is how an app has the installer unpack a file:
		// the app opens it by that name, so it goes there as it is.
		if !elf {
			if err := w.Copy(g.File, hostDir+lib); err != nil {
				return err
			}
			continue
		}
		if err := w.Add(hostDir+lib, slices.Concat(files.proxy, []byte(proxyMark+lib)), zipx.Deflate); err != nil {
			return err
		}
		if err := w.Copy(g.File, hostDir+guestPrefix+lib); err != nil {
			return err
		}
	}
	if add.runtime {
		if err := w.Add(hostDir+apk.RuntimeLib, files.runtime, zipx.Deflate); err != nil {
			return err
		}
		for _, g := range files.guest {
			data, err := fs.ReadFile(files.bundle.FS, g.Path)
			if err != nil {
				return fmt.Errorf("the runtime bundle: %w", err)
			}
			if err := w.Add(hostDir+g.Name, data, zipx.Deflate); err != nil {
				return err
			}
		}
		if err := w.Add(hostDir+SettingsLib, files.settings, zipx.Deflate); err != nil {
			return err
		}
	}
	if add.notices {
		for _, n := range files.bundle.Notices() {
			data, err := fs.ReadFile(files.bundle.FS, n.Path)
			if err != nil {
				return err
			}
			// An app that carries a file of that name already keeps its own.
			if w.Has("assets/" + n.Name) {
				continue
			}
			if err := w.Add("assets/"+n.Name, data, zipx.Deflate); err != nil {
				return err
			}
		}
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("signing %s: %w", a.Name, err)
	}
	return f.Close()
}

// isELF reports whether a file under a library's name (apk.Library) is a library at all, by
// its first bytes.
func isELF(f *zip.File) (bool, error) {
	r, err := f.Open()
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", f.Name, err)
	}
	defer r.Close()
	var magic [4]byte
	// A file shorter than that is none either.
	if _, err := io.ReadFull(r, magic[:]); err == io.EOF || err == io.ErrUnexpectedEOF {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("reading %s: %w", f.Name, err)
	}
	return string(magic[:]) == "\x7fELF", nil
}

// nextDex returns the name of the next dex file: classes.dex when there is none, else
// classesN.dex after the last one.
func nextDex(files []entry) string {
	have := map[string]bool{}
	for _, e := range files {
		have[e.name] = true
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
// bundle's APKs and expansion files in an .apks archive. It is made in the folder work,
// which is on the output's disk, and takes its name there when it is whole. keep leaves the
// signed APKs where they are. Nothing large is held in memory.
func writeOutput(ctx context.Context, in *apk.Input, signed []string, work, output string, keep bool) error {
	// A plain APK nobody else wants is the output already: the work folder is on its disk.
	if !in.Bundle && !keep {
		return os.Rename(signed[0], output)
	}
	// No APK's name in that folder: they all end in .apk.
	tmp := filepath.Join(work, "output.part")
	if !in.Bundle {
		if err := copyFile(ctx, signed[0], tmp); err != nil {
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
	w := zipx.NewWriter(stopio.Writer(ctx, f), flate.NoCompression)
	// Expansion files alone can pass 4 GiB, and this archive is no APK.
	w.Zip64 = true
	for _, s := range signed {
		if err := w.AddFile(filepath.Base(s), s); err != nil {
			return err
		}
		// In the archive now: nobody else wants the file, and its room is free at once.
		if !keep {
			os.Remove(s)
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

// moveFile moves a file, to another disk too, which a rename cannot.
func moveFile(ctx context.Context, src, dst string) error {
	if os.Rename(src, dst) == nil {
		return nil
	}
	if err := copyFile(ctx, src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// copyFile copies a file.
func copyFile(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, stopio.Reader(ctx, in)); err != nil {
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
