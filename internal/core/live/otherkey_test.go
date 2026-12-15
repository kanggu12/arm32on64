package live

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
)

// TestInstalledWithAnotherKey says what is in the way when Android refuses an update for
// its key: the original app, which only goes by uninstalling it, or one packed with
// another key, which the key it was packed with also updates.
func TestInstalledWithAnotherKey(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	opts := Options{Version: "0.1.0", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}
	const refused = "adb: failed to install x.apk: Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE: Package org.example.sample " +
		"signatures do not match previously installed version; ignoring!]"
	for _, c := range []struct {
		name      string
		providers string // what dumpsys lists: the bootstrap's provider when the installed app is packed
		says      string
		never     string
	}{
		{"original", "Published content providers (by class):\n", "the original app is installed", "key import"},
		{"packed", "Published content providers (by class):\n  org.example.sample/" + bootstrap.Class + " (pid=1)\n",
			"arm32on64 key import", "original"},
	} {
		t.Run(c.name, func(t *testing.T) {
			adbtest.New(t, append(adbtest.DeviceRules(),
				adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.sample\n"},
				adbtest.Rule{Match: `shell dumpsys package providers$`, Out: c.providers},
				adbtest.Rule{Match: `^-s emulator-5554 install`, Err: refused, Code: 1})...)
			_, err := New(opts).Install(context.Background(), "emulator-5554",
				core.PackOptions{Input: app, HostABI: "arm64-v8a"}, nil)
			if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), c.never) {
				t.Fatalf("%v", err)
			}
		})
	}
}
