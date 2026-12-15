package adb_test

import (
	"context"
	"os/exec"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
)

// TestQuote makes one word of anything, as a shell reads it back.
func TestQuote(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell to read it back")
	}
	for _, s := range []string{"content://org.example.app/obb/main.1.obb", "a;id>x", "$(id) `id` ${HOME}", "it's", `"double" \ back`, "a\nb"} {
		out, err := exec.Command(sh, "-c", "printf %s "+adb.Quote(s)).Output()
		if err != nil || string(out) != s {
			t.Errorf("%q came back as %q (%v)", s, out, err)
		}
	}
}

// TestInstalledLost says the device went away, not that the app is not there.
func TestInstalledLost(t *testing.T) {
	adbtest.New(t, adbtest.Rule{Match: `pm list packages \$u org\.example\.gone`, Err: "adb: device 'emulator-5554' not found", Code: 1},
		adbtest.Rule{Match: `pm list packages`})
	c, err := adb.Find()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Installed(context.Background(), "emulator-5554", "org.example.gone"); !adb.Lost(err) {
		t.Errorf("a device that went away: %v", err)
	}
	if ok, err := c.Installed(context.Background(), "emulator-5554", "org.example.none"); ok || err != nil {
		t.Errorf("an app that is not there: %v %v", ok, err)
	}
}
