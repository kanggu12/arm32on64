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
	// A hand-edited file: spaces, upper case keys, comments after values, Windows line ends.
	_, s = ParseSettingsFile([]byte("  Pacing = off # slower\r\nno equals sign\r\n=nokey\r\n"))
	if !reflect.DeepEqual(s, core.Settings{core.KeyPacing: "off"}) {
		t.Fatalf("hand-edited: %v", s)
	}
}
