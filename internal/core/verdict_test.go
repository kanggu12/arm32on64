package core

import (
	"strings"
	"testing"
)

// TestVerdict says of each kind of app whether it runs as it is, needs packing, or cannot be packed, and gives every
// part of arm32on64 one sentence for it.
func TestVerdict(t *testing.T) {
	for _, c := range []struct {
		info ApkInfo
		want Verdict
		says string
	}{
		{ApkInfo{ABIs: []string{"armeabi-v7a"}}, NeedsPacking, "only has 32-bit ARM code"},
		{ApkInfo{ABIs: []string{"armeabi"}}, NeedsPacking, "only has 32-bit ARM code"},
		// Code for an emulator's CPU beside the 32-bit ARM code helps no phone.
		{ApkInfo{ABIs: []string{"armeabi-v7a", "x86", "x86_64"}}, NeedsPacking, "only has 32-bit ARM code"},
		{ApkInfo{ABIs: []string{"arm64-v8a"}, Has64: true}, RunsAsIs, "has 64-bit code"},
		{ApkInfo{ABIs: []string{"arm64-v8a", "armeabi-v7a"}, Has64: true}, RunsAsIs, "has 64-bit code"},
		{ApkInfo{}, RunsAsIs, "has no native code"},
		// A packed app has 64-bit code too, and that is not why it needs nothing.
		{ApkInfo{ABIs: []string{"arm64-v8a", "armeabi-v7a"}, Has64: true, Packed: true, PackedBy: "0.2.0"}, PackedBefore, "packed already by arm32on64 0.2.0: it installs as it is"},
		{ApkInfo{ABIs: []string{"x86"}}, CannotPack, "no ARM code (only x86)"},
		{ApkInfo{ABIs: []string{"x86", "x86_64"}}, CannotPack, "no ARM code (only x86, x86_64)"},
		// The base of an app in several APKs, without the others: its code may be in one of them.
		{ApkInfo{Partial: true}, CannotPack, "several APKs"},
	} {
		v, says := c.info.Verdict()
		if v != c.want || !strings.Contains(says, c.says) {
			t.Errorf("%+v: %s, %q", c.info, v, says)
		}
	}
}
