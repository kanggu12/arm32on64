package pack

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/axml"
)

// TestNativeStarts finds the activities that start in native code.
func TestNativeStarts(t *testing.T) {
	d := sampleManifest(t)
	app := d.First("application")
	// NativeActivity with its library named, and with a function of its own.
	a := d.NewElement("activity")
	d.SetString(a, axml.AttrName, "android.app.NativeActivity")
	if err := d.AddChild(app, a); err != nil {
		t.Fatal(err)
	}
	m := d.NewElement("meta-data")
	d.SetString(m, axml.AttrName, "android.app.lib_name")
	d.SetString(m, axml.AttrValue, "render")
	f := d.NewElement("meta-data")
	d.SetString(f, axml.AttrName, "android.app.func_name")
	d.SetString(f, axml.AttrValue, "Start")
	for _, c := range []*axml.Node{f, m} {
		if err := d.AddChild(a, c); err != nil {
			t.Fatal(err)
		}
	}
	// NativeActivity without meta-data: libmain.so.
	b := d.NewElement("activity")
	d.SetString(b, axml.AttrName, "android.app.NativeActivity")
	if err := d.AddChild(app, b); err != nil {
		t.Fatal(err)
	}
	got := nativeStarts(d)
	want := []nativeStart{{"libmain.so", "ANativeActivity_onCreate"}, {"librender.so", "Start"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("native starts %v", got)
	}
	// A proxy that is not ELF cannot be asked.
	if err := checkNativeStarts(d, "Sample", []string{"libmain.so"}, []byte("proxy"), "1"); err != nil {
		t.Fatal(err)
	}
	// A real ELF library without the function: refused, but only for a 32-bit library.
	lib := elfWithout(t)
	if err := checkNativeStarts(d, "Sample", []string{"libmain.so"}, lib, "1"); err == nil ||
		!strings.Contains(err.Error(), "ANativeActivity_onCreate in libmain.so") {
		t.Fatalf("missing start function: %v", err)
	}
	if err := checkNativeStarts(d, "Sample", []string{"libother.so"}, lib, "1"); err != nil {
		t.Fatal(err)
	}
	// A function of the app's own naming is refused as such.
	if err := checkNativeStarts(d, "Sample", []string{"librender.so"}, lib, "1"); err == nil ||
		!strings.Contains(err.Error(), "function of its own (Start in librender.so") {
		t.Fatalf("own start function: %v", err)
	}
}

// elfWithout returns an ELF file of this system that has no ANativeActivity_onCreate: the
// test's own binary.
func elfWithout(t *testing.T) []byte {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil || len(data) < 4 || string(data[1:4]) != "ELF" {
		t.Skip("the test binary is not ELF here")
	}
	return data
}

// sampleManifest is the axml package's sample manifest.
func sampleManifest(t *testing.T) *axml.Document {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "axml", "testdata", "sample-manifest.bin"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := axml.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
