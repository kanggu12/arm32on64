package fake

import (
	"context"

	"github.com/kanggu12/arm32on64/internal/core"
)

// LatestRelease answers with Newest, and that there is none without it.
func (s *Service) LatestRelease(ctx context.Context, now bool) (core.Release, error) {
	if err := s.failed("LatestRelease"); err != nil {
		return core.Release{}, err
	}
	r := s.Newest
	r.Fresh = true
	return r, nil
}

// UpdateTool goes through a download that is none, to Newest; in the container image (Newest.Image), it names the image
// of Newest instead.
func (s *Service) UpdateTool(ctx context.Context, progress func(core.Step)) (core.Updated, error) {
	if s.Newest.Image != "" {
		if err := s.failed("UpdateTool"); err != nil {
			return core.Updated{}, err
		}
		// Nothing is downloaded or put anywhere there.
		out := core.Updated{From: s.Newest.Running, To: s.Newest.Running, Page: s.Newest.Page, Image: s.Newest.Image}
		if s.Newest.Newer {
			out.Newest = s.Newest.Version
		}
		return out, nil
	}
	if err := s.walk(ctx, []string{"Downloading arm32on64 " + s.Newest.Version}, progress); err != nil {
		return core.Updated{}, err
	}
	if err := s.failed("UpdateTool"); err != nil {
		return core.Updated{}, err
	}
	out := core.Updated{From: s.Newest.Running, To: s.Newest.Version, Path: "/home/user/.local/bin/arm32on64", Page: s.Newest.Page}
	if !s.Newest.Newer {
		// The one that runs is the newest: nothing was put anywhere.
		out.To, out.Path = out.From, ""
	}
	return out, nil
}
