// Package core is what the command line and the terminal interface both stand on: every
// action either of them offers is one method of Service, so the two always do the same
// thing with the same checks.
package core

import (
	"context"
	"fmt"
	"strings"
)

// Device is one Android device that adb can see.
type Device struct {
	Serial     string   `json:"serial"`     // adb's name for the device, as `adb devices` prints it
	State      string   `json:"state"`      // adb's state: "device", "unauthorized", "offline", "no permissions" (NotReady says why), or one of the two below
	Model      string   `json:"model"`      // ro.product.model, for people to tell devices apart
	Android    string   `json:"android"`    // ro.build.version.release, such as "17"
	SDK        int      `json:"sdk"`        // ro.build.version.sdk, which decides what an install needs
	ABIs       []string `json:"abis"`       // ro.product.cpu.abilist, in the device's order of preference
	Supports32 bool     `json:"supports32"` // true when ro.product.cpu.abilist32 is not empty: 32-bit code runs natively
	PackABI    string   `json:"pack_abi"`   // what install packs for here: arm64-v8a, x86_64 (an emulator's test build), or "" (32-bit)
}

// The states a device has here that adb has no word for.
const (
	Asking       = "asking"        // adb lists it, and it has not said yet what it is; only in the lists Devices gives on the way
	NotAnswering = "not answering" // adb lists it as a device, but it did not answer
)

// PackABIFor is the 64-bit ABI install packs an app for on a device with these ABIs, in
// the device's order of preference: the first of arm64-v8a and x86_64. An x86_64 emulator
// lists x86_64 first and gets an x86_64 test build. "" is a device without either: a
// 32-bit one, which runs the app's own code and needs nothing from arm32on64.
func PackABIFor(abis []string) string {
	for _, abi := range abis {
		if abi == "arm64-v8a" || abi == "x86_64" {
			return abi
		}
	}
	return ""
}

// NotReady says why a device adb lists cannot be used yet, and what makes it ready, in
// one sentence; "" for a ready one. Every part of arm32on64 says it in these words.
func NotReady(d Device) string {
	// A device on Wi-Fi (an address and port, or the name wireless debugging pairs under)
	// is reconnected with adb connect, not with a cable.
	wireless := strings.Contains(d.Serial, ":") || strings.Contains(d.Serial, "._adb-tls-connect.")
	switch d.State {
	case "device":
		return ""
	case "unauthorized":
		return d.Serial + " waits for USB debugging to be allowed: unlock it and confirm the prompt on its screen"
	case "authorizing", "connecting":
		return d.Serial + " is still connecting: wait a moment and try again"
	case Asking:
		return d.Serial + " has not said yet what it is: wait a moment"
	case NotAnswering:
		if wireless {
			return d.Serial + " does not answer: wake it and check that it is on this Wi-Fi, then run `adb connect " + d.Serial + "` again"
		}
		// An emulator has no cable.
		if strings.HasPrefix(d.Serial, "emulator-") {
			return d.Serial + " does not answer: start the emulator again"
		}
		return d.Serial + " does not answer: unlock it, or unplug it and plug it in again"
	case "offline":
		if wireless {
			return d.Serial + " is offline: run `adb connect " + d.Serial + "` again, or pair it again in its wireless debugging settings"
		}
		return d.Serial + " is offline: unplug it and plug it in again"
	case "no permissions":
		return "this computer does not let adb use " + d.Serial + ": add a udev rule for it " +
			"(https://developer.android.com/studio/run/device) and plug it in again"
	case "bootloader", "recovery", "rescue", "sideload":
		return d.Serial + " is in its " + d.State + " mode: start Android on it normally"
	}
	return d.Serial + " is " + d.State + ": reconnect it"
}

// ApkInfo is what Inspect reads from an app file without changing it.
type ApkInfo struct {
	Path        string   `json:"path"`                // the file that was read: .apk, .apks, .xapk or .apkm; "" for an app packed only to be installed
	Package     string   `json:"package"`             // the package name, which stays the same after packing
	Label       string   `json:"label"`               // the app's name as the launcher shows it (default locale)
	VersionName string   `json:"version_name"`        // the version people read, such as "2.4.1"
	VersionCode int64    `json:"version_code"`        // the version Android compares on update
	MinSDK      int      `json:"min_sdk"`             // the oldest Android the app accepts
	TargetSDK   int      `json:"target_sdk"`          // the Android behaviour the app asks for
	ABIs        []string `json:"abis"`                // native code folders found, such as "armeabi-v7a"
	Has64       bool     `json:"has64"`               // true when the app already has arm64-v8a code and needs no packing
	Packed      bool     `json:"packed"`              // true when the file was already packed by this tool
	PackedBy    string   `json:"packed_by,omitempty"` // the version of this tool that packed it, when it says
	Partial     bool     `json:"partial,omitempty"`   // true for the base of an app in several APKs that came without them, and has no native code
	Engine      string   `json:"engine"`              // what its native code was made with: one of the Engine names below, or ""
	Splits      []string `json:"splits,omitempty"`    // the split APKs of a bundle, base first
	OBBs        []string `json:"obbs,omitempty"`      // the expansion files a bundle carries
	// NotCarried are a bundle's other files for the phone's storage (Android/data/...): neither packing nor an install
	// puts them anywhere.
	NotCarried []string `json:"not_carried,omitempty"`
	SizeBytes  int64    `json:"size_bytes"` // the size of everything that gets installed
	IconPNG    []byte   `json:"-"`          // the launcher icon, when one can be read as PNG
	// Backup is what the file says of itself when it is a backup (Service.Backup) rather than an app file.
	Backup *Saved `json:"backup,omitempty"`
	// Vulkan says why the app's 32-bit code cannot start without Vulkan, by the rule packing goes by: a library of it links
	// libvulkan.so, or its engine is Godot 4.0 to 4.3. "" when it can, and from anything but Inspect, which reads every
	// 32-bit library for it.
	Vulkan string `json:"vulkan,omitempty"`
}

// LeftOut names the files that are not carried in one line, and "" when there are none. It is a line of a pack's and an
// install's changes.
func (i ApkInfo) LeftOut() string {
	n := len(i.NotCarried)
	switch n {
	case 0:
		return ""
	case 1:
		return "not carried: " + i.NotCarried[0] + ", which the bundle has for the phone's storage"
	}
	return fmt.Sprintf("not carried: %s and %d more, which the bundle has for the phone's storage", i.NotCarried[0], n-1)
}

// Verdict is what an app file means for a phone that runs 64-bit code only.
type Verdict string

// The verdicts there are.
const (
	NeedsPacking Verdict = "needs packing" // it has 32-bit ARM code only: the app arm32on64 is for
	RunsAsIs     Verdict = "runs as it is" // it has 64-bit code, or no native code at all
	PackedBefore Verdict = "packed"        // arm32on64 packed it: it installs as it is, and packing it again renews its runtime
	IsBackup     Verdict = "backup"        // Service.Backup made it: Restore puts it on a device
	CannotPack   Verdict = "cannot pack"   // it has nothing the runtime could run
)

// Verdict says whether the app runs as it is, needs packing or cannot be packed, and why in words that follow "yes: "
// or "no: ". Every part of arm32on64 goes by it.
func (i ApkInfo) Verdict() (Verdict, string) {
	// In this order: a packed app has 64-bit code too, and that is not why it needs nothing.
	switch {
	case i.Backup != nil:
		return IsBackup, "a backup from " + i.Backup.Created.Local().Format("2 January 2006") + ", which `arm32on64 restore` puts on a phone"
	case i.Packed:
		return PackedBefore, strings.TrimSpace("packed already by arm32on64 "+i.PackedBy) + ": it installs as it is, and packing it again renews its runtime"
	case i.Has64:
		return RunsAsIs, "it has 64-bit code, and runs on 64-bit phones as it is"
	case i.Partial:
		return CannotPack, "it was made as the base of an app in several APKs, and its native code may be in another of them"
	case len(i.ABIs) == 0:
		return RunsAsIs, "it has no native code, and runs on any phone as it is"
	}
	for _, abi := range i.ABIs {
		// Of either age: what the runtime runs.
		if abi == "armeabi-v7a" || abi == "armeabi" {
			return NeedsPacking, "it only has 32-bit ARM code, and runs on 64-bit-only phones once packed"
		}
	}
	return CannotPack, "it has no ARM code (only " + strings.Join(i.ABIs, ", ") + "), and packing cannot make it run on a phone"
}

// What an app's native code was made with, as ApkInfo.Engine names it. The settings for
// Unity depend on it, and the bootstrap sends an Apportable app's loads of its libraries by their
// path to the runtime; the others tell people what they are looking at.
const (
	EngineUnityIL2CPP = "unity-il2cpp" // Unity, its scripts compiled to native code
	EngineUnityMono   = "unity-mono"   // Unity, its scripts run by Mono
	EngineUnreal      = "unreal"       // Unreal Engine
	EngineGodot       = "godot"        // Godot
	EngineCocos       = "cocos2d"      // Cocos2d-x and Cocos Creator
	EngineLibGDX      = "libgdx"       // libGDX, a Java framework with native parts
	EngineFlutter     = "flutter"      // Flutter
	EngineQt          = "qt"           // Qt
	EngineSDL         = "sdl"          // SDL, under many ports of desktop games
	EngineApportable  = "apportable"   // Apportable, which brought iOS apps to Android; its apps load copies of their libraries
	EngineNative      = "native"       // native code none of the above is known by
)

// Settings are the runtime's switches for one app. Keys are the names below; a value of ""
// means "the default". Packing writes them into the app; Set changes them on a device
// without a new install.
type Settings map[string]string

// The settings keys. Every key is documented in docs/settings.md, and nothing else is read.
const (
	KeyFrameRate   = "framerate"   // "auto" (follow the display), "0" (leave the app's cap), or a rate such as "60"
	KeyPacing      = "pacing"      // "on" or "off": hold each frame to whole display refreshes
	KeyLatency     = "latency"     // "normal" or "low": start each frame as late as it can, so that touches show sooner
	KeyUnityFPS    = "unityfps"    // "off", "auto" or a rate: raise a Unity app's own frame cap
	KeyScale       = "scale"       // percent of the window's width and height the app draws its frames with, or "auto"
	KeyUpscale     = "upscale"     // "fsr", "nis" or "linear": what enlarges frames drawn with a scale under 100
	KeySharpness   = "sharpness"   // 0 to 100: how much fsr and nis sharpen
	KeyAntialias   = "antialias"   // "off", "fxaa" or "smaa": smooth the stairs on slanted edges
	KeyBrightness  = "brightness"  // percent of what the app draws, as the two below
	KeyContrast    = "contrast"    // percent, around the middle grey
	KeySaturation  = "saturation"  // percent, 0 for greys alone
	KeyHUD         = "hud"         // "on" or "off": draw frame rate and frame times on the app's screen
	KeyAccuracy    = "accuracy"    // "fast" (default) or "exact": exact turns the CPU shortcuts off
	KeyCodeCache   = "codecache"   // "on" (default) or "off": keep translated code for the app's next start
	KeyVulkan      = "vulkan"      // "auto" (default), "on" or "off": give the app's 32-bit code the Vulkan library
	KeyStats       = "stats"       // "on" or "off": log performance every five seconds
	KeyTrace       = "trace"       // "on" or "off": log signals, library loads, calls to the phone and hang dumps
	KeyRaiseTarget = "raisetarget" // packing only: "on" (default) raises a target SDK too low to install
)

// PackOptions says what to pack and how.
type PackOptions struct {
	Input    string   `json:"input"`              // the app file to read
	Output   string   `json:"output,omitempty"`   // where to write the packed file; "" puts it next to the input
	HostABI  string   `json:"host_abi,omitempty"` // "arm64-v8a" for phones; "x86_64" only for testing on an emulator
	Settings Settings `json:"settings,omitempty"` // written into the packed app
	// AsIs is for Install only: the app file goes on the device unchanged, without packing,
	// for an app that needs none (one with 64-bit code, or with no native code at all).
	AsIs bool `json:"as_is,omitempty"`
	// Device is for Plan only: the device the app is to be installed on, which decides the certificate it is signed with,
	// as Install decides it. "" plans a pack to a file.
	Device string `json:"device,omitempty"`
	// OtherPublisher is for Install only: the app goes over a packed app on the device also when that one was made from
	// another publisher's app, and so gets its data. Without it, Install stops with a PublisherError.
	OtherPublisher bool `json:"other_publisher,omitempty"`
}

// PackResult describes the packed app.
type PackResult struct {
	Output  string   `json:"output"`            // the file written: an .apk, or an .apks for a bundle
	Files   []string `json:"files"`             // every APK inside it, base first, as an install takes them
	Info    ApkInfo  `json:"info"`              // the packed app as Inspect would read it
	Changes []string `json:"changes"`           // one plain line per change made, such as "target SDK 22 raised to 24"
	NewKey  string   `json:"new_key,omitempty"` // the signing key's file, when this pack made it: worth a copy (KeyInfo)
	// Replaced says the output replaced a file packed earlier; no other file is ever replaced.
	Replaced bool `json:"replaced"`
}

// PackPlan is what packing an app file would do, before anything is written.
type PackPlan struct {
	HostABI   string   `json:"host_abi"`   // what it is packed for: arm64-v8a, or x86_64 for an emulator's test build
	MinSDK    int      `json:"min_sdk"`    // the packed app's minimum SDK
	TargetSDK int      `json:"target_sdk"` // the packed app's target SDK
	Changes   []string `json:"changes"`    // what Pack will do, a line for each of its Changes (Planned)
}

// StorageGiven is how an InstallResult with Storage says so to a person.
const StorageGiven = "storage access given, as Android gave an app this old with its install"

// StorageForFolders is how a RestoreResult with Storage says so.
const StorageForFolders = "storage access given, which the app needs for its folders"

// InstallResult describes an install on a device.
type InstallResult struct {
	Pack    PackResult `json:"pack"`           // what was packed and installed
	Serial  string     `json:"serial"`         // the device it went to
	Updated bool       `json:"updated"`        // true when an earlier install was updated and its data kept
	OBBs    []string   `json:"obbs,omitempty"` // expansion files copied to the device
	// OBBsKept are the expansion files that were not copied, as the device has the same ones from an earlier install.
	OBBsKept []string `json:"obbs_kept,omitempty"`
	// Storage is true when the app was given the shared storage with the install, as an app
	// made before Android 6 expects to have it when it starts.
	Storage bool `json:"storage"`
	// Shadowed are the settings given for the packed file that a value on the device goes over: the app runs with that
	// one ("Which value wins" in docs/settings.md).
	Shadowed []Shadowed `json:"shadowed,omitempty"`
}

// Shadowed is a setting packed into an app that a value on the device goes over.
type Shadowed struct {
	Key    string `json:"key"`    // the setting
	Packed string `json:"packed"` // the value packed into the app
	Runs   string `json:"runs"`   // the value the app runs with
	Source string `json:"source"` // where that one comes from: SourceDevice or SourceProperty
}

// Words say it in a sentence.
func (s Shadowed) Words() string {
	if s.Source == SourceProperty {
		return fmt.Sprintf("%s=%s went into the app, and a system property goes over it with %s until the device restarts", s.Key, s.Packed, s.Runs)
	}
	return fmt.Sprintf("%s=%s went into the app, and %s, set on this device, goes over it", s.Key, s.Packed, s.Runs)
}

// InstalledApp is a packed app found on a device.
type InstalledApp struct {
	Package        string   `json:"package"`           // the package name
	Label          string   `json:"label"`             // the app's name
	VersionName    string   `json:"version_name"`      // the app's own version
	RuntimeVersion string   `json:"packer_version"`    // the version of this tool that packed it
	Engine         string   `json:"engine"`            // as ApkInfo.Engine, found when it was packed; "" when packed before it was kept
	Outdated       bool     `json:"outdated"`          // true when an older version of this tool packed it: Refresh gives it this one's runtime
	Native         bool     `json:"native"`            // true when the device runs its 32-bit code itself, without the runtime: no setting applies
	Settings       Settings `json:"settings"`          // the settings in effect: packed ones, with the device's changes over them
	Problem        string   `json:"problem,omitempty"` // why the app's settings, engine and packer could not be read, such as an app that stops when it starts; "" when they were
	// Sources says, for each key of Settings, where its value comes from: SourcePacked,
	// SourceDevice or SourceProperty. A key with no entry runs with its default.
	Sources map[string]string `json:"sources"`
	// Controls is how many places its game controller's mapping has (Controller); 0 for none.
	Controls int `json:"controls,omitempty"`
	// Vulkan says why the app's 32-bit code cannot start without Vulkan, as packing found it, and "" when it can or packing
	// did not say: with the vulkan setting at auto the runtime gives it Vulkan then.
	Vulkan string `json:"vulkan,omitempty"`
	// Unread are the settings of this version that the app's runtime does not read, such as vulkan in an app packed
	// before 0.7.0, or with a runtime without Vulkan: Refresh gives it a runtime that does. Waiting are those of them given a value, packed, set or by a
	// property, which apply once it is refreshed.
	Unread  []string `json:"unread,omitempty"`
	Waiting Settings `json:"waiting,omitempty"`
}

// Refreshable reports whether the app has something to gain from this version's runtime: an older version packed it, or it
// does not get as far as saying which one did.
func (a InstalledApp) Refreshable() bool { return a.Outdated || a.Problem != "" }

// Where a packed app's setting comes from, lowest first: a later source wins.
const (
	SourcePacked   = "packed"   // written into the app when it was packed
	SourceDevice   = "device"   // saved on the device by Set, in the app's own data; lasts until it is uninstalled
	SourceProperty = "property" // a debug.arm32on64 system property, set over adb; lasts until the device restarts
)

// Step reports progress: Name is a short phrase such as "Signing", and Done of Total says
// how far it is (Total is 0 when the step cannot tell).
type Step struct {
	Name  string `json:"name"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	Bytes bool   `json:"bytes,omitempty"` // Done and Total count bytes, worth showing as sizes; otherwise parts of the work
	// While expansion files or data are copied: an app that was there before still has all of what it had, and goes on
	// with that if the work ends here. False for a new app, and once a file had to go to make room for its new one.
	Keeps bool `json:"keeps,omitempty"`
	// The last part, which goes on to its end when the work is told to stop, so that nothing stays halfway: whoever ends
	// the program waits for it.
	Ends bool `json:"ends,omitempty"`
	// What the device asks the person while the step waits for their answer there, and how to answer: the step goes on
	// once they have. Empty while nothing is asked.
	Asks string `json:"asks,omitempty"`
}

// ClearStep is the step of work that did not get there, which clears away what it copied to the device: it goes on to its
// end also when the work is told to stop, so that nothing of the copy stays, and whoever ends the program waits for it.
const ClearStep = "Clearing away the copy"

// SetResult is what Set did.
type SetResult struct {
	Package  string   `json:"package"`
	Serial   string   `json:"serial"`
	Settings Settings `json:"settings"` // as they were saved; "" put a setting back to the packed value
	// Removed are the Android properties that went over these settings, taken away so that the settings apply.
	Removed []Property `json:"removed_properties,omitempty"`
	// Unread are the settings given that the app's runtime does not read: they apply once Refresh gave it a newer one.
	Unread []string `json:"unread,omitempty"`
}

// Property is an Android property that sets the runtime's behaviour (debug.arm32on64.*).
type Property struct {
	Name     string `json:"name"`
	Value    string `json:"value"`     // what it was set to
	EveryApp bool   `json:"every_app"` // it was for every packed app on the device, not for one
}

// Notes says what Set did beside saving the settings, one sentence each, in the words every part of arm32on64 uses.
func (r SetResult) Notes() []string {
	var out []string
	for _, p := range r.Removed {
		note := "removed the device property " + p.Name + "=" + p.Value + ", which went over it"
		// The other apps lose it too.
		if p.EveryApp {
			note += " in every packed app"
		}
		out = append(out, note)
	}
	// Saved all the same: a refresh keeps the app's data, the setting among it.
	if len(r.Unread) > 0 {
		out = append(out, "its runtime does not read "+strings.Join(r.Unread, " or ")+": a refresh gives it one that does, and keeps the setting")
	}
	return out
}

// Service is every action. A method returns an error whose text is one plain sentence a
// person can act on; the command line prints it and the terminal interface shows it.
type Service interface {
	// Devices lists the devices adb can see, with what each runs natively. got, when it is
	// not nil, is given the list as it grows: at once with what adb says, the devices still
	// being asked in the state Asking, then again as each has answered or had its time. It
	// is called by one goroutine at a time, with a list of its own each time, and not any
	// more once Devices has returned.
	Devices(ctx context.Context, got func([]Device)) ([]Device, error)
	// Inspect reads an app file and says what it is and whether it needs packing.
	Inspect(ctx context.Context, path string) (ApkInfo, error)
	// Pack writes a packed copy of an app file. PackResult.NewKey is filled in with an error
	// too, here and in Install: the key is made once, whatever happens after.
	Pack(ctx context.Context, opts PackOptions, progress func(Step)) (PackResult, error)
	// Plan says what Pack would do with the same options, and writes nothing. It refuses
	// what Pack refuses; it makes no signing key.
	Plan(ctx context.Context, opts PackOptions) (PackPlan, error)
	// Install packs an app file and installs it on a device, expansion files included.
	Install(ctx context.Context, serial string, opts PackOptions, progress func(Step)) (InstallResult, error)
	// List finds the packed apps installed on a device.
	List(ctx context.Context, serial string) ([]InstalledApp, error)
	// Set changes one packed app's settings on a device; they apply from its next start and
	// last until it is uninstalled. Android properties that would go over them are removed.
	Set(ctx context.Context, serial, pkg string, s Settings) (SetResult, error)
	// Report collects one packed app's logs, performance and hang dumps from a device into
	// a zip, with names and account details left out, and returns its path. out is the zip
	// file when it ends in .zip and is no folder, else the folder it goes in.
	Report(ctx context.Context, serial, pkg, out string) (string, error)
	// Starter starts an installed app (extras.go).
	Starter
	// Controller reads and changes the game controller's mapping of a packed app (controls.go).
	Controller
	// Mover takes apps and their data from one phone to another, and keeps the packed ones up to date (backup.go).
	Mover
	// KeyKeeper shows, exports and imports the signing key (extras.go).
	KeyKeeper
	// Updater keeps arm32on64 itself up to date (update.go).
	Updater
}
