package live

import (
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
)

// TestEffectiveTakesValuesAsTheRuntime checks that list shows values in capitals, from a
// file written by hand, an app packed before or a property, as the runtime runs them.
func TestEffectiveTakesValuesAsTheRuntime(t *testing.T) {
	st := appState{
		packed: core.Settings{"upscale": "NIS"},
		device: core.Settings{"accuracy": "Exact", "framerate": "OFF", "hud": "Yes"},
		global: map[string]string{},
		props:  map[string]string{"latency": "Low"},
	}
	got, from := st.withSources()
	want := core.Settings{"upscale": "nis", "accuracy": "exact", "framerate": "off", "hud": "on", "latency": "low"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if from["latency"] != core.SourceProperty || from["accuracy"] != core.SourceDevice {
		t.Errorf("sources: %v", from)
	}
}

// TestEffectiveOfAnOlderRuntime checks that list shows values as the runtime of an app packed by 0.1.0 to 0.3.0 runs them:
// it compares words as they are written, and runs one in capitals as the default, or as auto where it reads what is no
// number so; on and off it takes in any case. Its own builds on the way to 0.4.0, and 0.4.0, take every value in any case.
func TestEffectiveOfAnOlderRuntime(t *testing.T) {
	st := appState{
		packed: core.Settings{"upscale": "NIS", "sharpness": "70", "scale": "auto"},
		device: core.Settings{"accuracy": "Exact", "framerate": "OFF", "hud": "Yes", "unityfps": "Off", "antialias": " smaa "},
		global: map[string]string{},
		props:  map[string]string{"latency": "Low"},
	}
	for runtime, want := range map[string]core.Settings{
		"0.3.0": {"upscale": "fsr", "sharpness": "70", "scale": "auto", "accuracy": "fast", "framerate": "auto", "hud": "on", "unityfps": "auto",
			"antialias": "smaa", "latency": "normal"},
		"0.4.0-dev+a6c7a7e": {"upscale": "nis", "accuracy": "exact", "framerate": "off", "hud": "on", "unityfps": "off", "latency": "low"},
		"0.4.0":             {"upscale": "nis", "accuracy": "exact", "framerate": "off", "hud": "on", "unityfps": "off", "latency": "low"},
	} {
		st.facts.Runtime = runtime
		got, from := st.withSources()
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %s = %q, want %q", runtime, k, got[k], v)
			}
		}
		// Where it comes from stays: the value there goes over those below it, whatever the runtime makes of it.
		if from["latency"] != core.SourceProperty || from["accuracy"] != core.SourceDevice {
			t.Errorf("%s: sources %v", runtime, from)
		}
	}
	// Without a word of its runtime, the version that packed it tells.
	st.facts = pack.Facts{Packer: "0.2.1"}
	if got, _ := st.withSources(); got["accuracy"] != "fast" {
		t.Errorf("packed by 0.2.1: %v", got)
	}
}

// TestEffectiveIsWhatTheRuntimeRuns checks that list and report show, of values the runtime does not take, what it runs
// with instead, by the rules of the app's own runtime: from 0.4.1 a rate written plainly from 0 to 1000 alone, a
// percentage within its range, and the default for a word the setting does not have; before it a rate as strtof reads it
// and auto for none; before 0.3.0 no picture settings at all, as nothing read them.
func TestEffectiveIsWhatTheRuntimeRuns(t *testing.T) {
	st := appState{
		packed: core.Settings{"framerate": "30", "upscale": "nis"},
		device: core.Settings{"brightness": "-5", "unityfps": "59.94"},
		global: map[string]string{"stats": "maybe"},
		props:  map[string]string{"framerate": "1e3", "scale": "500", "hud": "maybe", "sharpness": "99999999999999999999"},
	}
	for packer, want := range map[string]core.Settings{
		"0.4.1-dev": {"framerate": "auto", "scale": "200", "hud": "off", "stats": "off", "sharpness": "100", "brightness": "0", "unityfps": "off", "upscale": "nis"},
		"0.4.1":     {"framerate": "auto", "scale": "200", "hud": "off", "stats": "off", "sharpness": "100", "brightness": "0", "unityfps": "off", "upscale": "nis"},
		"0.4.0":     {"framerate": "1000", "scale": "200", "hud": "off", "stats": "off", "sharpness": "100", "brightness": "0", "unityfps": "59.94", "upscale": "nis"},
		"0.2.1":     {"framerate": "1000", "hud": "off", "stats": "off", "unityfps": "59.94"},
	} {
		st.facts = pack.Facts{Packer: packer, Runtime: "0.4.0"}
		if packer == "0.2.1" {
			st.facts.Runtime = "0.2.1"
		}
		got, from := st.withSources()
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", packer, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %s = %q, want %q", packer, k, got[k], v)
			}
		}
		// A value the runtime does not take goes over those below it all the same.
		if from["framerate"] != core.SourceProperty || from["hud"] != core.SourceProperty {
			t.Errorf("%s: sources %v", packer, from)
		}
	}
	// What strtof reads before 0.4.1: hexadecimal, an exponent, inf and nan; what it does not, or below 0, is auto.
	for v, want := range map[string]string{"0x3c": "60", "0X3C": "60", "1e3": "1000", "+60": "60", "59.94": "59.94", "inf": "inf", "NaN": "nan", "-5": "auto", "sixty": "auto", "060": "60"} {
		if got := runsBefore("framerate", v, true, true, true); got != want {
			t.Errorf("0.4.0: framerate=%s runs as %q, want %q", v, got, want)
		}
	}
}

// TestVulkanFromItsRuntime checks that vulkan runs only in an app whose runtime reads it, as its packed file says (from
// 0.7.0, and in every build on the way there, whatever its number): an older app has it among the settings a refresh
// gives it, with the value given to it waiting for that.
func TestVulkanFromItsRuntime(t *testing.T) {
	st := appState{
		packed: core.Settings{"hud": "on"},
		device: core.Settings{"vulkan": "ON"},
		global: map[string]string{},
		props:  map[string]string{},
	}
	for _, c := range []struct {
		runtime, reads string
		runs           bool
		unread         []string
	}{
		{"0.6.2", "", false, []string{"vulkan"}},
		// A build of a release before it, with the Vulkan bridge: its file says so.
		{"0.5.0", "vulkan", true, nil},
		{"0.7.0", "vulkan", true, nil},
		{"0.8.1", "other vulkan", true, nil},
		// A newer tool that packed a runtime without the bridge.
		{"0.7.0", "", false, []string{"vulkan"}},
		// Before 0.4.0 the code cache was not read either.
		{"0.3.0", "", false, []string{"codecache", "vulkan"}},
	} {
		st.facts = pack.Facts{Packer: c.runtime, Runtime: c.runtime, Reads: c.reads}
		got, _ := st.withSources()
		if (got["vulkan"] == "on") != c.runs || got["hud"] != "on" {
			t.Errorf("%s, reads %q: runs with %v", c.runtime, c.reads, got)
		}
		unread, waiting := st.unread()
		if len(unread) != len(c.unread) || (len(unread) > 0 && unread[len(unread)-1] != "vulkan") {
			t.Errorf("%s, reads %q: unread %v, want %v", c.runtime, c.reads, unread, c.unread)
		}
		if c.runs != (waiting == nil) || (!c.runs && waiting["vulkan"] != "on") {
			t.Errorf("%s, reads %q: waiting %v", c.runtime, c.reads, waiting)
		}
	}
	// A property goes over the value on the device in what waits too.
	st.facts = pack.Facts{Packer: "0.6.0", Runtime: "0.6.0"}
	st.props["vulkan"] = "off"
	if _, waiting := st.unread(); waiting["vulkan"] != "off" {
		t.Errorf("waiting with a property: %v", waiting)
	}
	// An app that does not say what packed it is taken to read everything, as runsBy takes it.
	st.facts = pack.Facts{}
	if unread, _ := st.unread(); len(unread) != 0 {
		t.Errorf("no facts: unread %v", unread)
	}
}
