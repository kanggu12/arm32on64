//go:build !windows

package adb

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestAdbIsApartFromTheTerminal holds that adb runs in a process group of its own: ctrl+c goes to the whole group in front
// of the terminal, and only this program is to decide what it ends.
func TestAdbIsApartFromTheTerminal(t *testing.T) {
	// Says its process group, the fifth field of its stat file, or ps's word where there is none.
	path := filepath.Join(t.TempDir(), "adb")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nps -o pgid= -p $$ 2>/dev/null || cut -d' ' -f5 /proc/$$/stat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &Client{Path: path}
	for name, run := range map[string]func() (string, error){
		"a command":      func() (string, error) { return c.run(context.Background(), "", "version") },
		"one with input": func() (string, error) { return c.runIO(context.Background(), "x", strings.NewReader(""), nil, "shell") },
	} {
		out, err := run()
		group, bad := strconv.Atoi(strings.TrimSpace(out))
		if err != nil || bad != nil || group == 0 || group == syscall.Getpgrp() {
			t.Errorf("%s: in group %q, and this is %d (%v)", name, out, syscall.Getpgrp(), err)
		}
	}
}
