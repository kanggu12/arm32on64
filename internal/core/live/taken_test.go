package live

import (
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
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
