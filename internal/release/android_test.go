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
	linuxOnly(t)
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

// TestScriptsFindOneSDK finds the SDK where Android Studio puts it on Linux and in a folder of its own, with no variable
// set, and the one that is named when one is.
func TestScriptsFindOneSDK(t *testing.T) {
	for _, folder := range []string{"Android/Sdk", "android-sdk"} {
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
	const linux, other = "linux-x86_64", "windows-x86_64"
	home := t.TempDir()
	ndk(t, filepath.Join(home, "Android/Sdk/ndk/27.1.12297006"), "27.1.12297006", linux)
	ndk(t, filepath.Join(home, "Android/Sdk/ndk/28.0.13004108"), "28.0.13004108", other)
	ndk(t, filepath.Join(home, "fetched"), "25.2.9519653", linux)
	ndk(t, filepath.Join(home, "runner"), "29.0.14206865", linux)
	write(t, home, map[string]string{"Android/Sdk/build-tools/34.0.0/d8": ""})
	const sdk = "~/Android/Sdk "
	for _, c := range []struct {
		name, args string
		env        []string
		ndk, says  string
	}{
		{"a newer one alone", other, nil, sdk + sdk[:len(sdk)-1] + "/ndk/28.0.13004108", "taking the Android NDK 28.0.13004108 in ~/Android/Sdk/ndk/28.0.13004108: releases are built with r25c"},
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
	linuxOnly(t)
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

// TestRuntimeBuildsWithTheReleasesNDK runs runtime/build.sh with stand-ins for docker and git that build nothing, and
// looks at the folders it gives the build's containers: the SDK and the NDK that the other scripts find.
func TestRuntimeBuildsWithTheReleasesNDK(t *testing.T) {
	linuxOnly(t)
	const fetched = "/repo/build/cache/ndk/android-ndk-r25c"
	for _, c := range []struct {
		name string
		ndks []string
		env  string
		ndk  string
		says string
	}{
		{"r25c and a newer one", []string{"/Android/Sdk/ndk/25.2.9519653", "/Android/Sdk/ndk/27.1.12297006"}, "", "/Android/Sdk/ndk/25.2.9519653", ""},
		{"a newer one, and r25c fetched before", []string{"/Android/Sdk/ndk/27.1.12297006", fetched}, "", fetched, ""},
		{"a newer one alone", []string{"/Android/Sdk/ndk/27.1.12297006"}, "", "/Android/Sdk/ndk/27.1.12297006", "taking the Android NDK 27.1.12297006"},
		{"none", nil, "", fetched, "fetching the Android NDK"},
		// Asked for by name: another is neither taken nor fetched in its place.
		{"one that is not there", []string{"/Android/Sdk/ndk/25.2.9519653"}, "/gone", "", "which has no compilers for linux-x86_64"},
	} {
		home := t.TempDir()
		repo := filepath.Join(home, "repo")
		for _, name := range []string{"runtime/build.sh", "runtime/ndk.sh", "scripts/android.sh", "internal/version/version.go"} {
			b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
			if err != nil {
				t.Fatal(err)
			}
			write(t, repo, map[string]string{name: string(b)})
		}
		// The container that fetches the NDK has the folder it goes to as /n: one appears there.
		write(t, home, map[string]string{
			"Android/Sdk/build-tools/34.0.0/d8":                       "",
			"repo/runtime/patches/dynarmic/x.patch":                   "",
			"repo/build/cache/dynarmic/.git/HEAD":                     "",
			"fetched/source.properties":                               "Pkg.Revision = 25.2.9519653\n",
			"fetched/toolchains/llvm/prebuilt/linux-x86_64/bin/clang": "",
			"bin/git":    "#!/bin/sh\necho x\n",
			"bin/docker": "#!/bin/sh\nprintf \"%s \" \"$@\" | head -n 1 >>\"$HOME/docker.log\"\nfor a in \"$@\"; do case \"$a\" in *:/n) cp -R \"$HOME/fetched\" \"${a%:/n}/android-ndk-r25c\" ;; esac; done\n",
		})
		for _, n := range c.ndks {
			ndk(t, filepath.Join(home, n), filepath.Base(strings.Replace(n, "android-ndk-r25c", "25.2.9519653", 1)), "linux-x86_64")
		}
		for _, name := range []string{"git", "docker"} {
			if err := os.Chmod(filepath.Join(home, "bin", name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		env := []string{"HOME=" + home, "PATH=" + filepath.Join(home, "bin") + ":" + os.Getenv("PATH")}
		if c.env != "" {
			env = append(env, "ANDROID_NDK="+home+c.env)
		}
		out, code := start(t, exec.Command("sh", filepath.Join(repo, "runtime", "build.sh"), "x86_64"), env)
		if (code == 0) != (c.ndk != "") || !strings.Contains(out, c.says) {
			t.Errorf("%s: exit %d, want %q in: %s", c.name, code, c.says, out)
		}
		log, _ := os.ReadFile(filepath.Join(home, "docker.log"))
		// The step that compiles the runtime, with both folders, to read only.
		built := false
		for _, l := range strings.Split(string(log), "\n") {
			if strings.Contains(l, "a32o64-runtime-cmake-x86_64-") {
				built = strings.Contains(l, " "+home+c.ndk+":/ndk:ro") && strings.Contains(l, " "+home+"/Android/Sdk:/sdk:ro")
			}
		}
		if built != (c.ndk != "") {
			t.Errorf("%s: the build did not get %s and the SDK:\n%s", c.name, c.ndk, log)
		}
	}
}
