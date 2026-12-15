package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/kanggu12/arm32on64/internal/core"
)

// scene is one state of one screen, reached by keys from the start.
type scene struct {
	name string
	keys string
	// setup changes the made-up service before the interface starts.
	setup func(s *testService)
	// loading is the frame before the devices are read.
	loading bool
}

// Keys reused by many scenes.
const (
	toSettings = "p enter enter enter"
	toPacked   = toSettings + " p"
)

// scenes are every screen and state the interface has: the snapshot tests
// draw each at two sizes and measure them; the screenshots come from them.
var scenes = []scene{
	{name: "home-loading", loading: true},
	{name: "home"},
	{name: "home-native", keys: "down"},
	{name: "home-unauthorized", keys: "down down"},
	{name: "home-apps", keys: "tab"},
	{name: "home-app-changed", keys: "tab down down"},
	{name: "home-emulator", setup: withEmulator},
	{name: "wiz-device-emulator", keys: "p enter enter", setup: withEmulator},
	{name: "home-no-devices", setup: func(s *testService) { s.none = true }},
	{name: "home-error", setup: func(s *testService) {
		s.Fail["Devices"] = "adb was not found: install the Android platform tools and put adb on PATH"
	}},
	{name: "home-list-error", setup: func(s *testService) { s.Fail["List"] = "the device stopped answering" }},
	{name: "wiz-file", keys: "p"},
	{name: "wiz-file-sub", keys: "p up up enter"},
	{name: "wiz-path", keys: "p /"},
	{name: "wiz-path-error", keys: "p / type:nothing.apk enter"},
	{name: "wiz-app", keys: "p enter"},
	{name: "wiz-app-bundle", keys: "p down enter"},
	{name: "wiz-app-has64", keys: "p down down enter"},
	{name: "wiz-app-emulator", keys: "p enter", setup: withEmulator},
	{name: "wiz-app-plan-error", keys: "p enter", setup: func(s *testService) {
		s.Fail["Plan"] = "the runtime bundle has no runtime for arm64-v8a (it has x86_64)"
	}},
	{name: "wiz-inspect-error", keys: "p enter", setup: func(s *testService) {
		s.Fail["Inspect"] = "the file is not an app: it has no AndroidManifest.xml"
	}},
	{name: "wiz-device", keys: "p enter enter"},
	{name: "wiz-device-only", keys: "p enter enter down down"},
	{name: "wiz-device-none", keys: "p enter enter", setup: func(s *testService) { s.none = true }},
	{name: "wiz-device-gone", keys: toSettings + " backspace r", setup: func(s *testService) { s.leaveAfter = 1 }},
	{name: "wiz-settings", keys: toSettings},
	{name: "wiz-settings-moved", keys: toSettings + " right down"},
	{name: "wiz-settings-sheet", keys: toSettings + " enter"},
	{name: "wiz-packing", keys: toPacked, setup: func(s *testService) { s.holdAfter = 25 }},
	// An app with an expansion file, held part way through copying it.
	{name: "wiz-copying", keys: "p down enter enter enter p", setup: func(s *testService) { s.holdAfter = 51 }},
	{name: "wiz-stop", keys: toPacked + " esc", setup: func(s *testService) { s.holdAfter = 25 }},
	{name: "wiz-stopping", keys: toPacked + " esc enter", setup: func(s *testService) { s.holdAfter = 25 }},
	{name: "wiz-quit", keys: toPacked + " q", setup: func(s *testService) { s.holdAfter = 25 }},
	{name: "wiz-updated", keys: toPacked},
	{name: "wiz-installed", keys: "p down down down enter enter enter p"},
	// A packed app on a phone that runs 32-bit code itself: nothing to set there.
	{name: "home-app-native", keys: "down tab", setup: packedOnOldPhone},
	{name: "app-native", keys: "down tab enter", setup: packedOnOldPhone},
	// An app that stops when it starts says nothing of its settings.
	{name: "home-app-silent", keys: "tab", setup: func(s *testService) { s.silent = true }},
	{name: "app-silent", keys: "tab enter", setup: func(s *testService) { s.silent = true }},
	// A computer's first pack, which made its signing key.
	{name: "wiz-installed-key", keys: "p down down down enter enter enter p", setup: func(s *testService) { s.noKey = true }},
	// An app with 64-bit code goes on as it is, without the settings page.
	{name: "wiz-asis-device", keys: "p down down enter enter"},
	{name: "wiz-asis-no-device", keys: "p down down enter enter", setup: func(s *testService) { s.devices = waiting }},
	{name: "wiz-asis-installing", keys: "p down down enter enter enter", setup: func(s *testService) { s.holdAfter = 4 }},
	{name: "wiz-asis-installed", keys: "p down down enter enter enter"},
	{name: "wiz-started", keys: toPacked + " enter"},
	{name: "wiz-install-failed", keys: toPacked, setup: func(s *testService) {
		s.Fail["Install"] = "install failed: the device is out of storage (INSTALL_FAILED_INSUFFICIENT_STORAGE)"
	}},
	// The same on a computer's first pack: the key it made stays.
	{name: "wiz-install-failed-key", keys: toPacked, setup: func(s *testService) {
		s.noKey = true
		s.Fail["Install"] = "install failed: the device is out of storage (INSTALL_FAILED_INSUFFICIENT_STORAGE)"
	}},
	{name: "wiz-packed", keys: "p enter enter down down enter p"},
	{name: "wiz-failed", keys: toPacked, setup: func(s *testService) {
		s.Fail["Pack"] = "could not sign the app: the signing key's file cannot be read"
	}},
	{name: "app", keys: "tab enter"},
	{name: "app-sheet", keys: "tab enter enter"},
	{name: "app-sources", keys: "tab down down enter right right right"},
	{name: "app-pending", keys: "tab enter enter down down enter right down enter up enter"},
	{name: "app-applied", keys: "tab enter enter down down enter a"},
	{name: "app-leave", keys: "tab enter enter down down enter esc"},
	{name: "app-quit", keys: "tab enter enter down down enter q"},
	{name: "app-set-error", keys: "tab enter enter down down enter a", setup: func(s *testService) {
		s.Fail["Set"] = "the device refused the change: it is locked"
	}},
	{name: "app-report", keys: "tab enter r"},
	{name: "key", keys: "k"},
	{name: "key-none", keys: "k", setup: func(s *testService) { s.noKey = true }},
	{name: "key-export", keys: "k e"},
	{name: "key-export-mismatch", keys: "k e tab type:password1 tab type:password2 enter"},
	{name: "key-import", keys: "k i"},
	{name: "key-import-confirm", keys: "k i type:~/arm32on64-signing-key.json tab type:secret-words enter"},
	{name: "key-imported", keys: "k i type:~/arm32on64-signing-key.json tab type:secret-words enter enter"},
	{name: "help", keys: "?"},
}

// packedOnOldPhone puts a packed app on the phone that runs 32-bit code itself.
func packedOnOldPhone(s *testService) {
	devices, _ := s.Service.Devices(context.Background(), nil)
	for _, d := range devices {
		if d.Supports32 {
			s.Service.Install(context.Background(), d.Serial, core.PackOptions{Input: "/home/user/Downloads/marble-run.apk"}, func(core.Step) {})
		}
	}
}

// waiting is a lone phone on which USB debugging has not been allowed yet.
var waiting = []core.Device{{Serial: "0B3F2C7A19DE", State: "unauthorized"}}

// withEmulator lists an x86_64 emulator alone, as one with ARM
// translation lists its code: packing for it makes a test build.
func withEmulator(s *testService) {
	s.devices = []core.Device{{Serial: "emulator-5590", State: "device", Model: "sdk_gphone_x86_64", Android: "11", SDK: 30,
		ABIs: []string{"x86_64", "x86", "arm64-v8a", "armeabi-v7a", "armeabi"}, Supports32: true, PackABI: "x86_64"}}
}

// sizes are the two sizes every scene is drawn at: the least terminal
// people use, and a roomy one.
var sizes = [][2]int{{80, 24}, {120, 40}}

// draw is a scene's frame at a size, on a dark or a light background.
func (sc scene) draw(w, h int, dark bool) string {
	return sc.model(w, h, dark).render()
}

// model is the interface in a scene's state.
func (sc scene) model(w, h int, dark bool) model {
	s := newTestService()
	if sc.setup != nil {
		sc.setup(s)
	}
	var svc core.Service = s
	if sc.loading {
		m := newModel(context.Background(), svc, newMemFS(), dark)
		m.width, m.height, m.still, m.now = w, h, true, snapshotNow
		return m
	}
	return snapshot(svc, newMemFS(), w, h, dark, strings.Fields(sc.keys))
}

// TestWriteFrames writes every scene's frame, with its colours and as text,
// for looking at the design and for the screenshots, when A64_FRAMES names
// a folder. It checks nothing on its own.
func TestWriteFrames(t *testing.T) {
	dir := os.Getenv("A64_FRAMES")
	if dir == "" {
		t.Skip("set A64_FRAMES to write the frames")
	}
	at := sizes
	// A64_SIZE draws the frames at another size instead, such as 100x30.
	if v := os.Getenv("A64_SIZE"); v != "" {
		var w, h int
		if _, err := fmt.Sscanf(v, "%dx%d", &w, &h); err != nil {
			t.Fatalf("A64_SIZE %q: want WIDTHxHEIGHT", v)
		}
		at = [][2]int{{w, h}}
	}
	for _, sc := range scenes {
		for _, sz := range at {
			for _, dark := range []bool{true, false} {
				bg := "light"
				if dark {
					bg = "dark"
				}
				f := sc.draw(sz[0], sz[1], dark)
				base := filepath.Join(dir, sc.name+"-"+itoa(sz[0])+"x"+itoa(sz[1])+"-"+bg)
				if err := os.WriteFile(base+".ansi", []byte(f), 0o644); err != nil {
					t.Fatal(err)
				}
				if dark {
					os.WriteFile(filepath.Join(dir, sc.name+"-"+itoa(sz[0])+"x"+itoa(sz[1])+".txt"), []byte(ansi.Strip(f)+"\n"), 0o644)
				}
			}
		}
	}
}

// itoa writes a number.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}
