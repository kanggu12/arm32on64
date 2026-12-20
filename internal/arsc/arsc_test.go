package arsc

import (
	"bytes"
	"math/rand/v2"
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
	doc, err := axml.Parse(manifest)
	if err != nil {
		t.Fatal(err)
	}
	info, err := doc.Info()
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

// TestDamagedAnywhere reads the sample table with bytes changed: any error will do, and no
// crash. A damaged table costs an app its name and icon, nothing more.
func TestDamagedAnywhere(t *testing.T) {
	whole, err := os.ReadFile("../axml/testdata/sample-resources.arsc")
	if err != nil {
		t.Fatal(err)
	}
	// The same changes every time, so a failure can be looked at.
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		data := bytes.Clone(whole)
		for range 1 + rnd.IntN(4) {
			// Edges are where lengths go wrong.
			data[rnd.IntN(len(data))] = []byte{0, 1, 0x7f, 0x80, 0xff, byte(rnd.Uint32())}[rnd.IntN(6)]
		}
		table, err := Parse(data[:len(data)-rnd.IntN(2)*rnd.IntN(len(data))])
		if err != nil {
			continue
		}
		for _, id := range table.ids() {
			table.String(id)
			table.Files(id)
		}
	}
}

// ids lists the resources of the table's types, up to a few thousand of each.
func (t *Table) ids() []uint32 {
	var out []uint32
	for key, configs := range t.types {
		for _, k := range configs {
			for i := range min(k.count, 4096) {
				out = append(out, key<<16|uint32(i))
			}
		}
	}
	return out
}
