package pack

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
)

// TestSettingsFileRoundTrip writes and reads the settings file, as packing and List do.
func TestSettingsFileRoundTrip(t *testing.T) {
	facts := Facts{App: "Two\nLines", Packer: "1.0.0", Runtime: "2.0.0", Engine: "unity-il2cpp"}
	data := SettingsFile(facts, core.Settings{core.KeyFrameRate: "90", core.KeyRaiseTarget: "off", core.KeyHUD: ""})
	text := string(data)
	// Packing-only settings and defaults are not written.
	if strings.Contains(text, "raisetarget") || strings.Contains(text, "hud") {
		t.Fatalf("written:\n%s", text)
	}
	got, s := ParseSettingsFile(data)
	if got.App != "Two Lines" || got.Packer != "1.0.0" || got.Runtime != "2.0.0" || got.Engine != "unity-il2cpp" {
		t.Fatalf("facts %+v", got)
	}
	if !reflect.DeepEqual(s, core.Settings{core.KeyFrameRate: "90"}) {
		t.Fatalf("settings %v", s)
	}
	// Why the app needs Vulkan, which the runtime reads among the comments (runtime/src/settings_text.h, settings_facts),
	// and nothing where it does not.
	vulkan := SettingsFile(Facts{Packer: "1.0.0", Vulkan: "libgame.so links libvulkan.so"}, core.Settings{})
	if got, _ := ParseSettingsFile(vulkan); !strings.Contains(string(vulkan), "\n# vulkan: libgame.so links libvulkan.so\n") ||
		got.Vulkan != "libgame.so links libvulkan.so" {
		t.Fatalf("the Vulkan fact: %+v in\n%s", got, vulkan)
	}
	if strings.Contains(text, "vulkan") {
		t.Fatalf("a Vulkan fact for an app that does not need it:\n%s", text)
	}
	// What the runtime reads that its version does not tell, for the tool; nothing for a runtime before it.
	reads := SettingsFile(Facts{Packer: "1.0.0", Reads: "vulkan"}, core.Settings{})
	if got, _ := ParseSettingsFile(reads); !strings.Contains(string(reads), "\n# reads: vulkan\n") || got.Reads != "vulkan" {
		t.Fatalf("the reads fact: %+v in\n%s", got, reads)
	}
	if strings.Contains(text, "reads") {
		t.Fatalf("a reads fact without one:\n%s", text)
	}
	// A hand-edited file: spaces, upper case keys, comments after values, Windows line ends.
	_, s = ParseSettingsFile([]byte("  Pacing = off # slower\r\nno equals sign\r\n=nokey\r\n"))
	if !reflect.DeepEqual(s, core.Settings{core.KeyPacing: "off"}) {
		t.Fatalf("hand-edited: %v", s)
	}
}

// TestParseSettingsFileAsTheRuntime reads the files runtime/tests/host/settings_test.cpp and
// the bootstrap's SettingsTest read, and gets what they get.
func TestParseSettingsFileAsTheRuntime(t *testing.T) {
	x := strings.Repeat("x", 65524)
	for _, c := range []struct {
		name, file string
		want       core.Settings
	}{
		{"carriage returns alone end lines", "hud=on\rstats=on\r", core.Settings{"hud": "on", "stats": "on"}},
		{"Windows line ends", "hud=on\r\nstats=on\r\n", core.Settings{"hud": "on", "stats": "on"}},
		{"control bytes at the ends", "hud=on\x00\n\x01stats=on\nfps\x01x=1\n", core.Settings{"hud": "on", "stats": "on", "fps\x01x": "1"}},
		{"values as written", "accuracy=Exact\nHUD = Yes # mine\n", core.Settings{"accuracy": "Exact", "hud": "Yes"}},
		{"a file past 64 KB read to its 64th KB", x + "\nframerate=120\nhud=on\n", core.Settings{"framerate": "1"}},
		{"a file of exactly 64 KB read whole", x + "\nframerate=1", core.Settings{"framerate": "1"}},
		{"bytes that are not UTF-8", "# caf\xe9\n\xff\xfe\naccuracy=exact\n", core.Settings{"accuracy": "exact"}},
	} {
		if _, got := ParseSettingsFile([]byte(c.file)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}
