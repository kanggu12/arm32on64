package pack

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
)

// TestPreviewSaysWhatPackDoes gives the lines and SDKs Pack then gives, for a phone and
// for an emulator's test build, with the target raised and not, and writes nothing.
func TestPreviewSaysWhatPackDoes(t *testing.T) {
	for _, c := range []struct {
		host     string
		settings core.Settings
	}{
		{"", nil},
		{"x86_64", nil},
		{"", core.Settings{core.KeyRaiseTarget: "off"}},
	} {
		dir := t.TempDir()
		o := options(t, sampleAPK(t, dir))
		o.HostABI, o.Settings = c.host, c.settings
		plan, err := Preview(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		// Nothing written: the folder holds the input alone.
		if es, _ := os.ReadDir(dir); len(es) != 1 {
			t.Fatalf("%q: Preview wrote %v", c.host, es)
		}
		res, err := Pack(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(plan.Changes, core.Planned(res.Changes)) {
			t.Errorf("%q %v: the plan says\n%s\nand Pack\n%s", c.host, c.settings, strings.Join(plan.Changes, "\n"), strings.Join(res.Changes, "\n"))
		}
		want := c.host
		if want == "" {
			want = "arm64-v8a"
		}
		if plan.HostABI != want || plan.MinSDK != res.Info.MinSDK || plan.TargetSDK != res.Info.TargetSDK {
			t.Errorf("%q %v: plan %s %d %d, packed %d %d", c.host, c.settings, plan.HostABI, plan.MinSDK, plan.TargetSDK, res.Info.MinSDK, res.Info.TargetSDK)
		}
	}
}

// TestPreviewRefusesWhatPackRefuses gives Pack's own words for an app it cannot pack, and
// says a key is made on the first pack when there is none yet.
func TestPreviewRefusesWhatPackRefuses(t *testing.T) {
	dir := t.TempDir()
	o := options(t, sampleAPK(t, dir))
	o.Key = nil
	plan, err := Preview(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if last := plan.Changes[len(plan.Changes)-1]; last != "signs it with this computer's key, made on the first pack, in a certificate for this app alone" {
		t.Errorf("without a key: %q", last)
	}
	o = options(t, sampleAPK(t, dir))
	o.HostABI = "x86"
	_, perr := Preview(context.Background(), o)
	_, err = Pack(context.Background(), o)
	if perr == nil || err == nil || perr.Error() != err.Error() {
		t.Errorf("an ABI the runtime lacks: plan %v, pack %v", perr, err)
	}
	o.HostABI = ""
	o.Settings = core.Settings{"framerate": "fast"}
	if _, err := Preview(context.Background(), o); err == nil || !strings.Contains(err.Error(), "framerate") {
		t.Errorf("a bad setting: %v", err)
	}
}
