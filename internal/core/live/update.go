package live

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/update"
)

// releases is where new versions come from. Tests have a server of their own.
var releases = update.From

// LatestRelease says which release is the newest, asking GitHub no more than once a day unless it is asked for now.
func (s *Service) LatestRelease(ctx context.Context, now bool) (core.Release, error) {
	src := releases(s.opts.Version)
	// The image is named whatever else is known: a script that asks sees where a newer release would come from.
	out := core.Release{Running: s.opts.Version, Source: update.FromSource(s.opts.Version), Image: update.Image()}
	known := update.Recall()
	if !now && (os.Getenv(update.Off) != "" || out.Source) {
		return out, nil
	}
	// On macOS no newer release has a build: a look by itself has nothing to tell, and one asked for says so, and neither
	// asks GitHub.
	if err := src.Ended(); err != nil {
		if now {
			return out, err
		}
		return out, nil
	}
	if now || known.Due(time.Now()) {
		var err error
		if known, err = src.Look(ctx); err != nil {
			return out, err
		}
		out.Fresh = true
	}
	if known.Version != "" {
		out.Version, out.Newer, out.Page = known.Version, src.IsNewer(known.Version), update.Releases+"/tag/v"+known.Version
	}
	return out, nil
}

// UpdateTool puts the newest release in place of the executable that runs, or in the container image says which image
// to pull.
func (s *Service) UpdateTool(ctx context.Context, progress func(core.Step)) (core.Updated, error) {
	if update.FromSource(s.opts.Version) {
		return core.Updated{}, fmt.Errorf("this arm32on64 was built from the source (%s): update the source and build it again", s.opts.Version)
	}
	r, err := s.LatestRelease(ctx, true)
	if err != nil {
		return core.Updated{}, err
	}
	// In the container image, its name: a script sees that nothing is put in place there.
	out := core.Updated{From: s.opts.Version, To: s.opts.Version, Page: r.Page, Image: r.Image}
	if !r.Newer {
		return out, nil
	}
	if r.Image != "" {
		// In the container image the program takes no other's place, and would be gone with the container: the newer
		// release comes with the image, which the person pulls and runs instead.
		out.Newest = r.Version
		return out, nil
	}
	name := "Downloading arm32on64 " + r.Version
	if out.Path, err = releases(s.opts.Version).Install(ctx, r.Version, func(done, total int64) { step(progress, name, done, total) }); err != nil {
		return core.Updated{}, err
	}
	out.To = r.Version
	return out, nil
}
