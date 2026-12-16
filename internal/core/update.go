package core

import "context"

// Release is the newest release of arm32on64.
type Release struct {
	Version string `json:"version"` // such as "0.3.0"; "" when none is known
	Running string `json:"running"` // the version that runs
	Newer   bool   `json:"newer"`   // true when it comes after the one that runs
	Page    string `json:"page"`    // where its notes are
	Source  bool   `json:"source"`  // true when the one that runs was built from the source, which no release replaces
	// Fresh is true when it was looked up for this call, and not within a day before it.
	Fresh bool `json:"-"`
}

// Updated is what UpdateTool did.
type Updated struct {
	From string `json:"from"` // the version that ran
	To   string `json:"to"`   // the version in its place
	Path string `json:"path"` // the executable
	Page string `json:"page"` // where the release's notes are
}

// Updater keeps arm32on64 itself up to date.
type Updater interface {
	// LatestRelease says which release is the newest. Asked for now, it looks it up on GitHub. Otherwise it does that at
	// most once a day, and never where the person turned it off or for a build from the source: the Release is empty then.
	LatestRelease(ctx context.Context, now bool) (Release, error)
	// UpdateTool downloads the newest release, checks it, and puts it in place of the executable that runs, which goes on
	// as it is until it ends. With no newer one it changes nothing, and From and To are the same.
	UpdateTool(ctx context.Context, progress func(Step)) (Updated, error)
}
