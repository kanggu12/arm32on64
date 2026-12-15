package apk

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// TestBaseAloneIsNoAppToRun gives the base of an app in several APKs a verdict of its own when it has no native code:
// it is no app without native code, as that code may be in one of the others.
func TestBaseAloneIsNoAppToRun(t *testing.T) {
	d, err := axml.Parse(readTestdata(t, "../axml/testdata/sample-manifest.bin"))
	if err != nil {
		t.Fatal(err)
	}
	// The mark bundletool leaves in an app's base.
	mark := d.NewElement("meta-data")
	d.SetString(mark, axml.AttrName, "com.android.vending.splits.required")
	d.SetBool(mark, axml.AttrValue, true)
	if err := d.AddChild(d.First("application"), mark); err != nil {
		t.Fatal(err)
	}
	manifest, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "base.apk")
	writeZip(t, p, []entry{{"AndroidManifest.xml", manifest, zipx.Deflate}})
	in, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if v, why := in.Info().Verdict(); v != core.CannotPack || !strings.Contains(why, "several APKs") {
		t.Errorf("%s: %s", v, why)
	}
}

// TestOnePartOfAnApp refuses one APK of an app that comes as several, with what to give
// instead, and reads the same APK in a bundle.
func TestOnePartOfAnApp(t *testing.T) {
	// The sample app's base, marked as bundletool marks one that needs its splits.
	d, err := axml.Parse(readTestdata(t, "../axml/testdata/sample-manifest.bin"))
	if err != nil {
		t.Fatal(err)
	}
	d.SetBool(d.First("manifest"), axml.AttrIsSplitRequired, true)
	manifest, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	base := []entry{{"AndroidManifest.xml", manifest, zipx.Deflate}, {"classes.dex", []byte("dex\n035\x00"), zipx.Deflate}}
	for name, entries := range map[string][]entry{
		"base.apk": base,
		"config.armeabi_v7a.apk": {
			{"AndroidManifest.xml", readTestdata(t, "testdata/split-manifest.bin"), zipx.Deflate},
			{"lib/armeabi-v7a/libgame.so", []byte("\x7fELF"), zipx.Store},
		},
	} {
		p := filepath.Join(dir, name)
		writeZip(t, p, entries)
		if _, err := Open(p); err == nil || !strings.Contains(err.Error(), name+" is one part of an app") {
			t.Errorf("%s: %v", name, err)
		}
		// Reading back what packing made is for one part at a time.
		in, err := OpenPart(p)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		in.Close()
	}
	if _, err := openBundleOf(t, "sample.xapk", []entry{
		{"base.apk", zipBytes(t, dir, base), zipx.Store}, {"config.armeabi_v7a.apk", splitAPK(t, dir), zipx.Store},
	}); err != nil {
		t.Errorf("in a bundle: %v", err)
	}
}
