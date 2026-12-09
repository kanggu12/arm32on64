package core

import "testing"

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
