package core

import (
	"reflect"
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
