package axml

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/sdktest"
)

// sample is a manifest compiled by aapt2 from testdata/src/AndroidManifest.xml.
func sample(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/sample-manifest.bin")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// readInfo reads what a manifest in its binary form says.
func readInfo(data []byte) (Info, error) {
	d, err := Parse(data)
	if err != nil {
		return Info{}, err
	}
	return d.Info()
}

// TestInfo reads what the sample manifest says.
func TestInfo(t *testing.T) {
	info, err := readInfo(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	if info.Package != "org.example.sample" || info.VersionCode != 7 || info.VersionName != "1.2.3" {
		t.Fatalf("identity: %+v", info)
	}
	if info.MinSDK != 9 || info.TargetSDK != 19 || !info.TargetSet {
		t.Fatalf("sdk: %+v", info)
	}
	if info.LabelRef == 0 || info.IconRef == 0 || info.Label != "" {
		t.Fatalf("label and icon are references: %+v", info)
	}
	want := []string{"android.permission.READ_PHONE_STATE", "android.permission.WRITE_EXTERNAL_STORAGE"}
	if !reflect.DeepEqual(info.Permissions, want) {
		t.Fatalf("permissions: %v", info.Permissions)
	}
	if info.MetaData["org.example.flavour"] != "plain" {
		t.Fatalf("meta-data: %v", info.MetaData)
	}
}

// TestRoundTrip checks that writing a parsed document and reading it again changes
// nothing, in UTF-16 (as aapt2 writes manifests) and in UTF-8.
func TestRoundTrip(t *testing.T) {
	for _, utf8 := range []bool{false, true} {
		d, err := Parse(sample(t))
		if err != nil {
			t.Fatal(err)
		}
		d.utf8 = utf8
		out, err := d.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		again, err := Parse(out)
		if err != nil {
			t.Fatalf("utf8=%v: %v", utf8, err)
		}
		if !reflect.DeepEqual(d.Strings, again.Strings) || !reflect.DeepEqual(d.ResIDs, again.ResIDs) {
			t.Fatalf("utf8=%v: pool or map changed", utf8)
		}
		// Writing the reread document gives the same bytes: nothing drifts.
		twice, _ := again.Bytes()
		if !bytes.Equal(out, twice) {
			t.Fatalf("utf8=%v: second write differs", utf8)
		}
	}
}

// edited applies every edit the packer makes and returns the bytes.
func edited(t *testing.T) []byte {
	t.Helper()
	d, err := Parse(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	app := d.First("application")
	d.SetBool(app, AttrMultiArch, true)
	d.SetBool(app, AttrUse32bitAbi, true)
	d.SetBool(app, AttrExtractNativeLibs, true)
	if err := d.SetTargetSDK(24); err != nil {
		t.Fatal(err)
	}
	if err := d.AddProvider("org.example.Boot", "org.example.sample.boot", "android.permission.DUMP", 1000000); err != nil {
		t.Fatal(err)
	}
	if err := d.AddMetaData("org.example.marker", "0.1.0"); err != nil {
		t.Fatal(err)
	}
	// The same meta-data again changes the value in place.
	if err := d.AddMetaData("org.example.marker", "0.1.1"); err != nil {
		t.Fatal(err)
	}
	out, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestEdits checks the packer's edits as this package reads them back.
func TestEdits(t *testing.T) {
	out := edited(t)
	d, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	info, err := d.Info()
	if err != nil {
		t.Fatal(err)
	}
	if info.TargetSDK != 24 || info.MinSDK != 9 || info.MetaData["org.example.marker"] != "0.1.1" {
		t.Fatalf("after edits: %+v", info)
	}
	app := d.First("application")
	if v, ok := d.Int(app, AttrExtractNativeLibs); !ok || v == 0 {
		t.Fatal("extractNativeLibs not set")
	}
	// Attributes with IDs stay in ID order, those without come last.
	last := uint32(0)
	seenPlain := false
	for _, a := range app.Attrs {
		id := d.AttrID(a)
		if id == 0 {
			seenPlain = true
			continue
		}
		if seenPlain || id < last {
			t.Fatalf("attributes out of order at %08x", id)
		}
		last = id
	}
	provs := d.Children(app, "provider")
	if len(provs) != 1 {
		t.Fatalf("%d providers", len(provs))
	}
	if auth, _ := d.String(provs[0], AttrAuthorities); auth != "org.example.sample.boot" {
		t.Fatalf("authority %q", auth)
	}
	// The activity is still there, after the new children.
	if len(d.Children(app, "activity")) != 1 {
		t.Fatal("the activity went missing")
	}
}

// TestAddUsesSDK checks a manifest with no <uses-sdk> gets one with the target.
func TestAddUsesSDK(t *testing.T) {
	d, _ := Parse(sample(t))
	// Take <uses-sdk> out: its start and end chunks.
	var kept []*Node
	skip := 0
	for _, n := range d.Nodes {
		if n.Type == typeStartElement && d.Str(n.Name) == "uses-sdk" {
			skip = 1
			continue
		}
		if skip == 1 && n.Type == typeEndElement {
			skip = 0
			continue
		}
		kept = append(kept, n)
	}
	d.Nodes = kept
	if info, _ := d.Info(); info.TargetSet || info.TargetSDK != 1 {
		t.Fatalf("without uses-sdk: %+v", info)
	}
	if err := d.SetTargetSDK(24); err != nil {
		t.Fatal(err)
	}
	out, _ := d.Bytes()
	info, err := readInfo(out)
	if err != nil || info.TargetSDK != 24 {
		t.Fatalf("%v %+v", err, info)
	}
}

// TestAapt2Reads has Android's own tool read the edited manifest, when the build tools
// are installed.
func TestAapt2Reads(t *testing.T) {
	aapt2 := sdktest.Tool(t, "aapt2")
	dir := t.TempDir()
	apk := filepath.Join(dir, "edited.apk")
	f, _ := os.Create(apk)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("AndroidManifest.xml")
	w.Write(edited(t))
	table, _ := os.ReadFile("testdata/sample-resources.arsc")
	w, _ = zw.Create("resources.arsc")
	w.Write(table)
	zw.Close()
	f.Close()
	out, err := exec.Command(aapt2, "dump", "xmltree", "--file", "AndroidManifest.xml", apk).CombinedOutput()
	if err != nil {
		t.Fatalf("aapt2: %v\n%s", err, out)
	}
	text := string(out)
	for _, want := range []string{
		"android:multiArch(0x0101048e)=true",
		"android:use32bitAbi(0x01010515)=true",
		"android:extractNativeLibs(0x010104ea)=true",
		"android:targetSdkVersion(0x01010270)=24",
		`android:authorities(0x01010018)="org.example.sample.boot"`,
		`android:permission(0x01010006)="android.permission.DUMP"`,
		"android:exported(0x01010010)=true",
		`android:value(0x01010024)="0.1.1"`,
		"E: activity",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("aapt2 does not show %s:\n%s", want, text)
		}
	}
	// And the badging, which goes through the package parser's view.
	out, err = exec.Command(aapt2, "dump", "badging", apk).CombinedOutput()
	if err != nil {
		t.Fatalf("aapt2 badging: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "targetSdkVersion:'24'") {
		t.Fatalf("badging: %s", out)
	}
}
