package pack

import (
	"context"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/axml"
)

// TestProviderIsForTheShellAlone reads the packed app's manifest: whoever asks the provider for the app's reports and
// settings, or writes its expansion files, must hold a permission that adb's shell has and no app can get. The words are
// written out here, as Android takes them, not taken from the code that is checked.
func TestProviderIsForTheShellAlone(t *testing.T) {
	res, err := Pack(context.Background(), options(t, sampleAPK(t, t.TempDir())))
	if err != nil {
		t.Fatal(err)
	}
	d, err := axml.Parse(content(t, entries(t, res.Output)["AndroidManifest.xml"]))
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, p := range d.Elements("provider") {
		if name, _ := d.String(p, axml.AttrName); name != "arm32on64.Bootstrap" {
			continue
		}
		found++
		if permission, _ := d.String(p, axml.AttrPermission); permission != "android.permission.DUMP" {
			t.Errorf("the provider asks for the permission %q, want android.permission.DUMP", permission)
		}
		// Exported, or the shell could not ask it at all.
		if exported, ok := d.Int(p, axml.AttrExported); !ok || exported == 0 {
			t.Errorf("the provider is not there for the shell: exported is %d, %v", exported, ok)
		}
	}
	if found != 1 {
		t.Errorf("%d providers of arm32on64's", found)
	}
}

// TestOwnerTakesAnyCaller reads the packed app's manifest for the provider of whoever holds the key: any app may call it,
// as no app can hold the shell's permission, and it is let in only once it has signed a question with the key, which the
// provider checks itself. Its name is the package's with .arm32on64.owner after it, which the app on the phone asks for.
func TestOwnerTakesAnyCaller(t *testing.T) {
	res, err := Pack(context.Background(), options(t, sampleAPK(t, t.TempDir())))
	if err != nil {
		t.Fatal(err)
	}
	d, err := axml.Parse(content(t, entries(t, res.Output)["AndroidManifest.xml"]))
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, p := range d.Elements("provider") {
		if name, _ := d.String(p, axml.AttrName); name != "arm32on64.Owner" {
			continue
		}
		found++
		if permission, ok := d.String(p, axml.AttrPermission); ok {
			t.Errorf("the owner's provider asks for the permission %q", permission)
		}
		if exported, ok := d.Int(p, axml.AttrExported); !ok || exported == 0 {
			t.Errorf("the owner's provider is not there for other apps: exported is %d, %v", exported, ok)
		}
		if authority, _ := d.String(p, axml.AttrAuthorities); authority != "org.example.sample.arm32on64.owner" {
			t.Errorf("the owner's provider is named %q", authority)
		}
	}
	if found != 1 {
		t.Errorf("%d providers for the owner", found)
	}
}

// TestPanelOverTheApp reads the packed app's manifest for the settings screen: an activity of the bootstrap's that the
// shell may start as it asks the provider, and the app itself from its shortcut; that lies over the app's screens and
// lets them show (a translucent theme), takes their orientation, takes turns and changes of size itself, and is never
// kept or listed by itself. The values are written out here, as Android numbers them.
func TestPanelOverTheApp(t *testing.T) {
	res, err := Pack(context.Background(), options(t, sampleAPK(t, t.TempDir())))
	if err != nil {
		t.Fatal(err)
	}
	d, err := axml.Parse(content(t, entries(t, res.Output)["AndroidManifest.xml"]))
	if err != nil {
		t.Fatal(err)
	}
	var panels, others int
	for _, a := range d.Elements("activity") {
		if name, _ := d.String(a, axml.AttrName); name != "arm32on64.Panel" {
			others++
			continue
		}
		panels++
		if permission, _ := d.String(a, axml.AttrPermission); permission != "android.permission.DUMP" {
			t.Errorf("the screen asks for the permission %q, want android.permission.DUMP", permission)
		}
		// Theme.Translucent.NoTitleBar.
		if theme, ok := d.Ref(a, axml.AttrTheme); !ok || theme != 0x01030010 {
			t.Errorf("the screen's theme is %#x, %v", theme, ok)
		}
		for _, want := range []struct {
			what string
			id   uint32
			v    int64
		}{
			{"exported", axml.AttrExported, -1},
			{"screenOrientation behind", axml.AttrOrientation, 3},
			{"noHistory", axml.AttrNoHistory, -1},
			{"excludeFromRecents", axml.AttrExcludeRecents, -1},
			{"hardwareAccelerated", axml.AttrHardwareAccel, -1},
		} {
			if v, ok := d.Int(a, want.id); !ok || v != want.v {
				t.Errorf("%s is %d, %v", want.what, v, ok)
			}
		}
		// orientation, screenSize, smallestScreenSize, screenLayout, uiMode, locale, density: none starts it again.
		changes, _ := d.Int(a, axml.AttrConfigChanges)
		for _, bit := range []int64{0x80, 0x400, 0x800, 0x100, 0x200, 0x4, 0x1000} {
			if changes&bit == 0 {
				t.Errorf("configChanges %#x lacks %#x", changes, bit)
			}
		}
		// No intent filter: nothing but an explicit intent finds it.
		if len(d.Children(a, "intent-filter")) != 0 {
			t.Error("the screen has an intent filter")
		}
	}
	if panels != 1 {
		t.Errorf("%d settings screens", panels)
	}
	if others == 0 {
		t.Error("the app's own activities went missing")
	}
	// No permission of the app's for it: the manifest asks for the ones it asked for before.
	for _, p := range d.Elements("uses-permission") {
		if name, _ := d.String(p, axml.AttrName); strings.Contains(name, "SHORTCUT") {
			t.Errorf("the packed app asks for %s", name)
		}
	}
}

// TestPanelOnceAfterARepack packs a packed app again, as refresh does: the settings screen is there once, as the
// provider is.
func TestPanelOnceAfterARepack(t *testing.T) {
	first, err := Pack(context.Background(), options(t, sampleAPK(t, t.TempDir())))
	if err != nil {
		t.Fatal(err)
	}
	o := options(t, first.Output)
	o.Output = t.TempDir() + "/again.apk"
	again, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	d, err := axml.Parse(content(t, entries(t, again.Output)["AndroidManifest.xml"]))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range d.Elements("activity") {
		if name, _ := d.String(a, axml.AttrName); name == "arm32on64.Panel" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d settings screens after packing twice", n)
	}
}
