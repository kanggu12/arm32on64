package adb

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestNoADB names the install command of each system, and the page for every system.
func TestNoADB(t *testing.T) {
	for goos, want := range map[string]string{
		"linux":   "sudo apt install adb",
		"darwin":  "brew install --cask android-platform-tools",
		"windows": "winget install Google.PlatformTools",
		"freebsd": "set " + ADBEnv,
	} {
		err := noADB(goos)
		// Still ErrNoADB, for whoever checks it, and one line.
		if !errors.Is(err, ErrNoADB) || !strings.Contains(err.Error(), want) ||
			!strings.Contains(err.Error(), PlatformToolsPage) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %v", goos, err)
		}
	}
}

// TestSDKDirs looks where Android Studio and winget put adb on Windows, and in the
// home folder elsewhere.
func TestSDKDirs(t *testing.T) {
	env := map[string]string{
		"ANDROID_HOME": filepath.Join("sdk"), "LOCALAPPDATA": filepath.Join("local"),
		"USERPROFILE": filepath.Join("profile"), "HOME": filepath.Join("home"),
	}
	get := func(k string) string { return env[k] }
	win := sdkDirs(get, "windows")
	for _, want := range []string{
		filepath.Join("sdk", "platform-tools"),
		filepath.Join("local", "Android", "Sdk", "platform-tools"),
		filepath.Join("local", "Microsoft", "WinGet", "Links"),
		filepath.Join("profile", "Android", "Sdk", "platform-tools"),
	} {
		if !slices.Contains(win, want) {
			t.Errorf("windows: %s not in %q", want, win)
		}
	}
	// The variable's SDK comes first: the person named it.
	if win[0] != filepath.Join("sdk", "platform-tools") {
		t.Errorf("windows: %q first", win[0])
	}
	if mac := sdkDirs(get, "darwin"); !slices.Contains(mac, filepath.Join("home", "Library", "Android", "sdk", "platform-tools")) {
		t.Errorf("darwin: %q", mac)
	}
	// findIn takes the first folder that has one, as adb or adb.exe.
	dir := t.TempDir()
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	if err := os.MkdirAll(two, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(two, "adb.exe"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findIn([]string{one, two}); got != filepath.Join(two, "adb.exe") {
		t.Errorf("findIn: %q", got)
	}
}
