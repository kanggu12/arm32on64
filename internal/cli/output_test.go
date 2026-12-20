package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// TestDevicesJSONListsNoABIsAsEmpty prints "abis": [] for a device that told adb nothing,
// never null: a program loops over it either way.
func TestDevicesJSONListsNoABIsAsEmpty(t *testing.T) {
	svc := devicesOnly{fake.New(), []core.Device{{Serial: "0B3F2C7A19DE", State: "unauthorized"}}}
	code, out, _ := runWith(t, svc, "devices", "--json")
	if code != 0 || !strings.Contains(out, `"abis": []`) || strings.Contains(out, "null") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

// TestIconReplacesOnlyAPicture writes the icon over an earlier PNG, and says so, but
// refuses to write over any other file.
func TestIconReplacesOnlyAPicture(t *testing.T) {
	dir := t.TempDir()
	icon := filepath.Join(dir, "icon.png")
	if code, _, errOut := run(t, "inspect", "marble-run.apk", "--icon", icon); code != 0 || strings.Contains(errOut, "replaced") {
		t.Fatalf("first: exit %d, said %q", code, errOut)
	}
	if code, _, errOut := run(t, "inspect", "marble-run.apk", "--icon", icon); code != 0 || !strings.Contains(errOut, "replaced "+icon) {
		t.Fatalf("again: exit %d, said %q", code, errOut)
	}
	notes := filepath.Join(dir, "notes.png")
	if err := os.WriteFile(notes, []byte("notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := run(t, "inspect", "marble-run.apk", "--icon", notes)
	if code != 1 || !strings.Contains(errOut, notes+" exists and is not a PNG: remove it or choose another name") {
		t.Fatalf("exit %d, said %q", code, errOut)
	}
	if data, _ := os.ReadFile(notes); string(data) != "notes\n" {
		t.Fatal("the file was changed")
	}
}

// replacedService is the made-up service whose output replaced an earlier packed file.
type replacedService struct{ *fake.Service }

func (s replacedService) Pack(ctx context.Context, o core.PackOptions, p func(core.Step)) (core.PackResult, error) {
	res, err := s.Service.Pack(ctx, o, p)
	res.Replaced = true
	return res, err
}

// TestPackSaysItReplaced says that the packed file replaced the one packed before.
func TestPackSaysItReplaced(t *testing.T) {
	code, out, _ := runWith(t, replacedService{fake.New()}, "pack", "marble-run.apk")
	if code != 0 || !strings.Contains(out, "replaced the packed app that was there") {
		t.Fatalf("exit %d, printed %q", code, out)
	}
}

// TestSizeWords holds the words for a byte count: a single byte alone, as the file count beside it says "1 file", and the
// units from a kilobyte on.
func TestSizeWords(t *testing.T) {
	for n, want := range map[int64]string{0: "0 bytes", 1: "1 byte", 2: "2 bytes", 1023: "1023 bytes", 1024: "1 KB", 3 << 20: "3.0 MB", 5 << 30: "5.0 GB"} {
		if got := size(n); got != want {
			t.Errorf("size(%d) = %q, want %q", n, got, want)
		}
	}
}
