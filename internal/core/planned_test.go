package core

import "testing"

// TestPlanned says each change packing makes as one to come.
func TestPlanned(t *testing.T) {
	for change, want := range map[string]string{
		"added the runtime 0.1.0 for arm64-v8a, to run 2 libraries of 32-bit code": "adds the runtime 0.1.0 for arm64-v8a, to run 2 libraries of 32-bit code",
		"minimum SDK 15 raised to 24 (older phones run the original app)":          "raises the minimum SDK from 15 to 24 (older phones run the original app)",
		"target SDK 22 raised to 24, so that new Android installs it":              "raises the target SDK from 22 to 24, so that new Android installs it",
		"marked the app as having code, as the runtime adds some":                  "marks the app as having code, as the runtime adds some",
		"left the 32-bit library folders out (a test build for x86_64)":            "leaves the 32-bit library folders out (a test build for x86_64)",
		"signed with this computer's key, made on the first pack":                  "signs it with this computer's key, made on the first pack",
		"something new": "something new",
	} {
		if got := Planned([]string{change})[0]; got != want {
			t.Errorf("%q to come is %q, want %q", change, got, want)
		}
	}
}
