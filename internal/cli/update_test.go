package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// withRelease is the made-up service with a newer release out.
func withRelease() *fake.Service {
	s := fake.New()
	s.Newest = core.Release{Version: "0.3.0", Running: "0.2.1", Newer: true, Page: "https://example.org/releases/tag/v0.3.0"}
	return s
}

// TestUpdateCommand says what is out, updates to it, and says when there is nothing to do.
func TestUpdateCommand(t *testing.T) {
	s := withRelease()
	for _, c := range []struct {
		args []string
		says []string
	}{
		{[]string{"update", "--check"}, []string{"arm32on64 0.3.0 is out, and this is 0.2.1: `arm32on64 update` installs it", s.Newest.Page}},
		{[]string{"update"}, []string{"updated arm32on64 from 0.2.1 to 0.3.0 in /home/user/.local/bin/arm32on64", s.Newest.Page}},
	} {
		code, out, errOut := runWith(t, s, c.args...)
		for _, w := range c.says {
			if code != 0 || !strings.Contains(out, w) {
				t.Errorf("%v: %d, %q without %q\n%s", c.args, code, out, w, errOut)
			}
		}
	}
	// As JSON, with nothing else on stdout.
	var did core.Updated
	if code, out, _ := runWith(t, s, "update", "--json"); code != 0 || json.Unmarshal([]byte(out), &did) != nil || did.To != "0.3.0" || did.From != "0.2.1" {
		t.Errorf("update --json: %d, %s", code, out)
	}
	// One built from the source is not what a release replaces.
	s.Newest.Running, s.Newest.Source = "0.2.1-dev", true
	if _, out, _ := runWith(t, s, "update", "--check"); !strings.Contains(out, "built from the source (0.2.1-dev)") || strings.Contains(out, "installs it") {
		t.Errorf("a build from the source: %q", out)
	}
	// The newest one runs already.
	s.Newest = core.Release{Version: "0.3.0", Running: "0.3.0"}
	if code, out, _ := runWith(t, s, "update"); code != 0 || out != "arm32on64 0.3.0 is the newest release\n" {
		t.Errorf("nothing to do: %d, %q", code, out)
	}
	if code, out, _ := runWith(t, s, "update", "--check"); code != 0 || !strings.Contains(out, "0.3.0 is the newest release") {
		t.Errorf("nothing to say: %d, %q", code, out)
	}
	s.Fail["UpdateTool"] = "could not reach GitHub: no such host"
	if code, _, errOut := runWith(t, s, "update"); code != 1 || !strings.Contains(errOut, s.Fail["UpdateTool"]) {
		t.Errorf("without a network: %d, %q", code, errOut)
	}
}

// TestNewReleaseIsTold tells a person at a terminal of a new release under what the command prints, and nobody else.
func TestNewReleaseIsTold(t *testing.T) {
	const told = "\narm32on64 0.3.0 is out, and this is 0.2.1: `arm32on64 update` installs it\n"
	s := withRelease()
	if _, _, errOut := runWith(t, s, "devices"); strings.Contains(errOut, "is out") {
		t.Errorf("told a pipe: %q", errOut)
	}
	old := tellsOfReleases
	tellsOfReleases = func(*cobra.Command, *globals) bool { return true }
	defer func() { tellsOfReleases = old }()
	if code, out, errOut := runWith(t, s, "devices"); code != 0 || !strings.HasSuffix(errOut, told) || strings.Contains(out, "is out") {
		t.Errorf("%d, %q and %q", code, out, errOut)
	}
	// A command that failed may need it more, and its own words come first.
	s.Fail["Devices"] = "adb is not installed"
	if code, _, errOut := runWith(t, s, "devices"); code != 1 || !strings.HasPrefix(errOut, "arm32on64: adb is not installed") || !strings.HasSuffix(errOut, told) {
		t.Errorf("%d, %q", code, errOut)
	}
	// Neither a look that failed nor no new release is news.
	s.Fail["LatestRelease"] = "could not reach GitHub: no such host"
	if _, _, errOut := runWith(t, s, "settings"); errOut != "" {
		t.Errorf("a look that failed: %q", errOut)
	}
	delete(s.Fail, "LatestRelease")
	s.Newest.Newer = false
	if _, _, errOut := runWith(t, s, "settings"); errOut != "" {
		t.Errorf("no new release: %q", errOut)
	}
}

// TestUpdateInTheImage says, in the container image, which image to pull, when asked, as the result of an update, and in
// the line that tells of a new release, and the image's name with --json.
func TestUpdateInTheImage(t *testing.T) {
	const pull = "arm32on64 0.3.0 is out, and this image is 0.2.1: `docker pull ghcr.io/kanggu12/arm32on64`, or `docker compose pull`, brings it"
	s := withRelease()
	s.Newest.Image = "ghcr.io/kanggu12/arm32on64"
	for _, args := range [][]string{{"update", "--check"}, {"update"}} {
		code, out, errOut := runWith(t, s, args...)
		if code != 0 || out != pull+"\n  pinned to it: ghcr.io/kanggu12/arm32on64:0.3.0\n  what is new: "+s.Newest.Page+"\n" ||
			strings.Contains(errOut, "Downloading") {
			t.Errorf("%v: %d, %q, %q", args, code, out, errOut)
		}
	}
	var did core.Updated
	if code, out, _ := runWith(t, s, "update", "--json"); code != 0 || json.Unmarshal([]byte(out), &did) != nil ||
		did.Image != "ghcr.io/kanggu12/arm32on64" || did.Newest != "0.3.0" || did.To != "0.2.1" || did.Path != "" {
		t.Errorf("update --json: %d, %s", code, out)
	}
	var r core.Release
	if code, out, _ := runWith(t, s, "update", "--check", "--json"); code != 0 || json.Unmarshal([]byte(out), &r) != nil || r.Image != "ghcr.io/kanggu12/arm32on64" {
		t.Errorf("update --check --json: %d, %s", code, out)
	}
	old := tellsOfReleases
	tellsOfReleases = func(*cobra.Command, *globals) bool { return true }
	defer func() { tellsOfReleases = old }()
	if code, _, errOut := runWith(t, s, "devices"); code != 0 || !strings.HasSuffix(errOut, "\n"+pull+"\n") {
		t.Errorf("told: %d, %q", code, errOut)
	}
	// The newest one runs already: as anywhere else.
	s.Newest.Running, s.Newest.Newer = "0.3.0", false
	if code, out, _ := runWith(t, s, "update"); code != 0 || out != "arm32on64 0.3.0 is the newest release\n" {
		t.Errorf("nothing to do: %d, %q", code, out)
	}
}
