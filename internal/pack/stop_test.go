package pack

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
)

// TestStopLeavesNothing stops at each step of packing: the error says so, and neither the
// packed file nor a work folder is left beside the app.
func TestStopLeavesNothing(t *testing.T) {
	for _, at := range []string{"Adding the runtime", "Signing"} {
		dir := t.TempDir()
		o := options(t, sampleAPK(t, dir))
		before, _ := os.ReadDir(dir)
		ctx, stop := context.WithCancel(context.Background())
		o.Progress = func(s core.Step) {
			if s.Name == at {
				stop()
			}
		}
		if _, err := Pack(ctx, o); !errors.Is(err, context.Canceled) {
			t.Errorf("stopped at %s: %v", at, err)
		}
		stop()
		if after, _ := os.ReadDir(dir); len(after) != len(before) {
			t.Errorf("stopped at %s, left %v", at, after)
		}
	}
}
