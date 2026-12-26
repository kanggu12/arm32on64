package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
	toPacked   = toSettings + " enter"
	// toFirst goes from the settings page's button to its first setting, in
	// tiles and in a list.
	toFirst = " up up up up up up up up up"
	// toPicture opens the picture's settings on Field Notes' page.
	toPicture = "tab enter right right enter"
	// toBackup opens the made-up backup through the box for a path.
	toBackup = "p / ctrl+u type:~/Saves/com.example.lanternquest-2026-12-08.backup.zip enter"
)

// withRelease has a newer release of arm32on64 out.
func withRelease(s *testService) {
	s.Newest = core.Release{Version: "0.3.0", Running: "0.2.1", Newer: true, Page: "https://github.com/kanggu12/arm32on64/releases/tag/v0.3.0"}
}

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
	{name: "wiz-settings-moved", keys: toSettings + toFirst + " right down"},
	{name: "wiz-settings-sheet", keys: toSettings + toFirst + " enter"},
	{name: "wiz-picture", keys: toSettings + toFirst + " right right right enter"},
	{name: "wiz-packing", keys: toPacked, setup: func(s *testService) { s.holdAfter = 25 }},
	// An app with an expansion file, held part way through copying it.
	{name: "wiz-copying", keys: "p down enter enter enter p", setup: func(s *testService) { s.holdAfter = 51 }},
	// The same as an update, of which a stop takes no file away.
	{name: "wiz-stop-update", keys: "p down enter enter enter p esc", setup: func(s *testService) { farmInstalled(s); s.holdAfter = 51 }},
	{name: "wiz-stopped-update", keys: "p down enter enter enter p", setup: func(s *testService) { farmInstalled(s); s.cut = context.Canceled }},
	{name: "wiz-failed-update", keys: "p down enter enter enter p", setup: func(s *testService) {
		farmInstalled(s)
		s.cut = errors.New("the connection to the device was lost while copying main.104.org.example.pixelfarm.obb: connect it again, then install again")
	}},
	{name: "wiz-stopped", keys: "p down enter enter enter p", setup: func(s *testService) { s.cut = context.Canceled }},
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
	{name: "app-picture", keys: toPicture},
	{name: "app-picture-choices", keys: toPicture + " enter"},
	{name: "app-picture-changed", keys: toPicture + " enter up up up up enter down down down enter down enter esc"},
	{name: "app-pacing-changed", keys: "tab enter right enter down enter down enter"},
	{name: "app-sources", keys: "tab down down enter right right right right"},
	{name: "app-pending", keys: "tab enter enter down down enter down down enter up enter"},
	{name: "app-applied", keys: "tab enter enter down down enter a"},
	// One that a property went over: it is applied, and the property gone.
	{name: "app-applied-property", keys: "tab down down enter right right right right enter down enter a"},
	{name: "app-leave", keys: "tab enter enter down down enter esc"},
	{name: "app-quit", keys: "tab enter enter down down enter q"},
	{name: "app-set-error", keys: "tab enter enter down down enter a", setup: func(s *testService) {
		s.Fail["Set"] = "the device refused the change: it is locked"
	}},
	{name: "app-report", keys: "tab enter r"},
	// A game's controller: what its mapping has, none, and a file of one imported, exported or cleared.
	{name: "app-controls", keys: "tab down enter c"},
	{name: "app-controls-none", keys: "tab enter c"},
	{name: "app-controls-import", keys: "tab enter c i"},
	{name: "app-controls-import-wrong", keys: "tab enter c i type:~/wrong-controls.txt enter"},
	{name: "app-controls-imported", keys: "tab enter c i type:~/marble-run-controls.txt enter"},
	{name: "app-controls-export", keys: "tab down enter c e"},
	{name: "app-controls-clear", keys: "tab down enter c x"},
	{name: "app-controls-cleared", keys: "tab down enter c x enter"},
	{name: "key", keys: "k"},
	{name: "key-none", keys: "k", setup: func(s *testService) { s.noKey = true }},
	{name: "key-export", keys: "k e"},
	{name: "key-export-mismatch", keys: "k e tab type:password1 tab type:password2 enter"},
	{name: "key-import", keys: "k i"},
	{name: "key-import-confirm", keys: "k i type:~/arm32on64-signing-key.json tab type:secret-words enter"},
	{name: "key-imported", keys: "k i type:~/arm32on64-signing-key.json tab type:secret-words enter enter"},
	{name: "help", keys: "?"},
	// A newer release of arm32on64: told, asked about, under way, in place,
	// and one that could not be downloaded.
	{name: "update-out", setup: withRelease},
	{name: "update-ask", keys: "u", setup: withRelease},
	{name: "update-download", keys: "u enter", setup: func(s *testService) { withRelease(s); s.holdAfter = 6 }},
	{name: "update-done", keys: "u enter", setup: withRelease},
	{name: "update-error", keys: "u enter", setup: func(s *testService) {
		withRelease(s)
		s.Fail["UpdateTool"] = "could not reach GitHub: no such host"
	}},
	// In the container image, the image to pull.
	{name: "update-image", keys: "u", setup: func(s *testService) {
		withRelease(s)
		s.Newest.Image = "ghcr.io/kanggu12/arm32on64"
	}},
	// Devices whose names say the same: two phones of one model, and one
	// phone that is there over its cable and over Wi-Fi.
	{name: "home-twins", setup: func(s *testService) { s.devices = twins }},
	{name: "home-both-ways", setup: func(s *testService) { s.devices = bothWays }},
	{name: "wiz-device-twins", keys: "p enter enter", setup: func(s *testService) { s.devices = twins }},
	{name: "wiz-device-both-ways", keys: "p enter enter", setup: func(s *testService) { s.devices = bothWays }},
	{name: "wiz-installed-twin", keys: toPacked, setup: func(s *testService) { s.devices = twins }},
	// A phone that runs 32-bit code itself, alone: it gets the original.
	{name: "wiz-native-app", keys: "p enter", setup: func(s *testService) { s.devices = mixed[1:2] }},
	{name: "wiz-native-device", keys: "p enter enter", setup: func(s *testService) { s.devices = mixed[1:2] }},
	{name: "wiz-native-installed", keys: "p enter enter enter", setup: func(s *testService) { s.devices = mixed[1:2] }},
	// Every kind of device at once, the ones the app cannot go to with why.
	{name: "wiz-device-mixed", keys: "p enter enter", setup: func(s *testService) { s.devices = mixed }},
	{name: "wiz-device-waiting", keys: "p enter enter", setup: func(s *testService) { s.devices = waiting }},
	{name: "home-waiting", setup: func(s *testService) { s.devices = waiting }},
	// The phone asks the person something while the app is installed.
	{name: "wiz-asks", keys: toPacked, setup: func(s *testService) {
		s.asks = "Google Play Protect asks about the app on the device: choose More details, then Install anyway"
	}},
	{name: "wiz-key-export", keys: toPacked + " down enter", setup: func(s *testService) { s.noKey = true }},
	{name: "wiz-key-kept", keys: toPacked + " down enter ctrl+u type:~/key-copy.json tab type:password1 tab type:password1 enter", setup: func(s *testService) { s.noKey = true }},
	{name: "wiz-settings-tile", keys: toSettings + " up"},
	{name: "wiz-cut-file", keys: "p enter", setup: func(s *testService) {
		s.Fail["Inspect"] = "marble-run.apk is cut short or damaged: download it again"
	}},
	{name: "home-started", keys: "tab s"},
	{name: "home-app-scrolled", keys: "tab pgdown"},
	// Apps that no packing makes run, and a bundle with files left behind.
	{name: "wiz-app-x86", keys: "p enter", setup: func(s *testService) { s.file = x86Only }},
	{name: "wiz-app-partial", keys: "p enter", setup: func(s *testService) {
		s.file = func(i *core.ApkInfo) { i.ABIs, i.Engine, i.Partial = nil, "", true }
	}},
	{name: "wiz-left-out", keys: "p down enter enter enter enter", setup: func(s *testService) { s.file = leavesFiles }},
	{name: "wiz-asis-left-out", keys: "p down down enter", setup: func(s *testService) { s.file = leavesFiles }},
	// One of two phones has not answered yet; then it has had its time.
	{name: "home-asking", setup: oneUnheard},
	{name: "home-asking-row", keys: "up", setup: oneUnheard},
	{name: "wiz-device-asking", keys: "p enter enter", setup: oneUnheard},
	{name: "home-not-answering", keys: "up", setup: func(s *testService) { s.devices = oneSilent }},
	{name: "wiz-device-not-answering", keys: "p enter enter", setup: func(s *testService) { s.devices = oneSilent }},
	// A phone that runs 32-bit code itself whose packed apps are still read,
	// and one that did not say which it has.
	{name: "wiz-device-apps-reading", keys: "p enter enter", setup: func(s *testService) { s.devices, s.unlisted = mixed[:2], mixed[1].Serial }},
	{name: "wiz-device-apps-unknown", keys: "p enter enter", setup: func(s *testService) { s.devices = mixed[1:2]; s.Fail["List"] = "the device stopped answering" }},
	// An app with an expansion file, for a phone that runs 32-bit code itself.
	{name: "wiz-device-obb", keys: "p enter enter down", setup: func(s *testService) { s.file = withObb }},
	{name: "wiz-app-scrolled", keys: "p enter pgdown"},
	// An app on one phone taken to another, with its data.
	{name: "move-from", keys: "m"},
	{name: "move-from-none", keys: "m", setup: func(s *testService) { s.none = true }},
	{name: "move-from-waiting", keys: "m", setup: func(s *testService) { s.devices = waiting }},
	{name: "move-from-mixed", keys: "m", setup: func(s *testService) { s.devices = mixed }},
	{name: "move-finding", keys: "m enter", setup: func(s *testService) { s.finding = true }},
	{name: "move-apps", keys: "m enter"},
	{name: "move-apps-folder", keys: "m enter down"},
	{name: "move-apps-shared", keys: "m enter down down"},
	{name: "move-apps-packed", keys: "m up enter"},
	{name: "move-apps-none", keys: "m enter", setup: func(s *testService) { s.nothing = true }},
	{name: "move-apps-error", keys: "m enter", setup: func(s *testService) { s.Fail["Scan"] = "the device stopped answering" }},
	{name: "move-to", keys: "m enter enter"},
	{name: "move-to-mixed", keys: "m enter enter", setup: func(s *testService) { s.devices = mixed }},
	{name: "move-to-only", keys: "m enter enter", setup: func(s *testService) { s.devices = oldPhone }},
	{name: "move-asks", keys: "m enter enter enter", setup: func(s *testService) { s.holdAfter = 1 }},
	{name: "move-moving", keys: "m enter enter enter", setup: func(s *testService) { s.holdAfter = 60 }},
	{name: "move-stop", keys: "m enter enter enter esc", setup: func(s *testService) { s.holdAfter = 60 }},
	{name: "move-done", keys: "m enter down enter enter"},
	{name: "move-done-part", keys: "m enter down down enter enter"},
	{name: "move-failed", keys: "m enter enter enter", setup: func(s *testService) {
		s.Fail["Restore"] = "R5CX10ABCDE has no room for the app's data: free 120 MB more, then run this again"
	}},
	{name: "move-replace", keys: "m enter enter enter", setup: lanternInstalled},
	{name: "move-has", keys: "m enter enter", setup: lanternInstalled},
	{name: "move-another", keys: "m enter enter enter down enter"},
	{name: "save-done", keys: "m enter down enter down enter"},
	{name: "save-saving", keys: "m enter down enter down enter", setup: func(s *testService) { s.holdAfter = 8 }},
	// A backup chosen as an app file is.
	{name: "restore-file", keys: "p left down enter"},
	{name: "restore-app", keys: toBackup},
	{name: "restore-device", keys: toBackup + " enter"},
	{name: "restore-done", keys: toBackup + " enter enter"},
	// Apps that an older version packed.
	{name: "home-outdated", keys: "tab", setup: packedBefore},
	{name: "app-outdated", keys: "tab enter", setup: packedBefore},
	{name: "refresh-ask", keys: "tab f", setup: packedBefore},
	{name: "refresh-for-settings", keys: toPicture + " enter down enter esc a", setup: packedBefore},
	{name: "refresh-all-ask", keys: "f", setup: packedBefore},
	{name: "refresh-all-running", keys: "f enter", setup: func(s *testService) { packedBefore(s); s.holdAfter = 12 }},
	{name: "refresh-all-done", keys: "f enter", setup: packedBefore},
	{name: "refresh-all-failed", keys: "f enter", setup: func(s *testService) { packedBefore(s); s.refuses = "org.example.marblerun" }},
	{name: "refresh-for-move", keys: "m up enter enter enter", setup: packedBefore},
	{name: "app-own-rate", keys: "tab enter enter", setup: func(s *testService) {
		s.Set(context.Background(), newSerial, "com.example.fieldnotes", core.Settings{core.KeyFrameRate: "75"})
	}},
	{name: "move-apps-refresh", keys: "m up enter", setup: packedBefore},
	{name: "refresh-running", keys: "tab f enter", setup: func(s *testService) { packedBefore(s); s.holdAfter = 12 }},
	{name: "refresh-done", keys: "tab f enter", setup: packedBefore},
	{name: "refresh-failed", keys: "tab f enter", setup: func(s *testService) {
		packedBefore(s)
		s.Fail["Refresh"] = "the device is out of storage (INSTALL_FAILED_INSUFFICIENT_STORAGE)"
	}},
	{name: "wiz-app-renews", keys: "p enter", setup: func(s *testService) {
		s.file = func(i *core.ApkInfo) {
			i.Packed, i.PackedBy, i.ABIs = true, "0.0.9", []string{"arm64-v8a", "armeabi-v7a"}
		}
	}},
}

// phone is a made-up ready phone.
func phone(serial, model, android string, sdk int, abis ...string) core.Device {
	d := core.Device{Serial: serial, State: "device", Model: model, Android: android, SDK: sdk, ABIs: abis, PackABI: core.PackABIFor(abis)}
	for _, a := range abis {
		d.Supports32 = d.Supports32 || a != "arm64-v8a" && a != "x86_64"
	}
	return d
}

// twins are two phones of one model.
var twins = []core.Device{
	phone("R5CX10ABCDE", "Example Phone X9 Ultra", "17", 37, "arm64-v8a"),
	phone("R5CX10ABCFG", "Example Phone X9 Ultra", "17", 37, "arm64-v8a"),
}

// oneSilent is a phone that answers beside one that does not.
var oneSilent = []core.Device{
	{Serial: "192.0.2.10:41235", State: core.NotAnswering},
	phone("R5CX10ABCDE", "Example Phone X9", "17", 37, "arm64-v8a"),
}

// oneUnheard is the same while the first may still answer.
func oneUnheard(s *testService) { s.devices, s.unheard = oneSilent, oneSilent[0].Serial }

// x86Only makes the app file one for x86 alone.
func x86Only(i *core.ApkInfo) { i.ABIs, i.Engine = []string{"x86"}, "" }

// leavesFiles gives the app file's bundle files that are not carried.
func leavesFiles(i *core.ApkInfo) {
	i.NotCarried = []string{"Android/data/" + i.Package + "/files/levels.dat", "Android/data/" + i.Package + "/files/voices.dat"}
}

// withObb gives the app file an expansion file.
func withObb(i *core.ApkInfo) { i.OBBs = []string{"main.104." + i.Package + ".obb"} }

// bothWays is one phone, there over its cable and over Wi-Fi.
var bothWays = []core.Device{
	phone("R5CX10ABCDE", "Example Phone X9 Ultra", "17", 37, "arm64-v8a"),
	phone("192.0.2.10:41235", "Example Phone X9 Ultra", "17", 37, "arm64-v8a"),
}

// mixed is one device of each kind: one that needs arm32on64, one that runs
// 32-bit code itself, one older than the apps ask for, and one without ARM
// code at all.
var mixed = []core.Device{
	phone("R5CX10ABCDE", "Example Phone X9", "17", 37, "arm64-v8a"),
	phone("HT7A1B2C3D4", "Example One", "12", 31, "arm64-v8a", "armeabi-v7a", "armeabi"),
	phone("OLD32BIT01", "Old Tab", "4.0", 14, "armeabi-v7a", "armeabi"),
	phone("X86BOX0001", "Example TV Box", "9", 28, "x86"),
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

// farmInstalled puts the bundle with an expansion file on the first phone.
func farmInstalled(s *testService) {
	devices, _ := s.Service.Devices(context.Background(), nil)
	s.Service.Install(context.Background(), devices[0].Serial, core.PackOptions{Input: "/home/user/Downloads/pixel-farm.xapk"}, nil)
}

// lanternInstalled puts the first of the older phone's apps on the other one,
// with data of its own.
func lanternInstalled(s *testService) {
	devices, _ := s.Service.Devices(context.Background(), nil)
	s.Service.Restore(context.Background(), devices[0].Serial, "com.example.lanternquest-2026-12-01.backup.zip", core.RestoreOptions{}, nil)
}

// packedBefore has the apps on the first phone packed by an older version.
func packedBefore(s *testService) { s.older = true }

// oldPhone is a phone that runs 32-bit code itself, alone.
var oldPhone = []core.Device{phone("emulator-5554", "Example One", "12", 31, "arm64-v8a", "armeabi-v7a", "armeabi")}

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
	// A64_SCENES, a pattern, draws only the scenes whose names it is in.
	only := regexp.MustCompile(os.Getenv("A64_SCENES"))
	// The third look is the one without colour: NO_COLOR's, and a terminal's
	// with 16 colours.
	for _, look := range []string{"dark", "light", "plain"} {
		if look == "plain" {
			t.Setenv("NO_COLOR", "1")
		}
		for _, sc := range scenes {
			if !only.MatchString(sc.name) {
				continue
			}
			for _, sz := range at {
				f := sc.draw(sz[0], sz[1], look != "light")
				base := filepath.Join(dir, sc.name+"-"+itoa(sz[0])+"x"+itoa(sz[1]))
				if err := os.WriteFile(base+"-"+look+".ansi", []byte(f), 0o644); err != nil {
					t.Fatal(err)
				}
				if look == "dark" {
					os.WriteFile(base+".txt", []byte(ansi.Strip(f)+"\n"), 0o644)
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
