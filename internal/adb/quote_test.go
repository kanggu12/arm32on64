package adb_test

import (
	"context"
	"os/exec"
	"strings"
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

// TestLostOnTheWay says the device went away in the ways adb tells it while a copy goes on: a shell that ends without a
// word or its command's status, and a copy that gets no answer.
func TestLostOnTheWay(t *testing.T) {
	adbtest.New(t, adbtest.Rule{Match: `shell -T content write .* --uri gone$`, Code: 255},
		adbtest.Rule{Match: `shell -T content write .* --uri said$`, Err: "Error: the provider says no\n", Code: 255},
		adbtest.Rule{Match: ` push `, Err: "adb: error: failed to read copy response: EOF\nadb: error: failed to read copy response: EOF\n[ 25%] /sdcard/x: 100%\n", Code: 1})
	c, err := adb.Find()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.ExecIn(ctx, "emulator-5554", adb.ContentCommand("write --uri gone"), strings.NewReader("data")); !adb.Lost(err) {
		t.Errorf("a shell that ended without a word: %v", err)
	}
	if _, err := c.ExecIn(ctx, "emulator-5554", adb.ContentCommand("write --uri said"), strings.NewReader("data")); err == nil || adb.Lost(err) {
		t.Errorf("a command that said why it ended: %v", err)
	}
	if err := c.Push(ctx, "emulator-5554", t.TempDir(), "/sdcard/x"); !adb.Lost(err) {
		t.Errorf("a copy that got no answer: %v", err)
	}
	// The device said why it stopped, and is there.
	there := &adb.Error{Args: []string{"push"}, Msg: "adb: error: failed to copy 'x/f888.txt' to '/sdcard/x/f888.txt': remote couldn't create file: Software caused connection abort\n" +
		"adb: error: failed to read copy response: EOF"}
	if adb.Lost(there) {
		t.Errorf("a copy whose device said why: %v", there)
	}
}
