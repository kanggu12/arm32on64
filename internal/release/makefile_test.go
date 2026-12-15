package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// write makes files in a folder, with the folders they are in.
func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestChecksLeaveOtherFoldersAlone has the Makefile's checks read the project's files, those git tracks and new ones,
// and nothing in a folder git ignores: notes and copies of the code beside it.
func TestChecksLeaveOtherFoldersAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("make runs on Linux and macOS")
	}
	makefile, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"Makefile":   string(makefile),
		".gitignore": "/scratch/\n",
		"go.mod":     "module example.org/x\n\ngo 1.24\n",
		"a/a.go":     "package a\n",
		"gone.go":    "package x\n",
		// Neither gofmt'ed nor a program that go vet takes.
		"scratch/b.go": "package b\nfunc  B( ) { undefined() }\n",
		// A script in a folder that no list names, and one that is not the project's.
		"tools/a/run.sh": "#!/bin/sh\n",
		"scratch/b.sh":   "#!/bin/sh\n",
	})
	// run runs a command there, with nothing from the user's own git configuration, and returns what it printed.
	run := func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}} {
		if out, err := run("git", args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// A file that git tracks and that was just removed is not one to check any more.
	if err := os.Remove(filepath.Join(dir, "gone.go")); err != nil {
		t.Fatal(err)
	}
	if out, err := run("make", "fmt", "vet"); err != nil {
		t.Errorf("with a scratch folder: %v\n%s", err, out)
	}
	// Said, not run: shellcheck may not be on this computer.
	if out, err := run("make", "-n", "lint"); err != nil || !strings.Contains(out, "tools/a/run.sh") || strings.Contains(out, "scratch") {
		t.Errorf("lint: %v\n%s", err, out)
	}
	// A new file of the project is checked before it is committed.
	write(t, dir, map[string]string{"c/new.go": "package c\nfunc  C( ) { }\n"})
	if out, err := run("make", "fmt"); err == nil || !strings.Contains(out, "c/new.go") || strings.Contains(out, "scratch") {
		t.Errorf("with a new file: %v\n%s", err, out)
	}
}
