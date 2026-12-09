// Package core is what the command line and the terminal interface both stand on: every
// action either of them offers is one method of Service, so the two always do the same
// thing with the same checks.
package core

import "context"

// Device is one Android device that adb can see.
type Device struct {
	Serial     string   // adb's name for the device, as `adb devices` prints it
	State      string   // adb's state word: "device", "unauthorized", "offline"
	Model      string   // ro.product.model, for people to tell devices apart
	Android    string   // ro.build.version.release, such as "17"
	SDK        int      // ro.build.version.sdk, which decides what an install needs
	ABIs       []string // ro.product.cpu.abilist, in the device's order of preference
	Supports32 bool     // true when ro.product.cpu.abilist32 is not empty: 32-bit code runs natively
}

// ApkInfo is what Inspect reads from an app file without changing it.
type ApkInfo struct {
	Path        string   // the file that was read: .apk, .apks, .xapk or .apkm
	Package     string   // the package name, which stays the same after packing
	Label       string   // the app's name as the launcher shows it (default locale)
	VersionName string   // the version people read, such as "2.4.1"
	VersionCode int64    // the version Android compares on update
	MinSDK      int      // the oldest Android the app accepts
	TargetSDK   int      // the Android behaviour the app asks for
	ABIs        []string // native code folders found, such as "armeabi-v7a"
	Has64       bool     // true when the app already has arm64-v8a code and needs no packing
	Packed      bool     // true when the file was already packed by this tool
	Engine      string   // "unity-il2cpp", "unity-mono", "unreal", "cocos2d", "native" or ""
	Splits      []string // the split APKs of a bundle, base first
	OBBs        []string // the expansion files a bundle carries
	SizeBytes   int64    // the size of everything that gets installed
	IconPNG     []byte   // the launcher icon, when one can be read as PNG
}

// Settings are the runtime's switches for one app. Keys are the names below; a value of ""
// means "the default". Packing writes them into the app; Set changes them on a device
// without a new install.
type Settings map[string]string

// The settings keys. Every key is documented in docs/settings.md, and nothing else is read.
const (
	KeyFrameRate   = "framerate"   // "auto" (follow the display), "0" (leave the app's cap), or a rate such as "60"
	KeyPacing      = "pacing"      // "on" or "off": hold each frame to whole display refreshes
	KeyUnityFPS    = "unityfps"    // "off", "auto" or a rate: raise a Unity app's own frame cap
	KeyHUD         = "hud"         // "on" or "off": draw frame rate and frame times on the app's screen
	KeyAccuracy    = "accuracy"    // "fast" (default) or "exact": exact turns the unsafe speed-ups off
	KeyStats       = "stats"       // "on" or "off": log performance every five seconds
	KeyTrace       = "trace"       // "on" or "off": log signal traffic and hang dumps
	KeyRaiseTarget = "raisetarget" // packing only: "on" (default) raises a target SDK too low to install
)

// PackOptions says what to pack and how.
type PackOptions struct {
	Input    string   // the app file to read
	Output   string   // where to write the packed file; "" puts it next to the input
	HostABI  string   // "arm64-v8a" for phones; "x86_64" only for testing on an emulator
	Settings Settings // written into the packed app
}

// PackResult describes the packed app.
type PackResult struct {
	Output  string   // the file written: an .apk, or an .apks for a bundle
	Files   []string // every APK inside it, base first, as an install takes them
	Info    ApkInfo  // the packed app as Inspect would read it
	Changes []string // one plain line per change made, such as "target SDK 22 raised to 24"
}

// InstallResult describes an install on a device.
type InstallResult struct {
	Pack    PackResult // what was packed and installed
	Serial  string     // the device it went to
	Updated bool       // true when an earlier install was updated and its data kept
	OBBs    []string   // expansion files copied to the device
}

// InstalledApp is a packed app found on a device.
type InstalledApp struct {
	Package        string   // the package name
	Label          string   // the app's name
	VersionName    string   // the app's own version
	RuntimeVersion string   // the version of this tool that packed it
	Settings       Settings // the settings in effect: packed ones, with the device's changes over them
}

// Step reports progress: Name is a short phrase such as "Signing", and Done of Total says
// how far it is (Total is 0 when the step cannot tell).
type Step struct {
	Name  string
	Done  int64
	Total int64
}

// Service is every action. A method returns an error whose text is one plain sentence a
// person can act on; the command line prints it and the terminal interface shows it.
type Service interface {
	// Devices lists the devices adb can see, with what each runs natively.
	Devices(ctx context.Context) ([]Device, error)
	// Inspect reads an app file and says what it is and whether it needs packing.
	Inspect(ctx context.Context, path string) (ApkInfo, error)
	// Pack writes a packed copy of an app file.
	Pack(ctx context.Context, opts PackOptions, progress func(Step)) (PackResult, error)
	// Install packs an app file and installs it on a device, expansion files included.
	Install(ctx context.Context, serial string, opts PackOptions, progress func(Step)) (InstallResult, error)
	// List finds the packed apps installed on a device.
	List(ctx context.Context, serial string) ([]InstalledApp, error)
	// Set changes one packed app's settings on a device; they apply from its next start.
	Set(ctx context.Context, serial, pkg string, s Settings) error
	// Report collects one packed app's logs, performance and hang dumps from a device into
	// a zip in outDir, with names and account details left out, and returns its path.
	Report(ctx context.Context, serial, pkg, outDir string) (string, error)
	// Starter starts an installed app (extras.go).
	Starter
	// KeyKeeper shows, exports and imports the signing key (extras.go).
	KeyKeeper
}
