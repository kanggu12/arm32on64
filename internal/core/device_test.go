package core

import (
	"strings"
	"testing"
)

// TestPackABIFor packs for the device's first 64-bit ABI, and for nothing on a 32-bit one.
func TestPackABIFor(t *testing.T) {
	for _, c := range []struct {
		abis []string
		want string
	}{
		{[]string{"arm64-v8a"}, "arm64-v8a"},                                         // a 64-bit-only phone
		{[]string{"arm64-v8a", "armeabi-v7a", "armeabi"}, "arm64-v8a"},               // a phone that runs 32-bit code too
		{[]string{"x86_64", "x86", "arm64-v8a", "armeabi-v7a", "armeabi"}, "x86_64"}, // an x86_64 emulator: a test build
		{[]string{"armeabi-v7a", "armeabi"}, ""},                                     // a 32-bit phone
		{nil, ""},                                                                    // a device adb could not describe
	} {
		if got := PackABIFor(c.abis); got != c.want {
			t.Errorf("%v: %q, want %q", c.abis, got, c.want)
		}
	}
}

// TestNotReady says what each state needs, in one sentence that names the device, and
// tells a device on Wi-Fi to connect again rather than to be plugged in.
func TestNotReady(t *testing.T) {
	for _, tc := range []struct {
		d    Device
		want string
	}{
		{Device{Serial: "R5CX10ABCDE", State: "device"}, ""},
		{Device{Serial: "R5CX10ABCDE", State: "unauthorized"}, "confirm the prompt on its screen"},
		{Device{Serial: "R5CX10ABCDE", State: "offline"}, "unplug it and plug it in again"},
		{Device{Serial: "192.0.2.7:5555", State: "offline"}, "run `adb connect 192.0.2.7:5555` again"},
		{Device{Serial: "adb-R5CX10ABCDE-a1B2c3._adb-tls-connect._tcp", State: "offline"}, "pair it again"},
		{Device{Serial: "R5CX10ABCDE", State: "no permissions"}, "add a udev rule"},
		{Device{Serial: "R5CX10ABCDE", State: "recovery"}, "start Android on it normally"},
		{Device{Serial: "R5CX10ABCDE", State: "connecting"}, "wait a moment"},
		{Device{Serial: "R5CX10ABCDE", State: Asking}, "wait a moment"},
		{Device{Serial: "R5CX10ABCDE", State: NotAnswering}, "unplug it and plug it in again"},
		{Device{Serial: "192.0.2.7:5555", State: NotAnswering}, "run `adb connect 192.0.2.7:5555` again"},
		{Device{Serial: "emulator-5554", State: NotAnswering}, "start the emulator again"},
		{Device{Serial: "R5CX10ABCDE", State: "host"}, "reconnect it"},
	} {
		got := NotReady(tc.d)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) || tc.want != "" && !strings.Contains(got, tc.d.Serial) {
			t.Errorf("%s %s: %q", tc.d.Serial, tc.d.State, got)
		}
	}
}
