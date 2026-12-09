package arsc

import (
	"os"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/axml"
)

// TestLabelAndIcon resolves the sample app's label and icon from its manifest's
// references, as inspect does.
func TestLabelAndIcon(t *testing.T) {
	manifest, err := os.ReadFile("../axml/testdata/sample-manifest.bin")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../axml/testdata/sample-resources.arsc")
	if err != nil {
		t.Fatal(err)
	}
	info, err := axml.ReadInfo(manifest)
	if err != nil {
		t.Fatal(err)
	}
	table, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	label, ok := table.String(info.LabelRef)
	if !ok || label != "Sample App" {
		t.Fatalf("label %q %v", label, ok)
	}
	files := table.Files(info.IconRef)
	if len(files) == 0 || !strings.HasSuffix(files[0].String, ".png") || !strings.HasPrefix(files[0].String, "res/") {
		t.Fatalf("icon files %+v", files)
	}
	// mdpi is 160 dpi.
	if files[0].Config.Density != 160 {
		t.Fatalf("icon density %d", files[0].Config.Density)
	}
}

// TestDamaged refuses tables that are not tables.
func TestDamaged(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("not a table at all"), {2, 0, 12, 0, 0xff, 0xff, 0, 0, 0, 0, 0, 0}} {
		if _, err := Parse(data); err == nil {
			t.Fatalf("%q parsed", data)
		}
	}
}
