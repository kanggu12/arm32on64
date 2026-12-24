package core

import (
	"reflect"
	"strings"
	"testing"
)

// TestValidate accepts every documented value and refuses others.
func TestValidate(t *testing.T) {
	// Keys and words in lower case, a rate in its plain form.
	good := Settings{"FrameRate": "060", "pacing": "OFF", "latency": "Low", "unityfps": "auto", "hud": "on", "accuracy": "exact",
		"stats": "", "trace": "off", "raisetarget": "on", "scale": "067", "upscale": "NIS", "sharpness": "0", "saturation": "200", "CodeCache": "Off"}
	out, err := good.Validate()
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{"framerate": "60", "pacing": "off", "latency": "low", "unityfps": "auto", "hud": "on", "accuracy": "exact",
		"stats": "", "trace": "off", "raisetarget": "on", "scale": "67", "upscale": "nis", "sharpness": "0", "saturation": "200", "codecache": "off"}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("%v", out)
	}
	for _, bad := range []Settings{
		{"speed": "fast"},
		{"framerate": "fast"},
		{"framerate": "0.5"},
		{"framerate": "5000"},
		{"pacing": "60"},
		{"accuracy": "on"},
		{"codecache": "check"},
		{"scale": "49"},
		{"scale": "201"},
		{"scale": "half"},
		{"sharpness": "auto"},
		{"upscale": "50"},
		{"sharpness": "101"},
		{"brightness": "-1"},
	} {
		if _, err := bad.Validate(); err == nil {
			t.Fatalf("%v was accepted", bad)
		}
	}
	// Every key has a description.
	for _, k := range SettingKeys {
		if _, ok := Setting(k); !ok {
			t.Fatalf("%s has no description", k)
		}
	}
}

// TestParseSettings reads key=value arguments.
func TestParseSettings(t *testing.T) {
	s, err := ParseSettings([]string{"framerate=120", "hud=on", "trace="})
	if err != nil || !reflect.DeepEqual(s, Settings{"framerate": "120", "hud": "on", "trace": ""}) {
		t.Fatalf("%v %v", s, err)
	}
	if _, err := ParseSettings([]string{"framerate"}); err == nil {
		t.Fatal("an argument without = was accepted")
	}
}

// TestDefaults gives every key a default the key itself accepts.
func TestDefaults(t *testing.T) {
	d := Defaults()
	if len(d) != len(SettingKeys) {
		t.Fatalf("%d defaults for %d keys", len(d), len(SettingKeys))
	}
	if _, err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	if d[KeyPacing] != "on" || d[KeyRaiseTarget] != "on" || d[KeyUnityFPS] != "off" {
		t.Fatalf("%v", d)
	}
}

// TestTakenValue checks values as the runtime takes them: in any case, trimmed, and the
// other words for on and off where a setting takes those.
func TestTakenValue(t *testing.T) {
	for _, c := range []struct{ key, in, want string }{
		{KeyAccuracy, "Exact", "exact"},
		{KeyFrameRate, "OFF", "off"},
		{KeyLatency, " Low\t", "low"},
		{KeyUpscale, "NIS", "nis"},
		{KeyHUD, "Yes", "on"},
		{KeyStats, "0", "off"},
		{KeyFrameRate, "1", "1"},
		{KeyAccuracy, "CAF\xc9", "caf\xc9"},
		{"foo", "BAR", "bar"},
		{KeyHUD, "", ""},
	} {
		if got := TakenValue(c.key, c.in); got != c.want {
			t.Errorf("TakenValue(%q, %q) = %q, want %q", c.key, c.in, got, c.want)
		}
	}
}

// TestRunsWith checks the values the runtime runs a setting with for what anyone may have set: those it takes, a
// percentage within its range, and the default for the rest.
func TestRunsWith(t *testing.T) {
	for kv, want := range map[string]string{
		"framerate=60": "60", "framerate=0": "0", "framerate=off": "off", "framerate=Auto": "auto", "framerate=1000": "1000", "framerate= 30 ": "30",
		"framerate=1001": "auto", "framerate=1e3": "auto", "framerate=0x3c": "auto", "framerate=060": "auto", "framerate=+60": "auto", "framerate=59.94": "auto",
		"framerate=nan": "auto", "framerate=inf": "auto", "framerate=-5": "auto",
		"unityfps=120": "120", "unityfps=0": "off", "unityfps=AUTO": "auto", "unityfps=59.94": "off",
		"scale=75": "75", "scale=500": "200", "scale=-5": "50", "scale=060": "60", "scale=+80": "80", "scale=Auto": "auto", "scale=99999999999999999999": "200",
		"scale=-99999999999999999999": "50", "scale=1e2": "100", "scale=75%": "100",
		"sharpness=101": "100", "brightness=-1": "0", "saturation=250": "200",
		"hud=Yes": "on", "hud=0": "off", "hud=maybe": "off", "pacing=maybe": "on", "accuracy=Exact": "exact", "accuracy=fastest": "fast",
		"upscale=NIS": "nis", "upscale=bicubic": "fsr", "latency=lowest": "normal", "codecache=check": "check", "codecache=sometimes": "on",
		"hud=": "", "hud=  ": "", "speed=9": "",
	} {
		k, v, _ := strings.Cut(kv, "=")
		if got := RunsWith(k, v); got != want {
			t.Errorf("%s runs as %q, want %q", kv, got, want)
		}
	}
}

// TestSetNotesAskForARefresh checks the note of a setting the app's runtime does not read.
func TestSetNotesAskForARefresh(t *testing.T) {
	r := SetResult{Package: "com.example.game", Unread: []string{KeyVulkan}}
	notes := r.Notes()
	if len(notes) != 1 || notes[0] != "its runtime does not read vulkan: a refresh gives it one that does, and keeps the setting" {
		t.Errorf("notes: %q", notes)
	}
	if len(SetResult{}.Notes()) != 0 {
		t.Errorf("notes of nothing unread")
	}
}
