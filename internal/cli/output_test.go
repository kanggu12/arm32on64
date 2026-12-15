package cli

import (
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// TestDevicesJSONListsNoABIsAsEmpty prints "abis": [] for a device that told adb nothing,
// never null: a program loops over it either way.
func TestDevicesJSONListsNoABIsAsEmpty(t *testing.T) {
	svc := devicesOnly{fake.New(), []core.Device{{Serial: "0B3F2C7A19DE", State: "unauthorized"}}}
	code, out, _ := runWith(t, svc, "devices", "--json")
	if code != 0 || !strings.Contains(out, `"abis": []`) || strings.Contains(out, "null") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}
