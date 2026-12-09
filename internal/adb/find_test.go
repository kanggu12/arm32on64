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

// TestDeviceState reads the state of each line `adb devices` prints, the two-word one
// with adb's advice after it included.
func TestDeviceState(t *testing.T) {
	for line, want := range map[string]string{
		"emulator-5554\tdevice":          "device",
		"0123456789ABCDEF\tunauthorized": "unauthorized",
		"0123456789ABCDEF\tno permissions (missing udev rules? user is in the plugdev group); see [https://developer.android.com/studio/run/device]": "no permissions",
		"192.0.2.7:5555\toffline":                                   "offline",
		"adb-0123456789ABCDEF-a1B2c3._adb-tls-connect._tcp\tdevice": "device",
	} {
		if got := deviceState(line, strings.Fields(line)); got != want {
			t.Errorf("%q: %q", line, got)
		}
	}
}
