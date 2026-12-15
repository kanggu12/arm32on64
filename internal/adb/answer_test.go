package adb_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
)

// silentFirst is adb with a device that takes a minute to answer, before one that answers at once: adb goes on listing a
// phone as a device for a while after it left the Wi-Fi.
func silentFirst() []adbtest.Rule {
	return []adbtest.Rule{
		{Match: `^devices$`, Out: "List of devices attached\n192.0.2.7:5555\tdevice\nemulator-5554\tdevice\n\n"},
		{Match: `^-s 192\.0\.2\.7:5555 `, Wait: 60000},
		{Match: `^-s emulator-5554 shell echo`, Out: adbtest.DescribeOut},
	}
}

// TestSilentDeviceHoldsUpNone lists the devices that answer, and says of the other that it does not.
func TestSilentDeviceHoldsUpNone(t *testing.T) {
	c, _ := client(t, silentFirst()...)
	adb.SetAnswerWithin(t, time.Second)
	start := time.Now()
	got, err := c.Devices(context.Background(), nil)
	if err != nil || len(got) != 2 {
		t.Fatalf("devices %+v: %v", got, err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
	if got[0].Serial != "192.0.2.7:5555" || got[0].State != core.NotAnswering || got[1].State != "device" || got[1].Model != "Example Phone" {
		t.Errorf("devices %+v", got)
	}
}

// TestDevicesAsTheyAnswer gives adb's list at once, then each device's details when they come, so that a screen shows
// what is connected before the slowest has answered.
func TestDevicesAsTheyAnswer(t *testing.T) {
	c, _ := client(t, silentFirst()...)
	adb.SetAnswerWithin(t, time.Second)
	var seen []string
	got, err := c.Devices(context.Background(), func(devices []core.Device) {
		var states []string
		for i, d := range devices {
			states = append(states, d.State)
			// A list of the caller's own: what it does with it changes nothing here.
			devices[i] = core.Device{}
		}
		seen = append(seen, strings.Join(states, ", "))
	})
	if err != nil || len(got) != 2 || got[1].Model != "Example Phone" {
		t.Fatalf("devices %+v: %v", got, err)
	}
	want := "asking, asking | asking, device | not answering, device"
	if s := strings.Join(seen, " | "); s != want {
		t.Errorf("seen %s\nwant %s", s, want)
	}
}

// TestDeviceAsksNoOther reads one device by its serial without a word to the others.
func TestDeviceAsksNoOther(t *testing.T) {
	c, f := client(t, silentFirst()...)
	d, ok, err := c.Device(context.Background(), "emulator-5554")
	if err != nil || !ok || d.State != "device" || d.Model != "Example Phone" {
		t.Errorf("device %+v %v: %v", d, ok, err)
	}
	if f.Called(`-s 192\.0\.2\.7:5555`) {
		t.Errorf("the other device was asked: %q", f.Calls())
	}
	// One adb does not list is no error of adb's.
	if _, ok, err := c.Device(context.Background(), "emulator-5556"); ok || err != nil {
		t.Errorf("a device that is not there: %v %v", ok, err)
	}
}

// TestStoppedWhileAsking ends as stopped, with no states made up for the devices that had not answered.
func TestStoppedWhileAsking(t *testing.T) {
	c, _ := client(t, silentFirst()...)
	ctx, stop := context.WithCancel(context.Background())
	start := time.Now()
	devices, err := c.Devices(ctx, func(devices []core.Device) {
		// Once the healthy one is in, the person has waited long enough.
		if devices[1].State == "device" {
			stop()
		}
		if devices[0].State != core.Asking {
			t.Errorf("a state was made up: %+v", devices)
		}
	})
	if !errors.Is(err, context.Canceled) || devices != nil {
		t.Errorf("devices %+v: %v", devices, err)
	}
	// Not after the silent one's time is up.
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("took %v", took)
	}
}
