// Package bootstrap holds the dex file of the bootstrap provider that packing adds to
// every app: bootstrap/src is its source and bootstrap/build.sh makes bootstrap.dex here.
// The dex is kept in the repository, so that building the tool needs no JDK.
package bootstrap

import _ "embed"

// Dex is the bootstrap provider, compiled for Android 7 and later (MinSDK).
//
//go:embed bootstrap.dex
var Dex []byte

// Class is the provider's class, as the manifest names it.
const Class = "arm32on64.Bootstrap"

// AuthoritySuffix follows the package name in the provider's authority, which must be
// unique on a device: <package>.arm32on64.
const AuthoritySuffix = ".arm32on64"

// Permission is what a caller of the provider must hold: the shell has it, apps cannot
// get it. Over adb, the provider reads the app's reports and writes its expansion files,
// which Android 11 and later keep from the shell.
const Permission = "android.permission.DUMP"

// MinSDK is the oldest Android a packed app installs on, 7.0. From there on Android starts
// an app with its 32-bit code where the phone runs that, as the manifest asks
// (use32bitAbi). Every phone with an older Android runs 32-bit code, but would pick the
// runtime's 64-bit code over it: there the app as it came is the better one.
const MinSDK = 24
