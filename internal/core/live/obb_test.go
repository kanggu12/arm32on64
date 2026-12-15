package live

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/core"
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
		adbtest.Rule{Match: `exec-in content write --user \$\(am get-current-user\) --uri 'content://org\.example\.sample\.arm32on64/obb/main\.7\.org\.example\.sample\.obb'$`},
		// The app lists the file with its whole size: the copy counts.
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.sample\.arm32on64/obb$`,
			Out: "Row: 0 name=main.7.org.example.sample.obb, size=3145732\n"},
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
	done, err := s.pushOBBs(context.Background(), c, "emulator-5554", "org.example.sample", in, work, func(st core.Step) { steps = append(steps, st) })
	if err != nil || len(done) != 1 {
		t.Fatalf("copied %v: %v", done, err)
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

// TestOBBDeviceGone holds that a device that goes away during the copy is named as that,
// not as an app that refused the file: exec-in ends quietly, and the next question finds
// no device.
func TestOBBDeviceGone(t *testing.T) {
	adbtest.New(t,
		adbtest.Rule{Match: `exec-in content write`},
		adbtest.Rule{Match: `shell content query`, Err: "adb: device 'emulator-5554' not found", Code: 1},
	)
	c, err := New(Options{}).client(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	obb := apk.OBB{Name: "main.7.org.example.sample.obb", Size: 4, Open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("data")), nil
	}}
	err = pushOBB(context.Background(), c, "emulator-5554", "org.example.sample", t.TempDir(), obb, func(int64) {})
	if err == nil || !strings.Contains(err.Error(), "the connection to the device was lost while copying main.7.org.example.sample.obb") {
		t.Errorf("the device went away: %v", err)
	}
	// Stopped by the person: said as that, and no other way of copying is tried.
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if err := pushOBB(ctx, c, "emulator-5554", "org.example.sample", t.TempDir(), obb, func(int64) {}); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// TestOBBKeptFromTheShell holds that an app with no provider (installed as it is) is not
// waited for, and that Android 11 and later, which keep the expansion folder from the
// shell, get one sentence that says what can be done instead, not adb's words twice.
func TestOBBKeptFromTheShell(t *testing.T) {
	fake := adbtest.New(t,
		adbtest.Rule{Match: `exec-in content write`},
		adbtest.Rule{Match: `shell content query`, Out: "Error while accessing provider:org.example.sample.arm32on64\n" +
			"java.lang.IllegalStateException: Could not find provider: org.example.sample.arm32on64\n"},
		adbtest.Rule{Match: `shell mkdir`},
		adbtest.Rule{Match: ` push `, Err: "adb: error: failed to copy 'main.7.org.example.sample.obb' to " +
			"'/sdcard/Android/obb/org.example.sample/main.7.org.example.sample.obb': remote couldn't create file: Permission denied\n", Code: 1},
	)
	c, err := New(Options{}).client(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	obb := apk.OBB{Name: "main.7.org.example.sample.obb", Size: 4, Open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("data")), nil
	}}
	err = pushOBB(context.Background(), c, "emulator-5554", "org.example.sample", t.TempDir(), obb, func(int64) {})
	// No provider is not a slow one: asked once, not again and again for five seconds. Counted, as a slow computer takes
	// its time for one question too.
	asked := 0
	for _, call := range fake.Calls() {
		if strings.Contains(call, "shell content query") {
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
