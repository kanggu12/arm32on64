package sign

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// countdown is a context that ends after being asked n times whether it has: a stop in the
// middle of the work, at the same place every time.
type countdown struct {
	context.Context
	n *int
}

// Err counts, and ends at zero.
func (c countdown) Err() error {
	if *c.n--; *c.n < 0 {
		return context.Canceled
	}
	return nil
}

// TestStopWhileSigning stops wherever signing is when the person asks.
func TestStopWhileSigning(t *testing.T) {
	dir := t.TempDir()
	in, k := unsigned(t, dir), testKey(t)
	// How often a whole run asks.
	const many = 1 << 30
	n := many
	if err := signFile(countdown{context.Background(), &n}, in, filepath.Join(dir, "whole.apk"), k, 21); err != nil {
		t.Fatal(err)
	}
	asked := many - n
	if asked < 10 {
		t.Fatalf("asked only %d times", asked)
	}
	// Stopped at the start, at places through the work, and right before the end.
	for _, at := range []int{0, 1, asked / 4, asked / 2, 3 * asked / 4, asked - 1} {
		n := at
		if err := signFile(countdown{context.Background(), &n}, in, filepath.Join(dir, "stopped.apk"), k, 21); !errors.Is(err, context.Canceled) {
			t.Errorf("stopped after %d of %d: %v", at, asked, err)
		}
	}
}
