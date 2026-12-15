package adb_test

import (
	"context"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
)

// TestDeviceSerialWithSpace keeps a serial whole when it has a space in it: adb puts a tab
// between the serial and the state, and the serial is all that comes before it.
func TestDeviceSerialWithSpace(t *testing.T) {
	c, _ := client(t,
		// One device whose serial has a space, waiting for USB debugging to be allowed.
		adbtest.Rule{Match: `^devices$`, Out: "List of devices attached\nexample serial 1\tunauthorized\n\n"})
	got, err := c.Devices(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Serial != "example serial 1" || got[0].State != "unauthorized" {
		t.Fatalf("devices %+v", got)
	}
}
