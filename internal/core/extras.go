package core

import (
	"context"
	"time"
)

// Starter starts an installed app, so that a person sees it run right after an install
// or a change of settings.
type Starter interface {
	// Start opens the app's launcher activity on the device.
	Start(ctx context.Context, serial, pkg string) error
}

// KeyInfo describes the key packed apps are signed with.
type KeyInfo struct {
	Exists      bool      `json:"exists"`      // false until the first pack makes one
	Fingerprint string    `json:"fingerprint"` // the certificate's SHA-256, as lowercase hex, as apksigner prints it
	Algorithm   string    `json:"algorithm"`   // such as "RSA 3072"
	Created     time.Time `json:"created"`     // when it was made or imported
	Path        string    `json:"path"`        // where it is kept
}

// KeyKeeper shows, exports and imports the signing key. Android updates an app only
// with one signed by the same key, so the key is what lets packed apps be updated, also
// from another computer.
type KeyKeeper interface {
	// KeyInfo describes the key, or says there is none yet.
	KeyInfo(ctx context.Context) (KeyInfo, error)
	// ExportKey writes the key to path, encrypted with password. It never replaces a file.
	ExportKey(ctx context.Context, path, password string) error
	// ImportKey replaces the key with the one at path, which password opens. The key it
	// replaces is kept beside it, in the file returned; "" when there was none to replace.
	ImportKey(ctx context.Context, path, password string) (string, error)
}

// Defaults returns the value each setting has when it is not set: what packing writes
// when nothing is changed, and what "" means everywhere.
func Defaults() Settings {
	out := Settings{}
	for _, k := range SettingKeys {
		out[k] = settingInfo[k].Default
	}
	return out
}
