package fake

import (
	"context"
	"fmt"

	"github.com/kanggu12/arm32on64/internal/core"
)

// app is a packed app on a device, or an error as the real service words it. s.mu is held.
func (s *Service) app(serial, pkg string) (int, error) {
	for i, a := range s.apps[serial] {
		if a.Package != pkg {
			continue
		}
		// As the real service refuses: nothing there reads a mapping.
		if a.Native {
			return 0, fmt.Errorf("%s runs %s's 32-bit code itself, without the runtime: a controller's mapping changes nothing there", serial, pkg)
		}
		return i, nil
	}
	return 0, fmt.Errorf("%s is not a packed app on %s", pkg, serial)
}

// Controls gives an app's made-up mapping.
func (s *Service) Controls(ctx context.Context, serial, pkg string) (core.ControlsResult, error) {
	// A planned failure stands for an app that stops when it starts.
	if err := s.failed("Controls"); err != nil {
		return core.ControlsResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.app(serial, pkg); err != nil {
		return core.ControlsResult{}, err
	}
	return core.ControlsResult{Package: pkg, Serial: serial, Controls: s.controls[[2]string{serial, pkg}]}, nil
}

// SetControls keeps a mapping for an app, as the written file reads back; an empty one removes it.
func (s *Service) SetControls(ctx context.Context, serial, pkg string, c core.Controls) (core.ControlsResult, error) {
	// A planned failure stands for an app that refused the mapping.
	if err := s.failed("SetControls"); err != nil {
		return core.ControlsResult{}, err
	}
	// What the app keeps is the file, read again: places as it writes them.
	kept, err := core.ParseControls(c.Text())
	if err != nil {
		return core.ControlsResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.app(serial, pkg)
	if err != nil {
		return core.ControlsResult{}, err
	}
	if s.controls == nil {
		s.controls = map[[2]string]core.Controls{}
	}
	s.controls[[2]string{serial, pkg}] = kept
	s.apps[serial][i].Controls = kept.Count()
	return core.ControlsResult{Package: pkg, Serial: serial, Controls: kept}, nil
}
