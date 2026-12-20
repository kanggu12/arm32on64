package live

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// TestOBBProgressInBytes reports an expansion file's copy by the bytes gone, about every
// MiB, from 0 to the whole size, and feeds the app the file as it is.
func TestOBBProgressInBytes(t *testing.T) {
	// A plain APK with the sample manifest (org.example.sample, version code 7)...
	manifest, err := os.ReadFile(filepath.Join("..", "..", "axml", "testdata", "sample-manifest.bin"))
	if err != nil {
		t.Fatal(err)
	}
	var apkData bytes.Buffer
	zw := zip.NewWriter(&apkData)
	w, _ := zw.Create("AndroidManifest.xml")
	w.Write(manifest)
	zw.Close()
	// ...and an expansion file of a little over 3 MiB.
	const name = "main.7.org.example.sample.obb"
	obb := bytes.Repeat([]byte("0123456789abcdef"), 3<<16)
	obb = append(obb, "tail"...)
	// Beside the APK, as the store names it, or inside a bundle: one file is fed to the app
	// the same way from either, and nothing is unpacked on the way.
	for _, c := range []struct {
		input string
		files map[string][]byte
	}{
		{"sample.apk", map[string][]byte{"sample.apk": apkData.Bytes(), name: obb}},
		{"sample.xapk", map[string][]byte{"sample.xapk": bundle(t, map[string][]byte{"org.example.sample.apk": apkData.Bytes(),
			"Android/obb/org.example.sample/" + name: obb})}},
	} {
		t.Run(c.input, func(t *testing.T) {
			dir, work := t.TempDir(), t.TempDir()
			for n, data := range c.files {
				if err := os.WriteFile(filepath.Join(dir, n), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			checkOBBCopy(t, filepath.Join(dir, c.input), work, obb)
			if left, _ := os.ReadDir(work); len(left) != 0 {
				t.Errorf("left in the work folder: %v", left)
			}
		})
	}
}

// bundle is a zip of files by name.
func bundle(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for n, data := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// checkOBBCopy copies the expansion file of the app at input, whose bytes are obb, and
// checks what the app was fed and what was reported.
func checkOBBCopy(t *testing.T, input, work string, obb []byte) {
	t.Helper()
	fake := adbtest.New(t,
		// The app has no such file yet.
		adbtest.Rule{Match: `shell content call --user \$\(am get-current-user\) --uri content://org\.example\.sample\.arm32on64 --method obb --arg 'main\.7\.org\.example\.sample\.obb'$`,
			Out: "Result: Bundle[{parts=true}]\n"},
		// Beside the final name: what is there stays until the copy is whole.
		adbtest.Rule{Match: `shell -T content write --user \$\(am get-current-user\) --uri 'content://org\.example\.sample\.arm32on64/obb/main\.7\.org\.example\.sample\.obb\.part'$`},
		// The app checks the size, and keeps the hash for the next install.
		adbtest.Rule{Match: `shell content call --user \$\(am get-current-user\) --uri content://org\.example\.sample\.arm32on64 --method obb-done --arg 'main\.7\.org\.example\.sample\.obb'` +
			fmt.Sprintf(` --extra size:l:3145732 --extra sha256:s:%x$`, sha256.Sum256(obb)), Out: "Result: Bundle[mParcelledData=null]\n"},
	)
	s := New(Options{})
	c, err := s.client(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	in, err := apk.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var steps []core.Step
	done, kept, err := s.pushOBBs(context.Background(), c, "emulator-5554", "org.example.sample", in, work, false, func(st core.Step) { steps = append(steps, st) })
	if err != nil || len(done) != 1 || len(kept) != 0 {
		t.Fatalf("copied %v, kept %v: %v", done, kept, err)
	}
	if !bytes.Equal(fake.Stdin(), obb) {
		t.Fatalf("the app was fed %d bytes, not the file's %d", len(fake.Stdin()), len(obb))
	}
	// From nothing to the whole size, never back, with a report at least every MiB.
	size := int64(len(obb))
	if len(steps) < 5 || steps[0].Done != 0 || steps[len(steps)-1].Done != size {
		t.Fatalf("steps %v", steps)
	}
	for i, st := range steps {
		if st.Name != "Copying expansion files" || !st.Bytes || st.Total != size || (i > 0 && st.Done < steps[i-1].Done) {
			t.Fatalf("step %d of %v", i, steps)
		}
	}
}

// obbInput is an app with expansion files of those names and contents.
func obbInput(files ...string) *apk.Input {
	in := &apk.Input{Path: "sample.xapk"}
	for i := 0; i < len(files); i += 2 {
		data := files[i+1]
		in.OBBs = append(in.OBBs, apk.OBB{Name: files[i], Size: int64(len(data)), Open: func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(data)), nil
		}})
	}
	return in
}

// pushAll copies the app's expansion files with a client of the fake adb.
func pushAll(t *testing.T, in *apk.Input) (copied, kept []string, err error) {
	t.Helper()
	s := New(Options{})
	c, err := s.client(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s.pushOBBs(context.Background(), c, "emulator-5554", "org.example.sample", in, t.TempDir(), false, nil)
}

// has is the app's answer about a file that was copied there.
func has(data string) string {
	return fmt.Sprintf("Result: Bundle[{parts=true, sha256=%x, size=%d}]\n", sha256.Sum256([]byte(data)), len(data))
}

// TestOBBsTheDeviceHas copies only what the device lacks: a file with the same size and the hash the app kept is the
// same one, one of the same size with another hash is not.
func TestOBBsTheDeviceHas(t *testing.T) {
	fake := adbtest.New(t,
		adbtest.Rule{Match: `--method obb --arg 'same\.obb'`, Out: has("level data")},
		adbtest.Rule{Match: `--method obb --arg 'changed\.obb'`, Out: has("level DATA")},
		adbtest.Rule{Match: `--method obb --arg 'longer\.obb'`, Out: has("level")},
		adbtest.Rule{Match: `shell -T content write`},
		adbtest.Rule{Match: `--method obb-done`, Out: "Result: Bundle[mParcelledData=null]\n"},
	)
	copied, kept, err := pushAll(t, obbInput("same.obb", "level data", "changed.obb", "level data", "longer.obb", "level data"))
	if err != nil || strings.Join(copied, " ") != "changed.obb longer.obb" || strings.Join(kept, " ") != "same.obb" {
		t.Errorf("copied %v, kept %v: %v", copied, kept, err)
	}
	if calls := strings.Join(fake.Calls(), "\n"); strings.Contains(calls, "obb/same.obb") {
		t.Errorf("the same file was copied again:\n%s", calls)
	}
}

// TestOBBWithLittleRoom asks for the room before anything is copied: a new file goes beside the old one where both fit,
// the old one is removed first where only the new one does, and where that does not fit either nothing is touched.
func TestOBBWithLittleRoom(t *testing.T) {
	const mb = 1 << 20
	zeros := strings.Repeat("\x00", 4*mb)
	// What the app says of a file of 3 MB that came another way, whose hash it does not know, with so much room.
	says := func(room int) string {
		return fmt.Sprintf("Result: Bundle[{parts=true, size=%d, room=%d}]\n", 3*mb, room)
	}
	// What the shell says of one on Android 10 and older, df's kilobytes last.
	shell := func(room int) string {
		return fmt.Sprintf("%d\nFilesystem 1K-blocks Used Available Use%% Mounted on\n/data/media 6082144 639048 %d 11%% /storage/emulated\n", 3*mb, room>>10)
	}
	const none = "java.lang.IllegalStateException: Could not find provider: org.example.sample.arm32on64\n"
	for _, c := range []struct {
		name  string
		files []string // of 4 MB each
		app   string   // the app's answer for each, and
		shell string   // the shell's
		want  []string // the calls that change something, in their order
		err   string
	}{
		{"both fit", []string{"a.obb"}, says(9 * mb), "", []string{`write .*/a\.obb\.part'`, "obb-done"}, ""},
		{"one fits", []string{"a.obb"}, says(2 * mb), "", []string{`delete .*/obb/a\.obb'`, `write .*/a\.obb\.part'`, "obb-done"}, ""},
		{"neither fits", []string{"a.obb"}, says(mb / 2), "", nil, "free 1 MB more, then install again"},
		// Each takes 1 MB more than the one before it.
		{"the second fits alone", []string{"a.obb", "b.obb"}, says(5 * mb), "", []string{`write .*/a\.obb\.part'`, "obb-done", `delete .*/obb/b\.obb'`, `write .*/b\.obb\.part'`, "obb-done"}, ""},
		{"the second does not", []string{"a.obb", "b.obb"}, says(3 * mb / 2), "", nil, "free 1 MB more, then install again"},
		// The folder is the shell's to write on Android 10 and older.
		{"both fit, by the shell", []string{"a.obb"}, none, shell(9 * mb), []string{" push ", "shell mv"}, ""},
		{"one fits, by the shell", []string{"a.obb"}, none, shell(2 * mb), []string{`shell rm -f '\S*/a\.obb'$`, " push ", "shell mv"}, ""},
		{"neither fits, by the shell", []string{"a.obb"}, none, shell(mb / 2), nil, "free 1 MB more, then install again"},
		// Android 11 and later keep the file from the shell: an app packed by 0.1 lists it.
		{"neither fits, packed by 0.1", []string{"main.7.org.example.sample.obb"}, "Result: null\n",
			strings.Replace(shell(mb/2), fmt.Sprint(3*mb), "stat: 'main.7.org.example.sample.obb': Permission denied", 1), nil, "free 1 MB more, then install again"},
		// Nobody can tell: as if there were room.
		{"not known", []string{"a.obb"}, none, "", []string{" push ", "shell mv"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := adbtest.New(t,
				adbtest.Rule{Match: `--method obb `, Out: c.app},
				adbtest.Rule{Match: `stat -c .* df -k /sdcard$`, Out: c.shell},
				adbtest.Rule{Match: `shell content query .*/obb$`, Out: fmt.Sprintf("Row: 0 name=main.7.org.example.sample.obb, size=%d\n", 3*mb)},
				adbtest.Rule{Match: `shell content delete`},
				adbtest.Rule{Match: `shell -T content write`},
				adbtest.Rule{Match: `--method obb-done`, Out: "Result: Bundle[mParcelledData=null]\n"},
				adbtest.Rule{Match: `shell (mkdir|rm|mv)| push `},
			)
			var files []string
			for _, f := range c.files {
				files = append(files, f, zeros)
			}
			copied, _, err := pushAll(t, obbInput(files...))
			if c.err == "" && (err != nil || len(copied) != len(c.files)) || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Errorf("copied %v: %v", copied, err)
			}
			var did []string
			for _, call := range fake.Calls() {
				if regexp.MustCompile(`content (delete|write)|obb-done|shell (rm -f '\S+'$|mv)| push `).MatchString(call) {
					did = append(did, call)
				}
			}
			same := len(did) == len(c.want)
			for i := range did {
				same = same && regexp.MustCompile(c.want[i]).MatchString(did[i])
			}
			if !same {
				t.Errorf("did\n%s\nwant\n%s", strings.Join(did, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}
}

// TestOBBSaysWhatAStopLeaves holds what is said while files are copied of the ones an updated app had: it keeps them all
// until one has to go before its new one is there, and a new app had none.
func TestOBBSaysWhatAStopLeaves(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		name    string
		app     string // what the app says of each of the two files of 3 MB
		updated bool
		want    string // for each report, a for one of the files gone
	}{
		{"an update", fmt.Sprintf("Result: Bundle[{parts=true, size=%d, room=%d}]\n", 3*mb, 9*mb), true, "all"},
		{"an update with room for one", fmt.Sprintf("Result: Bundle[{parts=true, size=%d, room=%d}]\n", 3*mb, mb), true, "gone"},
		{"a new app", fmt.Sprintf("Result: Bundle[{parts=true, room=%d}]\n", 9*mb), false, "none"},
	} {
		t.Run(c.name, func(t *testing.T) {
			adbtest.New(t,
				adbtest.Rule{Match: `--method obb `, Out: c.app},
				adbtest.Rule{Match: `shell content delete|shell -T content write`},
				adbtest.Rule{Match: `--method obb-done`, Out: "Result: Bundle[mParcelledData=null]\n"},
			)
			client, err := New(Options{}).client(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			zeros := strings.Repeat("\x00", 3*mb)
			_, _, err = New(Options{}).pushOBBs(context.Background(), client, "emulator-5554", "org.example.sample", obbInput("a.obb", zeros, "b.obb", zeros),
				t.TempDir(), c.updated, func(st core.Step) {
					// At the start and once a file is in its place, all that are left are there.
					whole := st.Done%(3*mb) == 0
					if want := c.want == "all" || c.want == "gone" && whole && st.Keeps; st.Keeps != want {
						t.Errorf("at %d of %d: keeps %v", st.Done, st.Total, st.Keeps)
					}
				})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestOBBStopsAtAFullDevice goes on without the old file when the room runs out on the way, once, and says then that the
// device is full, not that the app took no copy.
func TestOBBStopsAtAFullDevice(t *testing.T) {
	const full = "copying a.obb: the device has no room left: free some, then install again"
	for name, rules := range map[string][]adbtest.Rule{
		"the app": {
			{Match: `--method obb `, Out: "Result: Bundle[{parts=true, size=4, room=1000}]\n"},
			{Match: `shell content delete .*/obb/a\.obb'$`},
			{Match: `shell -T content write`},
			{Match: `--method obb-done`, Out: "Error while accessing provider:org.example.sample.arm32on64\njava.lang.IllegalStateException: No space left on device\n"},
		},
		"the shell": {
			{Match: `--method obb `, Out: "java.lang.IllegalStateException: Could not find provider: org.example.sample.arm32on64\n"},
			{Match: `stat -c`, Out: "4\n"},
			{Match: `shell mkdir`},
			{Match: `shell rm -f '/sdcard/Android/obb/org\.example\.sample/a\.obb'$`},
			{Match: ` push `, Err: "adb: error: failed to copy 'a.obb' to '/sdcard/Android/obb/org.example.sample/a.obb.part': remote No space left on device\n", Code: 1},
		},
	} {
		t.Run(name, func(t *testing.T) {
			fake := adbtest.New(t, rules...)
			if _, _, err := pushAll(t, obbInput("a.obb", "new data")); err == nil || err.Error() != full {
				t.Errorf("got  %v\nwant %s", err, full)
			}
			calls := strings.Join(fake.Calls(), "\n")
			if n := len(regexp.MustCompile(`content write| push `).FindAllString(calls, -1)); n != 2 {
				t.Errorf("copied %d times:\n%s", n, calls)
			}
			if n := len(regexp.MustCompile(`content delete|shell rm -f '\S+'(\n|$)`).FindAllString(calls, -1)); n != 1 {
				t.Errorf("removed the old file %d times:\n%s", n, calls)
			}
		})
	}
}

// TestInstallAsksForTheRoomFirst stops an install that has no room for the expansion files before the app itself is
// installed, packed or as it is.
func TestInstallAsksForTheRoomFirst(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.apk")
	sampleAPK(t, base)
	data, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "sample.xapk")
	if err := os.WriteFile(input, bundle(t, map[string][]byte{"org.example.sample.apk": data,
		"Android/obb/org.example.sample/main.7.org.example.sample.obb": make([]byte, 5<<20)}), 0o644); err != nil {
		t.Fatal(err)
	}
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	for name, opts := range map[string]core.PackOptions{
		"packed": {Input: input, HostABI: "arm64-v8a"}, "as it is": {Input: input, AsIs: true},
	} {
		t.Run(name, func(t *testing.T) {
			fake := adbtest.New(t, append(adbtest.DeviceRules(),
				adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.sample\n"},
				adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: sampleOnDevice},
				adbtest.Rule{Match: `--method obb `, Out: fmt.Sprintf("Result: Bundle[{parts=true, size=%d, room=%d}]\n", 1<<20, 1<<20)},
				adbtest.Rule{Match: ` install`, Out: "Success\n"},
			)...)
			_, err := New(Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}).Install(context.Background(), "emulator-5554", opts, nil)
			const want = "the device has no room for the app's expansion files: free 4 MB more, then install again"
			if err == nil || err.Error() != want {
				t.Errorf("got  %v\nwant %s", err, want)
			}
			if fake.Called(` install`) {
				t.Errorf("installed:\n%s", strings.Join(fake.Calls(), "\n"))
			}
		})
	}
}

// TestOBBNameOfOtherLetters sends a name of other letters in plain ASCII, whatever the device's shell makes of them.
func TestOBBNameOfOtherLetters(t *testing.T) {
	const name = "%EB%8D%B0%EC%9D%B4%ED%84%B0%202.obb"
	adbtest.New(t,
		adbtest.Rule{Match: `--method obb --arg '` + name + `'`, Out: "Result: Bundle[{parts=true}]\n"},
		adbtest.Rule{Match: `shell -T content write .*/obb/` + name + `\.part'`},
		adbtest.Rule{Match: `--method obb-done --arg '` + name + `'`, Out: "Result: Bundle[mParcelledData=null]\n"},
	)
	if copied, _, err := pushAll(t, obbInput("데이터 2.obb", "data")); err != nil || len(copied) != 1 {
		t.Errorf("copied %v: %v", copied, err)
	}
}

// TestOBBToAnAppPacked0_1 copies to an app packed by 0.1 as 0.1 does, which writes the file under its name and takes the
// store's names alone, and says what to do for another name.
func TestOBBToAnAppPacked0_1(t *testing.T) {
	fake := adbtest.New(t,
		adbtest.Rule{Match: `--method obb `, Out: "Result: null\n"},
		adbtest.Rule{Match: `shell -T content write`},
		adbtest.Rule{Match: `shell content query .*/obb$`, Out: "Row: 0 name=main.7.org.example.sample.obb, size=4\n"},
		// Android 11 and later: no other way in.
		adbtest.Rule{Match: `shell mkdir`},
		adbtest.Rule{Match: ` push `, Err: "adb: error: remote couldn't create file: Permission denied\n", Code: 1},
	)
	if copied, _, err := pushAll(t, obbInput("main.7.org.example.sample.obb", "data")); err != nil || len(copied) != 1 {
		t.Errorf("copied %v: %v", copied, err)
	}
	if calls := strings.Join(fake.Calls(), "\n"); !regexp.MustCompile(`shell -T content write .*/obb/main\.7\.org\.example\.sample\.obb'`).MatchString(calls) {
		t.Errorf("not as 0.1 does it:\n%s", calls)
	}
	_, _, err := pushAll(t, obbInput("data.obb", "data"))
	const want = "it was packed by an arm32on64 that only copies files named main.<version>.org.example.sample.obb; pack the original app again"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got  %v\nwant %s", err, want)
	}
}

// TestOBBThroughTheShell copies beside the file that is there too where the shell may write the folder itself, for an
// app installed as it is.
func TestOBBThroughTheShell(t *testing.T) {
	fake := adbtest.New(t,
		adbtest.Rule{Match: `shell content`, Out: "java.lang.IllegalStateException: Could not find provider: org.example.sample.arm32on64\n"},
		adbtest.Rule{Match: `shell mkdir -p /sdcard/Android/obb/org\.example\.sample$`},
		adbtest.Rule{Match: ` push .+ /sdcard/Android/obb/org\.example\.sample/data\.obb\.part$`},
		adbtest.Rule{Match: `shell mv -f '/sdcard/Android/obb/org\.example\.sample/data\.obb\.part' '/sdcard/Android/obb/org\.example\.sample/data\.obb'$`},
	)
	if copied, _, err := pushAll(t, obbInput("data.obb", "data")); err != nil || len(copied) != 1 {
		t.Errorf("copied %v: %v\n%s", copied, err, strings.Join(fake.Calls(), "\n"))
	}
}

// TestOBBWhereContentCannotWrite copies through the shell at once where the device's content tool cannot write (Android 8
// and older), beside the file that is there, and has the app put the copy in place with the file's hash, which it then
// keeps for the next install. An app that cannot take the shell's copy has the shell put it in place.
func TestOBBWhereContentCannotWrite(t *testing.T) {
	const noWrite = "usage: adb shell content [subcommand] [options]\n\n[ERROR] Unsupported operation: write\n"
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("data")))
	for _, c := range []struct {
		name  string
		done  adbtest.Rule // what the app says of the shell's copy
		calls []string     // the calls after the shell's copy, in their order
		err   string       // what the failure says
	}{
		{"the app takes it", adbtest.Rule{Out: "Result: Bundle[mParcelledData=null]\n"}, []string{"obb-done"}, ""},
		{"the app does not see it", adbtest.Rule{Out: "Error while accessing provider:org.example.sample.arm32on64\n" +
			"java.lang.IllegalStateException: 0 of 4 bytes of data.obb are there\n"}, []string{"obb-done", "shell mv"}, ""},
		{"other bytes came", adbtest.Rule{Out: "Error while accessing provider:org.example.sample.arm32on64\n" +
			"java.lang.IllegalStateException: data.obb came with other bytes than were sent: its SHA-256 is 00\n"}, []string{"obb-done"},
			"copying data.obb: data.obb came with other bytes than were sent: its SHA-256 is 00"},
	} {
		t.Run(c.name, func(t *testing.T) {
			done := c.done
			done.Match = `--method obb-done --arg 'data\.obb' --extra size:l:4 --extra sha256:s:` + hash + `$`
			fake := adbtest.New(t,
				adbtest.Rule{Match: `--method obb --arg`, Out: "Result: Bundle[{parts=true, room=1000000}]\n"},
				adbtest.Rule{Match: `shell -T content write .*/data\.obb\.part'$`, Out: noWrite},
				adbtest.Rule{Match: `shell mkdir -p /sdcard/Android/obb/org\.example\.sample$`},
				adbtest.Rule{Match: ` push .+ /sdcard/Android/obb/org\.example\.sample/data\.obb\.part$`},
				done,
				adbtest.Rule{Match: `shell mv -f '/sdcard/Android/obb/org\.example\.sample/data\.obb\.part' '/sdcard/Android/obb/org\.example\.sample/data\.obb'$`},
			)
			began := time.Now()
			copied, _, err := pushAll(t, obbInput("data.obb", "data"))
			calls := fake.Calls()
			if c.err == "" && (err != nil || len(copied) != 1) || c.err != "" && (err == nil || err.Error() != c.err) {
				t.Errorf("copied %v: %v\n%s", copied, err, strings.Join(calls, "\n"))
			}
			// What came after the shell's copy: the app asked once where it takes the copy, and for about five seconds
			// where it does not see it.
			var after []string
			for i, call := range calls {
				if strings.Contains(call, " push ") {
					for _, later := range calls[i+1:] {
						if strings.Contains(later, "obb-done") && (len(after) == 0 || after[len(after)-1] != "obb-done") {
							after = append(after, "obb-done")
						} else if strings.Contains(later, "shell mv") {
							after = append(after, "shell mv")
						}
					}
				}
			}
			if strings.Join(after, " ") != strings.Join(c.calls, " ") {
				t.Errorf("after the shell's copy: %v, want %v\n%s", after, c.calls, strings.Join(calls, "\n"))
			}
			// The write the device cannot do is not waited for: the app is asked about the file only once the shell has it.
			pushed := slices.IndexFunc(calls, func(call string) bool { return strings.Contains(call, " push ") })
			asked := slices.IndexFunc(calls, func(call string) bool { return strings.Contains(call, "obb-done") })
			if pushed < 0 || asked < pushed {
				t.Errorf("asked the app before the shell's copy:\n%s", strings.Join(calls, "\n"))
			}
			if c.name == "the app takes it" && time.Since(began) > 4*time.Second {
				t.Errorf("took %v", time.Since(began))
			}
		})
	}
}

// TestOBBCopyThatStandsStill begins a copy again when adb takes nothing more of it, and gives up after the third.
func TestOBBCopyThatStandsStill(t *testing.T) {
	before := stallTime
	t.Cleanup(func() { stallTime = before })
	const write, name = `shell -T content write`, "main.7.org.example.sample.obb"
	for _, c := range []struct {
		stalls   int           // how many copies stand still before one goes through
		patience time.Duration // how long the first may
		calls    int           // how many copies are begun
		want     string        // what the failure says
	}{
		// Time enough for the one that goes through to start its adb.
		{1, 2 * time.Second, 2, ""},
		{stallTries, 100 * time.Millisecond, stallTries, "the copy of " + name + " stands still: connect the device again, then install again"},
	} {
		stallTime = c.patience
		fake := adbtest.New(t,
			adbtest.Rule{Match: `--method obb `, Out: "Result: Bundle[{parts=true, sha256=, size=0}]\n"},
			adbtest.Rule{Match: `--method obb-done `, Out: "Result: Bundle[{size=4}]\n"},
			adbtest.Rule{Match: write, Stall: c.stalls},
		)
		copied, _, err := pushAll(t, obbInput(name, "data"))
		calls := strings.Join(fake.Calls(), "\n")
		if n := strings.Count(calls, write); n != c.calls {
			t.Errorf("%d copies begun, want %d:\n%s", n, c.calls, calls)
		}
		if c.want != "" {
			// No other way of copying is tried either: the device is what stands still.
			if err == nil || err.Error() != c.want || strings.Contains(calls, " push ") {
				t.Errorf("got  %v\nwant %s\n%s", err, c.want, calls)
			}
			continue
		}
		if err != nil || len(copied) != 1 {
			t.Errorf("copied %v: %v\n%s", copied, err, calls)
		}
		// The whole file again, and its hash once.
		if in := fake.Stdin(); string(in) != "data" {
			t.Errorf("the app was fed %q", in)
		}
		if sum := fmt.Sprintf("%x", sha256.Sum256([]byte("data"))); !strings.Contains(calls, sum) {
			t.Errorf("not the file's hash, %s:\n%s", sum, calls)
		}
	}
}

// TestOBBDeviceGone holds that a device that goes away during the copy is named as that,
// not as an app that refused the file: the copy ends quietly, and the next question finds
// no device.
func TestOBBDeviceGone(t *testing.T) {
	adbtest.New(t,
		adbtest.Rule{Match: `shell -T content write`},
		adbtest.Rule{Match: `shell content`, Err: "adb: device 'emulator-5554' not found", Code: 1},
	)
	c, err := New(Options{}).client(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	obb := apk.OBB{Name: "main.7.org.example.sample.obb", Size: 4, Open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("data")), nil
	}}
	const lost = "the connection to the device was lost while copying main.7.org.example.sample.obb"
	err = pushOBB(context.Background(), c, "emulator-5554", "org.example.sample", t.TempDir(), obb, obbThere{parts: true}, func(int64) {})
	if err == nil || !strings.Contains(err.Error(), lost) {
		t.Errorf("the device went away: %v", err)
	}
	// The same before the first byte.
	if _, err := askOBB(context.Background(), c, "emulator-5554", "org.example.sample", obb.Name); err == nil || !strings.Contains(err.Error(), lost) {
		t.Errorf("the device went away before the copy: %v", err)
	}
	// Stopped by the person: said as that, and no other way of copying is tried.
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if err := pushOBB(ctx, c, "emulator-5554", "org.example.sample", t.TempDir(), obb, obbThere{parts: true}, func(int64) {}); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// TestOBBKeptFromTheShell holds that an app with no provider (installed as it is) is not
// waited for, and that Android 11 and later, which keep the expansion folder from the
// shell, get one sentence that says what can be done instead, not adb's words twice.
func TestOBBKeptFromTheShell(t *testing.T) {
	fake := adbtest.New(t,
		adbtest.Rule{Match: `shell content call`, Out: "Error while accessing provider:org.example.sample.arm32on64\n" +
			"java.lang.IllegalStateException: Could not find provider: org.example.sample.arm32on64\n"},
		adbtest.Rule{Match: `shell mkdir`},
		adbtest.Rule{Match: ` push `, Err: "adb: error: failed to copy 'main.7.org.example.sample.obb' to " +
			"'/sdcard/Android/obb/org.example.sample/main.7.org.example.sample.obb': remote couldn't create file: Permission denied\n", Code: 1},
	)
	_, _, err := pushAll(t, obbInput("main.7.org.example.sample.obb", "data"))
	// No provider is not a slow one: asked once, not again and again for five seconds. Counted, as a slow computer takes
	// its time for one question too.
	asked := 0
	for _, call := range fake.Calls() {
		if strings.Contains(call, "shell content call") {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("the missing provider was asked %d times", asked)
	}
	want := "copying main.7.org.example.sample.obb: on Android 11 and later only the app may write /sdcard/Android/obb/org.example.sample, " +
		"and arm32on64 has no way into an app installed as it is: copy the file there over USB file transfer"
	if err == nil || err.Error() != want {
		t.Errorf("got  %v\nwant %s", err, want)
	}
}
