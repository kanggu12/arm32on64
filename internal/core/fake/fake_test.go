package fake

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
)

// TestInstallAddsAndSetChanges walks the fake through what the interface does most:
// list, install a new app, change a setting, report.
func TestInstallAddsAndSetChanges(t *testing.T) {
	ctx := context.Background()
	s := New()
	// As adb lists them first, then with what each answers.
	var listed [][]core.Device
	devices, err := s.Devices(ctx, func(d []core.Device) { listed = append(listed, d) })
	if err != nil || len(devices) != 3 || devices[0].Supports32 || devices[2].State != "unauthorized" {
		t.Fatalf("devices: %v %+v", err, devices)
	}
	if len(listed) != 3 || listed[0][0].State != core.Asking || listed[0][0].Model != "" || !reflect.DeepEqual(listed[2], devices) {
		t.Fatalf("on the way: %+v", listed)
	}
	serial := devices[0].Serial
	before, _ := s.List(ctx, serial)
	// Every step must report, so a progress bar has something to show.
	var seen int
	res, err := s.Install(ctx, serial, core.PackOptions{Input: "/apps/space-trader.apk"}, func(core.Step) { seen++ })
	if err != nil || res.Updated || seen == 0 {
		t.Fatalf("install: %v updated=%v steps=%d", err, res.Updated, seen)
	}
	after, _ := s.List(ctx, serial)
	if len(after) != len(before)+1 {
		t.Fatalf("list after install: %d apps, want %d", len(after), len(before)+1)
	}
	// Installing the same file again is an update.
	res, err = s.Install(ctx, serial, core.PackOptions{Input: "/apps/space-trader.apk"}, nil)
	if err != nil || !res.Updated {
		t.Fatalf("second install: %v updated=%v", err, res.Updated)
	}
	if _, err := s.Set(ctx, serial, res.Pack.Info.Package, core.Settings{core.KeyHUD: "on"}); err != nil {
		t.Fatal(err)
	}
	apps, _ := s.List(ctx, serial)
	found := false
	for _, a := range apps {
		if a.Package == res.Pack.Info.Package && a.Settings[core.KeyHUD] == "on" {
			found = true
		}
	}
	if !found {
		t.Fatal("the setting did not stick")
	}
	// The report is a real file in the folder asked for.
	path, err := s.Report(ctx, serial, res.Pack.Info.Package, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

// TestFailIsReturned checks that a planned failure comes back as the method's error.
func TestFailIsReturned(t *testing.T) {
	s := New()
	s.Fail["Devices"] = "adb is not installed: install Android platform-tools"
	if _, err := s.Devices(context.Background(), nil); err == nil {
		t.Fatal("want the planned error")
	}
}

// TestInspectBundle checks the bundle and 64-bit cases the interface shows differently.
func TestInspectBundle(t *testing.T) {
	s := New()
	info, err := s.Inspect(context.Background(), "/apps/big-world.xapk")
	if err != nil || len(info.Splits) != 3 || len(info.OBBs) != 1 {
		t.Fatalf("%v %+v", err, info)
	}
	info, _ = s.Inspect(context.Background(), "/apps/racer64.apk")
	if !info.Has64 {
		t.Fatal("a name with 64 stands for an app with 64-bit code")
	}
}

// TestStartAndKey checks the extras: start a packed app, and export and import the key.
func TestStartAndKey(t *testing.T) {
	ctx := context.Background()
	s := New()
	if err := s.Start(ctx, "R5CX10ABCDE", "org.example.marblerun"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx, "R5CX10ABCDE", "org.example.missing"); err == nil {
		t.Fatal("started an app that is not there")
	}
	before, err := s.KeyInfo(ctx)
	if err != nil || !before.Exists || len(before.Fingerprint) != 64 {
		t.Fatalf("%v %+v", err, before)
	}
	path := t.TempDir() + "/key.export"
	if err := s.ExportKey(ctx, path, "short"); err == nil {
		t.Fatal("a short password was taken")
	}
	if err := s.ExportKey(ctx, path, "long enough"); err != nil {
		t.Fatal(err)
	}
	if err := s.ExportKey(ctx, path, "long enough"); err == nil {
		t.Fatal("an export went over a file")
	}
	if _, err := s.ImportKey(ctx, path, "long enough"); err != nil {
		t.Fatal(err)
	}
	after, _ := s.KeyInfo(ctx)
	if after.Fingerprint == before.Fingerprint || len(after.Fingerprint) != 64 {
		t.Fatalf("the key did not change: %+v", after)
	}
}
