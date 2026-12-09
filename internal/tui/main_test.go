package tui

import (
	"os"
	"testing"
)

// TestMain draws every test's frames with a release's version and no
// colour turned off, whatever the shell running the tests has set.
func TestMain(m *testing.M) {
	Version = "0.1.0"
	os.Unsetenv("NO_COLOR")
	os.Exit(m.Run())
}
