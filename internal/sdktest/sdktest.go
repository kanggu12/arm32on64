// Package sdktest finds the Android SDK's tools for tests that check this project's
// output with Android's own tools. A machine without the SDK skips those tests.
package sdktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
)

// Root returns the Android SDK folder, or "" when none is found: ANDROID_HOME, then
// ANDROID_SDK_ROOT, then the folders Android Studio and the command-line tools use.
func Root() string {
	home, _ := os.UserHomeDir()
	for _, dir := range []string{
		os.Getenv("ANDROID_HOME"),
		os.Getenv("ANDROID_SDK_ROOT"),
		filepath.Join(home, "Android", "Sdk"),
		filepath.Join(home, "android-sdk"),
		filepath.Join(home, "Library", "Android", "sdk"),
	} {
		// An SDK has a build-tools or platform-tools folder; anything else is not one.
		if dir == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "build-tools")); err == nil {
			return dir
		}
		if _, err := os.Stat(filepath.Join(dir, "platform-tools")); err == nil {
			return dir
		}
	}
	return ""
}

// BuildTools returns the newest build-tools folder, or "".
func BuildTools() string {
	root := Root()
	if root == "" {
		return ""
	}
	dirs, _ := filepath.Glob(filepath.Join(root, "build-tools", "*"))
	if len(dirs) == 0 {
		return ""
	}
	// Version folders sort as text well enough for picking the newest.
	sort.Strings(dirs)
	return dirs[len(dirs)-1]
}

// Tool returns the path of a build tool (aapt2, apksigner, d8, zipalign), skipping the
// test when it is not installed. apksigner and d8 also need Java.
func Tool(t *testing.T, name string) string {
	t.Helper()
	bt := BuildTools()
	if bt == "" {
		t.Skip("no Android SDK build-tools: set ANDROID_HOME to run this test")
	}
	// The SDK for Windows has them as programs, and those that run in Java as scripts.
	path := ""
	for _, end := range []string{"", ".exe", ".bat"} {
		if _, err := os.Stat(filepath.Join(bt, name+end)); err == nil {
			path = filepath.Join(bt, name+end)
			break
		}
	}
	if path == "" {
		t.Skipf("no %s in %s", name, bt)
	}
	// The Java-based tools need java on PATH.
	if name == "apksigner" || name == "d8" {
		if _, err := exec.LookPath("java"); err != nil {
			t.Skip("no java on PATH for " + name)
		}
	}
	return path
}

// Platform returns android.jar of the newest platform, skipping the test without one.
func Platform(t *testing.T) string {
	t.Helper()
	root := Root()
	jars, _ := filepath.Glob(filepath.Join(root, "platforms", "android-*", "android.jar"))
	if root == "" || len(jars) == 0 {
		t.Skip("no Android platform: set ANDROID_HOME to run this test")
	}
	sort.Strings(jars)
	return jars[len(jars)-1]
}
