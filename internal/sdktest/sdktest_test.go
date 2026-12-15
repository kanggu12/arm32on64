package sdktest

import (
	"os"
	"path/filepath"
	"testing"
)

// TestToolsByTheirWindowsNames finds the tools as the SDK for Windows has them: programs end in .exe there, and what runs
// in Java is a .bat. A name that is not found leaves a test out, so that nothing on Windows would be checked with them.
func TestToolsByTheirWindowsNames(t *testing.T) {
	sdk := t.TempDir()
	tools := filepath.Join(sdk, "build-tools", "34.0.0")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{"aapt2": "aapt2.exe", "dexdump": "dexdump.exe", "zipalign": "zipalign.exe", "apksigner": "apksigner.bat", "d8": "d8.bat"}
	// And a java, which two of them ask for, by the name of either kind of system.
	for _, file := range []string{"aapt2.exe", "dexdump.exe", "zipalign.exe", "apksigner.bat", "d8.bat", "java", "java.exe"} {
		if err := os.WriteFile(filepath.Join(tools, file), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("PATH", tools)
	for name, file := range names {
		// In a test of its own, which Tool leaves out when it finds nothing.
		got := ""
		t.Run(name, func(t *testing.T) { got = Tool(t, name) })
		if want := filepath.Join(tools, file); got != want {
			t.Errorf("%s is %q, want %s", name, got, want)
		}
	}
}
