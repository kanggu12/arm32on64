package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
)

// What `dumpsys package packages` prints on Android 11, cut to the lines around the ones that matter: an app, one that was
// never started, an app that came with the phone and was updated, and the hidden older version of that one.
const packagesOut = `Database versions:
  Internal:
    sdkVersion=30 databaseVersion=3
Packages:
  Package [com.example.game] (1624be0):
    userId=10168
    pkg=Package{938be99 com.example.game}
    codePath=/data/app/~~SlhlHP-o6ZVwPwvmdd-KmA==/com.example.game-KaqOYLowiF5JABimo3Dllg==
    legacyNativeLibraryDir=/data/app/~~SlhlHP-o6ZVwPwvmdd-KmA==/com.example.game-KaqOYLowiF5JABimo3Dllg==/lib
    primaryCpuAbi=armeabi-v7a
    secondaryCpuAbi=null
    versionCode=1000205001 minSdk=23 targetSdk=30
    versionName=0.2.5
    splits=[base]
    flags=[ HAS_CODE ALLOW_CLEAR_USER_DATA ALLOW_BACKUP ]
    privateFlags=[ PRIVATE_FLAG_ACTIVITIES_RESIZE_MODE_RESIZEABLE_VIA_SDK_VERSION ]
    dataDir=/data/user/0/com.example.game
    pkgFlags=[ HAS_CODE ALLOW_CLEAR_USER_DATA ALLOW_BACKUP ]
    signatures=PackageSignatures{5c6547c version:3, signatures:[e6110261], past signatures:[]}
    requested permissions:
      android.permission.INTERNET
    User 0: ceDataInode=132175 installed=true hidden=false suspended=false stopped=false notLaunched=false enabled=0 instant=false
    User 10: ceDataInode=0 installed=true hidden=false suspended=false stopped=true notLaunched=true enabled=0 instant=false
      gids=[3003]
  Package [com.example.new] (342015b):
    codePath=/data/app/~~a==/com.example.new-b==
    primaryCpuAbi=null
    versionCode=7 minSdk=16 targetSdk=19
    versionName=null
    flags=[ HAS_CODE ALLOW_CLEAR_USER_DATA ]
    User 0: ceDataInode=565342 installed=true hidden=false suspended=false stopped=true notLaunched=true enabled=0 instant=false
  Package [com.android.chrome] (56c1a29):
    codePath=/data/app/~~c==/com.android.chrome-d==
    primaryCpuAbi=armeabi-v7a
    versionCode=2 minSdk=21 targetSdk=30
    versionName=2.0
    signatures=PackageSignatures{aa1 version:1, signatures:[7f00ab12], past signatures:[]}
    flags=[ SYSTEM HAS_CODE ALLOW_BACKUP UPDATED_SYSTEM_APP ]
    User 0: installed=true stopped=false

Hidden system packages:
  Package [com.android.chrome] (99e1a29):
    codePath=/product/app/Chrome
    versionCode=1 minSdk=21 targetSdk=30
    versionName=1.0

Package Changes:
  Sequence number=366
  User 0:
    seq=0, package=com.google.android.permissioncontroller
`

// TestPackagesFromDumpsys reads what the package manager says of the installed apps, for the user at the device.
func TestPackagesFromDumpsys(t *testing.T) {
	game := Package{Name: "com.example.game", VersionCode: 1000205001, VersionName: "0.2.5", TargetSDK: 30, ABI: "armeabi-v7a", Backup: true,
		CodePath: "/data/app/~~SlhlHP-o6ZVwPwvmdd-KmA==/com.example.game-KaqOYLowiF5JABimo3Dllg==", Signatures: []string{"e6110261"}}
	want := []Package{game,
		{Name: "com.example.new", VersionCode: 7, VersionName: "null", TargetSDK: 19, CodePath: "/data/app/~~a==/com.example.new-b==", Stopped: true},
		{Name: "com.android.chrome", VersionCode: 2, VersionName: "2.0", TargetSDK: 30, ABI: "armeabi-v7a", Backup: true, System: true, CodePath: "/data/app/~~c==/com.android.chrome-d==",
			Signatures: []string{"7f00ab12"}}}
	if got := parsePackages(packagesOut, 0); !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
	// The line ends of an older adb, and the second user, who never opened the app.
	game.Stopped = true
	if got := parsePackages(strings.ReplaceAll(packagesOut, "\n", "\r\n"), 10); len(got) != 3 || !reflect.DeepEqual(got[0], game) {
		t.Errorf("for the second user: %+v", got)
	}
	adbtest.New(t,
		adbtest.Rule{Match: `shell am get-current-user$`, Out: "0\n"},
		adbtest.Rule{Match: `pm list packages`, Out: "package:com.example.game\npackage:com.android.chrome\n"},
		adbtest.Rule{Match: `dumpsys package packages$`, Out: packagesOut},
		adbtest.Rule{Match: `dumpsys package com\.example\.game$`, Out: packagesOut})
	c, err := Find()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got, err := c.PackageInfos(ctx, "x"); err != nil || len(got) != 2 || got[0].Name != "com.example.game" {
		t.Errorf("the user's own: %+v, %v", got, err)
	}
	if p, there, err := c.PackageInfo(ctx, "x", "com.example.game"); err != nil || !there || p.VersionName != "0.2.5" {
		t.Errorf("one: %+v %t %v", p, there, err)
	}
	// Installed for another user alone: not this one's.
	if _, there, err := c.PackageInfo(ctx, "x", "com.example.new"); err != nil || there {
		t.Errorf("another user's: %t %v", there, err)
	}
}

// TestListsOfEveryAndroid reads the files in `ls -l` as each Android prints it: Android 4's toolbox without links and
// total, Android 6's, and toybox's from Android 7 on.
func TestListsOfEveryAndroid(t *testing.T) {
	for name, c := range map[string]struct {
		out  string
		want []Stat
	}{
		"Android 4": {"-rw-r--r-- system   system    8705271 2014-03-04 12:30 com.example.game-1.apk\r\ndrwxrwx--x root     sdcard_rw          2014-03-04 12:30 Android\r\n" +
			"lrwxrwxrwx root     root              2014-03-04 12:30 sdcard -> /storage/emulated/legacy\r\n", []Stat{{"com.example.game-1.apk", 8705271}}},
		"Android 11": {"total 116\ndrwx------ 2 u0_a166  u0_a166  4096 2026-12-17 00:17 Alarms\n-rw-r--r-- 1 system system 8705271 2026-12-17 00:25 /data/app/~~S==/com.example.game-K==/base.apk\n" +
			"-rw-rw---- 1 root sdcard_rw 12 2026-12-17 00:25 a name  with spaces\n", []Stat{{"/data/app/~~S==/com.example.game-K==/base.apk", 8705271}, {"a name  with spaces", 12}}},
		"a month in words": {"-rw-r--r-- 1 system system 1001 Mar  4 12:30 main.1.com.example.game.obb\n", []Stat{{"main.1.com.example.game.obb", 1001}}},
		"none":             {"ls: /sdcard/none/: No such file or directory\n", nil},
	} {
		if got := parseList(c.out); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

// TestListSaysWhyNot tells a folder that is not there from one that Android keeps from the shell, which answers for both
// with status 0 on some devices.
func TestListSaysWhyNot(t *testing.T) {
	adbtest.New(t,
		adbtest.Rule{Match: `ls -d '/sdcard/a'`, Out: "/sdcard/a\n//\ntotal 4\n-rw-rw---- 1 root sdcard_rw 12 2026-12-17 00:25 one.obb\ndrwxrwx--x 2 root sdcard_rw 4096 2026-12-17 00:25 more\n//\n"},
		adbtest.Rule{Match: `ls -d '/sdcard/empty'`, Out: "/sdcard/empty\r\n//\r\ntotal 0\r\n//\r\n"},
		adbtest.Rule{Match: `ls -d '/sdcard/kept'`, Out: "/sdcard/kept\n//\nls: /sdcard/kept/: Permission denied\n//\n"},
		adbtest.Rule{Match: `ls -d '/sdcard/none'`, Out: "ls: /sdcard/none: No such file or directory\n//\nls: /sdcard/none/: No such file or directory\n//\n"},
		adbtest.Rule{Match: `ls -d '/sdcard/odd'`, Out: "something else"})
	c, err := Find()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got, err := c.List(ctx, "x", "/sdcard/a"); err != nil || !reflect.DeepEqual(got, []Stat{{"/sdcard/a/one.obb", 12}}) {
		t.Errorf("a: %+v, %v", got, err)
	}
	if got, err := c.List(ctx, "x", "/sdcard/empty"); err != nil || len(got) != 0 {
		t.Errorf("empty: %+v, %v", got, err)
	}
	if _, err := c.List(ctx, "x", "/sdcard/kept"); !errors.Is(err, ErrKept) {
		t.Errorf("kept: %v", err)
	}
	if _, err := c.List(ctx, "x", "/sdcard/none"); !errors.Is(err, ErrNoFolder) {
		t.Errorf("none: %v", err)
	}
	if _, err := c.List(ctx, "x", "/sdcard/odd"); err == nil {
		t.Error("an answer that is no list passed for one")
	}
}

// TestAPKsWithTheirSizes finds an app's APKs, and their sizes by their names alone where Android 4 says no more.
func TestAPKsWithTheirSizes(t *testing.T) {
	adbtest.New(t,
		adbtest.Rule{Match: `pm path com\.example\.game$`, Out: "package:/data/app/a/base.apk\npackage:/data/app/a/split_config.hdpi.apk\n"},
		adbtest.Rule{Match: `ls -l '/data/app/a/base\.apk' '/data/app/a/split_config\.hdpi\.apk'$`,
			Out: "-rw-r--r-- system   system    100 2014-03-04 12:30 base.apk\r\n-rw-r--r-- system   system    20 2014-03-04 12:30 split_config.hdpi.apk\r\n"},
		adbtest.Rule{Match: `pm path com\.example\.gone$`, Out: "package:/data/app/b/base.apk\n"},
		adbtest.Rule{Match: `ls -l '/data/app/b/base\.apk'$`, Out: "ls: /data/app/b/base.apk: No such file or directory\n"},
		adbtest.Rule{Match: `pm path com\.example\.none$`})
	c, err := Find()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got, err := c.APKs(ctx, "x", "com.example.game"); err != nil || !reflect.DeepEqual(got, []Stat{{"/data/app/a/base.apk", 100}, {"/data/app/a/split_config.hdpi.apk", 20}}) {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := c.APKs(ctx, "x", "com.example.gone"); err == nil || !strings.Contains(err.Error(), "how large") {
		t.Errorf("gone: %v", err)
	}
	if _, err := c.APKs(ctx, "x", "com.example.none"); err == nil {
		t.Error("an app without APKs has some")
	}
}

// TestAFileIsReadInBlocks reads parts of a file on a device with as few questions as they take, and tells a file that is
// shorter than it was said to be.
func TestAFileIsReadInBlocks(t *testing.T) {
	data := make([]byte, 2*fileBlock+1000)
	for i := range data {
		data[i] = byte(i * 7 / 3)
	}
	local := filepath.Join(t.TempDir(), "base.apk")
	if err := os.WriteFile(local, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f := adbtest.New(t, adbtest.Rule{Match: `exec-out dd if='/data/app/a/base\.apk' bs=262144 `, File: local},
		adbtest.Rule{Match: `exec-out cat '/data/app/a/base\.apk'`, File: local},
		adbtest.Rule{Match: `pull /data/app/a/base\.apk `, Gives: local})
	c, err := Find()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	remote := c.OpenFile(ctx, "x", 30, Stat{"/data/app/a/base.apk", int64(len(data))})
	// Across the first two blocks, then in them, then the end.
	p := make([]byte, 2000)
	if n, err := remote.ReadAt(p, fileBlock-1000); n != 2000 || err != nil || string(p) != string(data[fileBlock-1000:fileBlock+1000]) {
		t.Errorf("%d bytes, %v", n, err)
	}
	remote.ReadAt(p, 10)
	remote.ReadAt(p, fileBlock+5000)
	if n := len(f.Calls()); n != 2 {
		t.Errorf("%d questions for two blocks", n)
	}
	if n, err := remote.ReadAt(p, int64(len(data))-500); n != 500 || err != io.EOF || string(p[:n]) != string(data[len(data)-500:]) {
		t.Errorf("the end: %d bytes, %v", n, err)
	}
	longer := c.OpenFile(ctx, "x", 30, Stat{"/data/app/a/base.apk", int64(len(data)) + 1})
	if _, err := longer.ReadAt(p, int64(len(data))-500); err == nil || !strings.Contains(err.Error(), "1000 of 1001 bytes") {
		t.Errorf("shorter than said: %v", err)
	}
	// On Android 4 through a terminal, and one more, each of which writes a line's end as two bytes.
	end := data[:1000]
	for range 2 {
		end = bytes.ReplaceAll(end, []byte("\n"), []byte("\r\n"))
	}
	through := filepath.Join(t.TempDir(), "through")
	if err := os.WriteFile(through, end, 0o600); err != nil {
		t.Fatal(err)
	}
	adbtest.New(t, adbtest.Rule{Match: ` shell dd if='/data/app/a-1\.apk' bs=262144 skip=0 `, File: through})
	if n, err := c.OpenFile(ctx, "x", 19, Stat{"/data/app/a-1.apk", 1000}).ReadAt(p[:1000], 0); n != 1000 || err != nil || !bytes.Equal(p[:1000], data[:1000]) {
		t.Errorf("through a terminal: %d bytes of %d, %v", n, len(end), err)
	}
	if _, err := c.OpenFile(ctx, "x", 19, Stat{"/data/app/a-1.apk", 999}).ReadAt(p[:900], 0); err == nil {
		t.Error("a file that is larger than it was passed")
	}
	f = adbtest.New(t, adbtest.Rule{Match: `exec-out cat '/data/app/a/base\.apk'`, File: local}, adbtest.Rule{Match: `pull /data/app/a/base\.apk `, Gives: local})
	// As a whole, over a stream from Android 5 on and through a file before.
	for sdk, how := range map[int]string{19: " pull ", 30: " exec-out cat "} {
		var got []byte
		err := c.ReadFile(ctx, "x", sdk, Stat{"/data/app/a/base.apk", int64(len(data))}, t.TempDir(), func(r io.Reader) (err error) {
			got, err = io.ReadAll(r)
			return err
		})
		if err != nil || string(got) != string(data) || !f.Called(how) {
			t.Errorf("SDK %d: %d bytes, %v", sdk, len(got), err)
		}
	}
	if err := c.ReadFile(ctx, "x", 30, Stat{"/data/app/a/base.apk", 5}, t.TempDir(), func(r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		return err
	}); err == nil {
		t.Error("a file of another size passed")
	}
	// Whoever reads it may stop.
	stop := errors.New("enough")
	if err := c.ReadFile(ctx, "x", 30, Stat{"/data/app/a/base.apk", int64(len(data))}, t.TempDir(), func(r io.Reader) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("stopped: %v", err)
	}
}

// TestAndroid4SaysLess finds the apps with native code on Android 4, which names no ABI, by the folders of their
// libraries, however many they are, and reads what the device runs from its older properties.
func TestAndroid4SaysLess(t *testing.T) {
	var dumped, listed strings.Builder
	dumped.WriteString("Packages:\r\n")
	for i := range 90 {
		name := fmt.Sprintf("com.example.a%02d", i)
		fmt.Fprintf(&listed, "package:%s\r\n", name)
		fmt.Fprintf(&dumped, "  Package [%s] (9155d4a8):\r\n    codePath=/data/app/%[1]s-1.apk\r\n    nativeLibraryPath=/data/app-lib/%[1]s-1\r\n    versionCode=11 targetSdk=3\r\n"+
			"    flags=[ HAS_CODE ALLOW_BACKUP ]\r\n    User 0:  installed=true blocked=false stopped=true notLaunched=true enabled=0\r\n", name)
	}
	f := adbtest.New(t,
		adbtest.Rule{Match: `^devices$`, Out: "List of devices attached\nx\tdevice\n"},
		adbtest.Rule{Match: `getprop ro\.product\.cpu\.abi2\)"$`, Out: "Example Phone\r\n4.4.2\r\n19\r\n\r\n\r\narmeabi-v7a\r\narmeabi\r\n"},
		// It has no such command, and says so with everything it has.
		adbtest.Rule{Match: `shell am get-current-user$`, Out: "usage: am [subcommand] [options]\r\n\r\nError: unknown command 'get-current-user'\r\n"},
		adbtest.Rule{Match: `pm list packages`, Out: listed.String()},
		adbtest.Rule{Match: `dumpsys package packages$`, Out: dumped.String()},
		adbtest.Rule{Match: `for d in .*'/data/app-lib/com\.example\.a00-1'`, Out: "/data/app-lib/com.example.a07-1\r\n"},
		adbtest.Rule{Match: `for d in .*'/data/app-lib/com\.example\.a89-1'`, Out: "/data/app-lib/com.example.a89-1\r\n"},
		adbtest.Rule{Match: `for d in `})
	c, err := Find()
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := c.PackageInfos(context.Background(), "x")
	if err != nil || len(pkgs) != 90 {
		t.Fatalf("%d packages, %v", len(pkgs), err)
	}
	for i, p := range pkgs {
		if (p.ABI == AnyABI) != (i == 7 || i == 89) || !p.Stopped || !p.Backup || p.VersionCode != 11 {
			t.Errorf("%+v", p)
		}
	}
	for _, call := range f.Calls() {
		if len(call) > 4000 {
			t.Errorf("a command of %d bytes", len(call))
		}
	}
	d, ok, err := c.Device(context.Background(), "x")
	if err != nil || !ok || !d.Supports32 || !reflect.DeepEqual(d.ABIs, []string{"armeabi-v7a", "armeabi"}) || d.PackABI != "" || d.SDK != 19 {
		t.Errorf("%+v, %v", d, err)
	}
}

// TestBackupThroughATerminal gives the backup as the device wrote it where Android 4 has no raw stream for it, whatever
// lies in it and however it comes.
func TestBackupThroughATerminal(t *testing.T) {
	want := []byte("ANDROID BACKUP\n1\n1\nnone\n\x00\r\x01\r\n\n\r\r\n\xffend\r")
	for _, ends := range []string{"\n", "\r\n", "\r\r\n"} {
		come := bytes.ReplaceAll(want, []byte("\n"), []byte(ends))
		for size := 1; size <= len(come); size++ {
			var got bytes.Buffer
			w := &terminal{w: &got}
			for part := range slices.Chunk(come, size) {
				if n, err := w.Write(part); n != len(part) || err != nil {
					t.Fatal(n, err)
				}
			}
			if err := w.end(); err != nil || !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("ends %q, %d at once: %q, %v", ends, size, got.Bytes(), err)
			}
		}
	}
	file := filepath.Join(t.TempDir(), "come")
	if err := os.WriteFile(file, bytes.ReplaceAll(want, []byte("\n"), []byte("\r\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := filepath.Join(t.TempDir(), "raw")
	if err := os.WriteFile(raw, want, 0o600); err != nil {
		t.Fatal(err)
	}
	adbtest.New(t, adbtest.Rule{Match: `^-s x shell am force-stop com\.android\.backupconfirm$`},
		adbtest.Rule{Match: `^-s x shell bu 1 backup -noapk com\.example\.game 2>/dev/null$`, File: file},
		adbtest.Rule{Match: `^-s x exec-out bu backup -obb -noapk com\.example\.game 2>/dev/null$`, File: raw})
	c, err := Find()
	if err != nil {
		t.Fatal(err)
	}
	for sdk, obb := range map[int]bool{19: false, 30: true} {
		var got bytes.Buffer
		if err := c.Backup(context.Background(), "x", sdk, "com.example.game", obb, &got); err != nil || !bytes.Equal(got.Bytes(), want) {
			t.Errorf("SDK %d: %q, %v", sdk, got.Bytes(), err)
		}
	}
	if err := c.Backup(context.Background(), "x", 30, "a; rm", false, io.Discard); err == nil {
		t.Error("a name that is none went to the device")
	}
}

// TestSignaturesOfEveryAndroid reads the hashes of an app's certificates as dumpsys prints them before Android 9 and
// since, and makes them from a certificate's bytes as Android does.
func TestSignaturesOfEveryAndroid(t *testing.T) {
	for line, want := range map[string][]string{
		"    signatures=PackageSignatures{41a2b3c8 [6b3abb06]}":                                                          {"6b3abb06"},
		"    signatures=PackageSignatures{41a2b3c8 [6b3abb06, 1]}":                                                       {"6b3abb06", "1"},
		"    signatures=PackageSignatures{84cb9f8 version:3, signatures:[248373cc], past signatures:[]}":                 {"248373cc"},
		"    signatures=PackageSignatures{84cb9f8 version:3, signatures:[248373cc], past signatures:[aa, bb flags: 17]}": {"248373cc"},
		"    signatures=PackageSignatures{84cb9f8 version:0, signatures:[], past signatures:[]}":                         {},
		"    signatures=something else": nil,
	} {
		got := parsePackages("Packages:\n  Package [com.example.game] (1):\n"+line+"\n", 0)
		if len(got) != 1 || !reflect.DeepEqual(got[0].Signatures, want) {
			t.Errorf("%s: %+v", line, got)
		}
	}
	// Java's Arrays.hashCode: 1, then 31 times it plus each byte as a signed one.
	for der, want := range map[string]string{"": "1", "\x00": "1f", "\xff": "1e", "\x01\x02": "3e2", strings.Repeat("\x80", 9): "8ca9b09f"} {
		if got := SignatureHash([]byte(der)); got != want {
			t.Errorf("%x: %s, want %s", der, got, want)
		}
	}
}
