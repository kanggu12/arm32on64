// Package bootstrap holds the dex file of the bootstrap provider that packing adds to
// every app: bootstrap/src is its source and bootstrap/build.sh makes bootstrap.dex here.
// The dex is kept in the repository, so that building the tool needs no JDK.
package bootstrap

import (
	_ "embed"
	"regexp"
)

// Dex is the bootstrap provider, compiled for Android 7 and later (MinSDK).
//
//go:embed bootstrap.dex
var Dex []byte

// Class is the provider's class, as the manifest names it.
const Class = "arm32on64.Bootstrap"

// AuthoritySuffix follows the package name in the provider's authority, which must be
// unique on a device: <package>.arm32on64.
const AuthoritySuffix = ".arm32on64"

// OwnerClass is the provider through which whoever holds the key the app is signed with, arm32on64's app on the phone,
// reads the app's reports and opens its settings panel, once it has signed a question with that key. Any app may call
// it, as no app can hold Permission; it takes a caller only after that.
const OwnerClass = "arm32on64.Owner"

// OwnerSuffix follows the package name in that provider's authority: <package>.arm32on64.owner.
const OwnerSuffix = ".arm32on64.owner"

// PanelClass is the settings screen on the phone, an activity of the bootstrap's that the shortcut "arm32on64 settings"
// on the app's icon opens.
const PanelClass = "arm32on64.Panel"

// PanelTheme is the screen's theme, Android's own Theme.Translucent.NoTitleBar: a window with nothing of its own in it,
// through which the app stays in sight. The screen draws all the rest itself.
const PanelTheme = 0x01030010

// PanelOrientation is android:screenOrientation "behind": the screen takes the orientation of the app's screen under it,
// so that opening it never turns the screen.
const PanelOrientation = 3

// PanelChanges are the changes the screen takes without being started again (android:configChanges): a turn, a new size,
// a keyboard, dark mode, another language, density or font size. The app's own screens keep theirs.
const PanelChanges = 0x50007FFC

// obbName is what an expansion file may be called, the provider's own pattern (OBB_NAME in its source): a plain file
// name that ends in .obb, of letters of any language, digits, dots, dashes, underscores and spaces.
const obbName = `[\p{L}\p{N}_][\p{L}\p{M}\p{N}._ -]*\.[oO][bB][bB]`

// obbNameBytes is the longest such name: a file system takes 255 bytes, and a copy on its way has a longer one.
const obbNameBytes = 250

// obbPattern is obbName for a whole name.
var obbPattern = regexp.MustCompile(`^(?:` + obbName + `)$`)

// TakesOBB reports whether the provider takes an expansion file of that name. What it would refuse is refused when the
// app file is opened, before anything is packed or installed.
func TakesOBB(name string) bool { return len(name) <= obbNameBytes && obbPattern.MatchString(name) }

// NoRuntimeNote is the file the bootstrap writes in the app's report folder where no library of the app went through
// the runtime by the time the app's first screen went (Libraries.java, NOTE), and removes once the runtime runs: report
// takes it with the runtime's logs, and its summary goes by it.
const NoRuntimeNote = "no-runtime.txt"

// NoteProcess begins the note's line that names the process it is about (Libraries.java, PROCESS), whose ID ends the names
// of the runtime's session logs.
const NoteProcess = "process: "

// Permission is what a caller of the provider must hold: the shell has it, and an app
// from a store cannot get it. Some apps that come with the phone hold it too, which the
// provider turns away itself: it takes calls of the shell, root and the app alone. Over
// adb, the provider reads the app's reports and writes its expansion files, which Android
// 11 and later keep from the shell.
const Permission = "android.permission.DUMP"

// MinSDK is the oldest Android a packed app installs on, 7.0. From there on Android starts
// an app with its 32-bit code where the phone runs that, as the manifest asks
// (use32bitAbi). Every phone with an older Android runs 32-bit code, but would pick the
// runtime's 64-bit code over it: there the app as it came is the better one.
const MinSDK = 24
