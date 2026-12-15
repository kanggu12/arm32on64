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

// Permission is what a caller of the provider must hold: the shell has it, apps cannot
// get it. Over adb, the provider reads the app's reports and writes its expansion files,
// which Android 11 and later keep from the shell.
const Permission = "android.permission.DUMP"

// MinSDK is the oldest Android a packed app installs on, 7.0. From there on Android starts
// an app with its 32-bit code where the phone runs that, as the manifest asks
// (use32bitAbi). Every phone with an older Android runs 32-bit code, but would pick the
// runtime's 64-bit code over it: there the app as it came is the better one.
const MinSDK = 24
