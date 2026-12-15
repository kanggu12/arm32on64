package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The scripts that need the Android SDK or NDK find them with scripts/android.sh, whatever this computer has itself: the
// tests give them a home folder of their own, and no variable that is not the test's.

// find sources scripts/android.sh with this home folder and these variables, and returns what it finds, as "SDK NDK"
// with the home folder as ~, and what it says.
func find(t *testing.T, home string, env []string, args string) (found, said string) {
	t.Helper()
	unix(t)
	cmd := exec.Command("sh", "-euc", `. "$0"; find_sdk; find_ndk `+args+` || ndk=none; echo "$sdk $ndk" > "$HOME/found"`,
		filepath.Join("..", "..", "scripts", "android.sh"))
	said, code := start(t, cmd, append([]string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}, env...))
	if code != 0 {
		t.Fatalf("exit %d: %s", code, said)
	}
	b, err := os.ReadFile(filepath.Join(home, "found"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(strings.TrimSpace(string(b)), home, "~"), strings.ReplaceAll(said, home, "~")
}

// ndk makes an NDK of this version, with compilers that run on this host.
func ndk(t *testing.T, dir, version, host string) {
	t.Helper()
	write(t, dir, map[string]string{
		"source.properties": "Pkg.Desc = Android NDK\nPkg.Revision = " + version + "\n",
		"toolchains/llvm/prebuilt/" + host + "/bin/clang": "",
	})
}

// TestScriptsFindOneSDK finds the SDK where it is put on each system, with no variable set, and the one that is named
// when one is.
func TestScriptsFindOneSDK(t *testing.T) {
	for _, folder := range []string{"Android/Sdk", "android-sdk", "Library/Android/sdk"} {
		home := t.TempDir()
		write(t, home, map[string]string{folder + "/platform-tools/adb": ""})
		if found, _ := find(t, home, nil, ""); found != "~/"+folder+" none" {
			t.Errorf("with ~/%s: found %s", folder, found)
		}
		for _, name := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
			if found, _ := find(t, home, []string{name + "=/opt/sdk"}, ""); found != "/opt/sdk none" {
				t.Errorf("with %s: found %s", name, found)
			}
		}
	}
	// None: the place an install of it would go to, for the message.
	if found, _ := find(t, t.TempDir(), nil, ""); found != "~/Android/Sdk none" {
		t.Errorf("with no SDK: found %s", found)
	}
}

// TestScriptsTakeTheReleasesNDK takes r25c, which releases are built with, over a newer one beside it, and says so when it
// takes another: what is built then differs.
func TestScriptsTakeTheReleasesNDK(t *testing.T) {
	const linux, mac = "linux-x86_64", "darwin-x86_64"
	home := t.TempDir()
	ndk(t, filepath.Join(home, "Android/Sdk/ndk/27.1.12297006"), "27.1.12297006", linux)
	ndk(t, filepath.Join(home, "Android/Sdk/ndk/28.0.13004108"), "28.0.13004108", mac)
	ndk(t, filepath.Join(home, "fetched"), "25.2.9519653", linux)
	ndk(t, filepath.Join(home, "runner"), "29.0.14206865", linux)
	write(t, home, map[string]string{"Android/Sdk/build-tools/34.0.0/d8": ""})
	const sdk = "~/Android/Sdk "
	for _, c := range []struct {
		name, args string
		env        []string
		ndk, says  string
	}{
		{"a newer one alone", mac, nil, sdk + sdk[:len(sdk)-1] + "/ndk/28.0.13004108", "taking the Android NDK 28.0.13004108 in ~/Android/Sdk/ndk/28.0.13004108: releases are built with r25c"},
		{"one that was fetched before", linux + ` "$HOME/fetched"`, nil, sdk + "~/fetched", ""},
		{"one that a CI runner names", linux, []string{"ANDROID_NDK_HOME=" + home + "/runner"}, sdk + "~/runner", "taking the Android NDK 29.0.14206865"},
		{"one asked for by name", linux, []string{"ANDROID_NDK=" + home + "/runner"}, sdk + "~/runner", "taking the Android NDK 29.0.14206865"},
		{"one asked for that is not there", linux, []string{"ANDROID_NDK=" + home + "/gone"}, sdk + "none", "ANDROID_NDK is ~/gone, which has no compilers for linux-x86_64"},
		{"one for another system", "other-x86_64", nil, sdk + "none", ""},
	} {
		found, said := find(t, home, c.env, c.args)
		if found != c.ndk || !strings.Contains(said, c.says) || (c.says == "") != (said == "") {
			t.Errorf("%s: found %s and said %q, want %s and %q", c.name, found, said, c.ndk, c.says)
		}
	}
	// With r25c there, the newer ones do not matter.
	ndk(t, filepath.Join(home, "Android/Sdk/ndk/25.2.9519653"), "25.2.9519653", linux)
	found, said := find(t, home, []string{"ANDROID_NDK_HOME=" + home + "/runner"}, linux+` "$HOME/fetched"`)
	if found != sdk+"~/Android/Sdk/ndk/25.2.9519653" || said != "" {
		t.Errorf("with r25c: found %s and said %q", found, said)
	}
}

// TestEmulatorScriptFindsTheSDK runs tests/emulator.sh with the SDK where Android Studio puts it and no variable set, as
// the scripts that build do.
func TestEmulatorScriptFindsTheSDK(t *testing.T) {
	unix(t)
	home := t.TempDir()
	// An adb that lists no device: there is nothing to stop.
	tools := filepath.Join(home, "Android", "Sdk", "platform-tools")
	write(t, tools, map[string]string{"adb": "#!/bin/sh\necho List of devices attached\n"})
	if err := os.Chmod(filepath.Join(tools, "adb"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, code := start(t, exec.Command("sh", filepath.Join("..", "..", "tests", "emulator.sh"), "stop", "5554"),
		[]string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "ANDROID_ADB_SERVER_PORT=5999"})
	if code != 0 || !strings.Contains(out, "stopped emulator-5554") {
		t.Errorf("exit %d: %s", code, out)
	}
}
