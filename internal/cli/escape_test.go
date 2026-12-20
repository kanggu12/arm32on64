package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// escaping is the made-up service with what comes from outside written by someone hostile: the app file is the one with
// escape sequences in its label, version name and package, and so are the device's apps and its errors.
type escaping struct{ *fake.Service }

// Inspect reads the real file.
func (escaping) Inspect(ctx context.Context, path string) (core.ApkInfo, error) {
	if strings.HasSuffix(path, "missing.apk") {
		return core.ApkInfo{}, errors.New("missing.apk has lib/\x1b]0;title\a\x1b[2Kx.so twice")
	}
	return apk.Inspect(path)
}

// List lists an app whose name and version are as hostile.
func (escaping) List(ctx context.Context, serial string) ([]core.InstalledApp, error) {
	return []core.InstalledApp{{Package: "org.example.app", Label: "\x1b]52;c;Y3VybA==\aGame‮", VersionName: "1.0\x1b[31m",
		Settings: core.Settings{}, Sources: map[string]string{}}}, nil
}

// noSequence fails when text has anything a terminal acts on.
func noSequence(t *testing.T, what, text string) {
	t.Helper()
	for _, r := range text {
		if r < 0x20 && r != '\n' && r != '\t' || r >= 0x7f && r <= 0x9f || r >= 0x202a && r <= 0x202e {
			t.Errorf("%s has %q: %q", what, r, text)
			return
		}
	}
}

// TestNamesFromOutsideAreShown prints an app's label, version and package, an app on a device and an error that quotes a
// name without a sequence a terminal acts on, and JSON with the same values exactly.
func TestNamesFromOutsideAreShown(t *testing.T) {
	s := escaping{fake.New()}
	code, out, errOut := runWith(t, s, "inspect", "../apk/testdata/label-escape.apk")
	if code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	noSequence(t, "inspect", out+errOut)
	if !strings.Contains(out, "Trusted Game") || !strings.Contains(out, "RED") {
		t.Errorf("the words were lost: %q", out)
	}
	code, out, _ = runWith(t, s, "inspect", "--json", "../apk/testdata/label-escape.apk")
	noSequence(t, "inspect --json", out)
	var info core.ApkInfo
	if err := json.Unmarshal([]byte(out), &info); code != 0 || err != nil || !strings.Contains(info.Label, "\x1b]52;c;") {
		t.Errorf("%d %v: the label is %q", code, err, info.Label)
	}
	code, out, errOut = runWith(t, s, "list", "-s", "R5CX10ABCDE")
	noSequence(t, "list", out+errOut)
	if code != 0 || !strings.Contains(out, "Game") {
		t.Errorf("%d: %q %q", code, out, errOut)
	}
	code, _, errOut = runWith(t, s, "inspect", "missing.apk")
	noSequence(t, "the error", errOut)
	if code != 1 || !strings.Contains(errOut, "missing.apk has lib/") || strings.Count(errOut, "\n") != 1 {
		t.Errorf("%d: %q", code, errOut)
	}
}
