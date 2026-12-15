package adb

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// silence is the error of a connection nobody answered.
type silence struct{}

func (silence) Error() string   { return "i/o timeout" }
func (silence) Timeout() bool   { return true }
func (silence) Temporary() bool { return true }

// TestEnsureServer holds that the server is started only where its port stays silent: a
// server that answers is used, and a refusal is left to adb.
func TestEnsureServer(t *testing.T) {
	for _, c := range []struct {
		name  string
		tries []error // what each try of the port gives, the last one from then on
		start bool
	}{
		{"a server answers", []error{nil}, false},
		{"the port refuses", []error{syscall.ECONNREFUSED}, false},
		{"the port is silent", []error{silence{}, silence{}, nil}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// adb here is a script that writes down what it was asked, beside itself: $0 is its own name, whatever
			// characters the folder's has.
			path := filepath.Join(t.TempDir(), "adb")
			asked := path + ".asked"
			if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"$@\" > \"$0.new\" && mv \"$0.new\" \"$0.asked\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			n := 0
			try := func(time.Duration) error {
				err := c.tries[min(n, len(c.tries)-1)]
				n++
				return err
			}
			if err := (&Client{Path: path}).ensureServer(context.Background(), "5999", try); err != nil {
				t.Fatal(err)
			}
			// The script runs beside the test: give it a moment when it should have run.
			var got []byte
			for i := 0; c.start && len(got) == 0 && i < 100; i++ {
				got, _ = os.ReadFile(asked)
				time.Sleep(20 * time.Millisecond)
			}
			if !c.start {
				got, _ = os.ReadFile(asked)
			}
			if want := map[bool]string{true: "-P 5999 nodaemon server"}[c.start]; strings.TrimSpace(string(got)) != want {
				t.Errorf("adb was asked %q, want %q", got, want)
			}
		})
	}
}
