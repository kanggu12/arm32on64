package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// askedService is the made-up service that remembers whether a device was asked anything.
type askedService struct {
	*fake.Service
	asked *bool
}

func (s askedService) Devices(ctx context.Context, got func([]core.Device)) ([]core.Device, error) {
	*s.asked = true
	return s.Service.Devices(ctx, got)
}

func (s askedService) Set(ctx context.Context, serial, pkg string, set core.Settings) (core.SetResult, error) {
	*s.asked = true
	return s.Service.Set(ctx, serial, pkg, set)
}

func (s askedService) Start(ctx context.Context, serial, pkg string) error {
	*s.asked = true
	return s.Service.Start(ctx, serial, pkg)
}

func (s askedService) Report(ctx context.Context, serial, pkg, out string) (string, error) {
	*s.asked = true
	return s.Service.Report(ctx, serial, pkg, out)
}

// TestWrongCommandLineExitsTwo gives exit status 2 for a package name that is none and for
// a setting only packing takes, before any device is asked.
func TestWrongCommandLineExitsTwo(t *testing.T) {
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"start", "bad name"}, "is not a package name"},
		{[]string{"report", "bad name"}, "is not a package name"},
		{[]string{"set", "bad name", "hud=on"}, "is not a package name"},
		{[]string{"set", "org.example.marblerun", "raisetarget=off"}, "only applies when packing"},
	} {
		asked := false
		// No -s and no $ANDROID_SERIAL: the device would be looked for first.
		code, _, errOut := runWith(t, askedService{fake.New(), &asked}, c.args...)
		if code != 2 || !strings.Contains(errOut, c.says) || asked {
			t.Errorf("%v: exit %d, device asked %v, said %q", c.args, code, asked, errOut)
		}
	}
}
