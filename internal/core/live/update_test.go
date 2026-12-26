package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kanggu12/arm32on64/internal/update"
)

// TestLatestRelease looks for a release once a day by itself, when asked each time, and not where it may not.
func TestLatestRelease(t *testing.T) {
	for _, v := range []string{"XDG_CACHE_HOME", "HOME", "LocalAppData"} {
		t.Setenv(v, t.TempDir())
	}
	t.Setenv(update.Off, "")
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Redirect(w, r, "https://example.org/releases/tag/v1.3.0", http.StatusFound)
	}))
	defer server.Close()
	old := releases
	defer func() { releases = old }()
	exe := filepath.Join(t.TempDir(), "arm32on64")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	releases = func(v string) update.Source {
		return update.Source{Base: server.URL, Client: server.Client(), Version: v, OS: "linux", Arch: "amd64", Path: exe}
	}
	ctx := context.Background()
	s := New(Options{Version: "1.2.0"})
	// The first time it looks; after that the day's answer stands.
	for i, fresh := range []bool{true, false, false} {
		r, err := s.LatestRelease(ctx, false)
		if err != nil || r.Version != "1.3.0" || !r.Newer || r.Running != "1.2.0" || r.Fresh != fresh || !strings.HasSuffix(r.Page, "/tag/v1.3.0") {
			t.Errorf("time %d: %+v, %v", i, r, err)
		}
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("asked %d times", n)
	}
	if r, err := s.LatestRelease(ctx, true); err != nil || !r.Fresh || asked.Load() != 2 {
		t.Errorf("asked for now: %+v, %v, %d", r, err, asked.Load())
	}
	// The one that runs is that one: nothing newer, and nothing to put in its place.
	same := New(Options{Version: "1.3.0"})
	if r, _ := same.LatestRelease(ctx, false); r.Newer {
		t.Errorf("newer than itself: %+v", r)
	}
	if u, err := same.UpdateTool(ctx, nil); err != nil || u.From != "1.3.0" || u.To != "1.3.0" || u.Path != "" {
		t.Errorf("an update to itself: %+v, %v", u, err)
	}
	// Turned off, and a build from the source: no look, not even at what is known, unless asked for.
	before := asked.Load()
	source := New(Options{Version: "1.2.0-dev+abc1234"})
	if r, err := source.LatestRelease(ctx, false); err != nil || r.Version != "" || !r.Source {
		t.Errorf("a build from the source: %+v, %v", r, err)
	}
	if _, err := source.UpdateTool(ctx, nil); err == nil || !strings.Contains(err.Error(), "built from the source") {
		t.Errorf("an update of it: %v", err)
	}
	t.Setenv(update.Off, "1")
	if r, err := s.LatestRelease(ctx, false); err != nil || r.Version != "" || r.Newer {
		t.Errorf("turned off: %+v, %v", r, err)
	}
	if asked.Load() != before {
		t.Error("asked all the same")
	}
	if r, err := s.LatestRelease(ctx, true); err != nil || r.Version != "1.3.0" {
		t.Errorf("turned off and asked for: %+v, %v", r, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("the executable is %q", b)
	}
}

// TestNoNewerBuildForMacOS has nothing to tell on macOS by itself, and says when asked that 0.7.0 was the last build for
// it, without asking GitHub; an update says so too, and leaves the program as it is.
func TestNoNewerBuildForMacOS(t *testing.T) {
	for _, v := range []string{"XDG_CACHE_HOME", "HOME", "LocalAppData"} {
		t.Setenv(v, t.TempDir())
	}
	t.Setenv(update.Off, "")
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Redirect(w, r, "https://example.org/releases/tag/v1.3.0", http.StatusFound)
	}))
	defer server.Close()
	old := releases
	defer func() { releases = old }()
	exe := filepath.Join(t.TempDir(), "arm32on64")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A release build on a Mac, as a clean checkout of a release's tag builds it.
	releases = func(v string) update.Source {
		return update.Source{Base: server.URL, Client: server.Client(), Version: v, OS: "darwin", Arch: "arm64", Path: exe}
	}
	ctx := context.Background()
	s := New(Options{Version: "1.2.0"})
	if r, err := s.LatestRelease(ctx, false); err != nil || r.Version != "" || r.Newer || r.Fresh {
		t.Errorf("by itself: %+v, %v", r, err)
	}
	const says = "there is no newer build for macOS: 0.7.0 was the last"
	if r, err := s.LatestRelease(ctx, true); err == nil || err.Error() != says || r.Newer {
		t.Errorf("asked for: %+v, %v", r, err)
	}
	if u, err := s.UpdateTool(ctx, nil); err == nil || err.Error() != says || u.Path != "" {
		t.Errorf("an update: %+v, %v", u, err)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("asked GitHub %d times", n)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("the executable is %q", b)
	}
}

// TestUpdateInTheImage names the image in what it finds, by itself and when asked, and an update there leaves the program
// as it is and says which image has the newer release; with nothing newer it says that as anywhere else.
func TestUpdateInTheImage(t *testing.T) {
	for _, v := range []string{"XDG_CACHE_HOME", "HOME", "LocalAppData"} {
		t.Setenv(v, t.TempDir())
	}
	t.Setenv(update.Off, "")
	// The value the image sets, with a tag a person may have added: the release's own goes in its place.
	t.Setenv(update.ImageEnv, "registry.example.org:5000/team/arm32on64:latest")
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Redirect(w, r, "https://example.org/releases/tag/v1.3.0", http.StatusFound)
	}))
	defer server.Close()
	old := releases
	defer func() { releases = old }()
	exe := filepath.Join(t.TempDir(), "arm32on64")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	releases = func(v string) update.Source {
		return update.Source{Base: server.URL, Client: server.Client(), Version: v, OS: "linux", Arch: "arm64", Path: exe}
	}
	ctx := context.Background()
	const image = "registry.example.org:5000/team/arm32on64"
	s := New(Options{Version: "1.2.0"})
	if r, err := s.LatestRelease(ctx, false); err != nil || r.Image != image || !r.Newer || !r.Fresh {
		t.Errorf("by itself: %+v, %v", r, err)
	}
	u, err := s.UpdateTool(ctx, nil)
	if err != nil || u.Image != image || u.Newest != "1.3.0" || u.From != "1.2.0" || u.To != "1.2.0" || u.Path != "" || !strings.HasSuffix(u.Page, "/tag/v1.3.0") {
		t.Errorf("an update: %+v, %v", u, err)
	}
	// The look of the update went to GitHub, and nothing else did: no download.
	if n := asked.Load(); n != 2 {
		t.Errorf("asked GitHub %d times", n)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("the executable is %q", b)
	}
	same := New(Options{Version: "1.3.0"})
	if u, err := same.UpdateTool(ctx, nil); err != nil || u.Image != image || u.Newest != "" || u.To != "1.3.0" {
		t.Errorf("the newest: %+v, %v", u, err)
	}
	// Turned off, the look by itself is not made, and the image is named all the same.
	t.Setenv(update.Off, "1")
	if r, err := s.LatestRelease(ctx, false); err != nil || r.Image != image || r.Version != "" {
		t.Errorf("turned off: %+v, %v", r, err)
	}
}
