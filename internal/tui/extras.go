package tui

import (
	"context"
	"time"
)

// Version is this build's version, as the header shows it beside the name;
// the command line sets it from its own before Run.
var Version = "dev"

// Starter is a service that can start an installed app on a device. The
// screen offers "start" after an install and on an app's page only when
// the service has it.
type Starter interface {
	// Start opens the app's launcher activity on the device.
	Start(ctx context.Context, serial, pkg string) error
}

// KeyInfo describes the key packed apps are signed with.
type KeyInfo struct {
	Exists      bool      // false until the first pack makes one
	Fingerprint string    // the certificate's SHA-256, as hex
	Algorithm   string    // such as "RSA 3072"
	Created     time.Time // when it was made or imported
	Path        string    // where it is kept
}

// KeyKeeper is a service that can show, export and import the signing key.
// The signing key screen offers what the service has.
type KeyKeeper interface {
	// KeyInfo describes the key, or says there is none yet.
	KeyInfo(ctx context.Context) (KeyInfo, error)
	// ExportKey writes the key to path, encrypted with password.
	ExportKey(ctx context.Context, path, password string) error
	// ImportKey replaces the key with the one at path, which password opens.
	ImportKey(ctx context.Context, path, password string) error
}
