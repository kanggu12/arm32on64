package pack

import (
	"context"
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
