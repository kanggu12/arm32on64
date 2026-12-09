package tui

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// update writes the golden frames anew: go test ./internal/tui -update.
var update = flag.Bool("update", false, "write the golden frames anew")

// TestGoldenFrames holds every scene's frame, as text, at 80×24 and 120×40
// to the one kept in testdata/golden: a change to any screen shows in the
// review as a change to its frame.
func TestGoldenFrames(t *testing.T) {
	dir := filepath.Join("testdata", "golden")
	if *update {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, sc := range scenes {
		for _, sz := range sizes {
			name := sc.name + "-" + itoa(sz[0]) + "x" + itoa(sz[1]) + ".txt"
			got := ansi.Strip(sc.draw(sz[0], sz[1], true)) + "\n"
			path := filepath.Join(dir, name)
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Errorf("%s: %v (run with -update to write it)", name, err)
				continue
			}
			if string(want) != got {
				t.Errorf("%s differs from its golden frame:\n%s", name, got)
			}
		}
	}
}
