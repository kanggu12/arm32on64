package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

// says is the variable that makes this test's own executable a made-up release of arm32on64: the version it prints, or
// "fails", or "stays" for one that runs on.
const says = "ARM32ON64_TEST_SAYS"

func TestMain(m *testing.M) {
	if v := os.Getenv(says); v != "" && len(os.Args) == 2 && os.Args[1] == "--version" {
		if v == "stays" {
			// It runs until whoever started it lets go of it.
			fmt.Println("ready")
			io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}
		if v == "fails" {
			fmt.Fprintln(os.Stderr, "no such system call")
			os.Exit(1)
		}
		fmt.Println("arm32on64", v)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// server is a made-up GitHub with one release, and what it answers for each file of it.
type server struct {
	*httptest.Server
	latest string            // where the latest release's page leads
	files  map[string][]byte // by name
	cut    bool              // ends each answer half way
	holds  chan struct{}     // where there is one, each answer stops half way until it is closed
	mute   atomic.Bool       // and does not begin; switched while an answer may still be under way
}

func serve(t *testing.T) *server {
	s := &server{files: map[string][]byte{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" && s.latest != "" {
			http.Redirect(w, r, s.latest, http.StatusFound)
			return
		}
		b, ok := s.files[strings.TrimPrefix(r.URL.Path, "/download/v1.2.3/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if s.mute.Load() {
			<-s.holds
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		if s.holds != nil {
			w.Write(b[:len(b)/2])
			w.(http.Flusher).Flush()
			<-s.holds
			return
		}
		if s.cut {
			b = b[:len(b)/2]
		}
		w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

// source is that server as the source of releases for an executable in a folder of its own, which holds "old".
func (s *server) source(t *testing.T, goos string) Source {
	exe := filepath.Join(t.TempDir(), "arm32on64")
	if goos == "windows" {
		exe += ".exe"
	}
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Source{Base: s.URL, Client: s.Client(), Version: "1.2.2", OS: goos, Arch: "amd64", Path: exe}
}

// release puts a release of one archive on the server, with a file of the given name in it: this test's executable.
func (s *server) release(t *testing.T, archive, program string) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if strings.HasSuffix(archive, ".zip") {
		z := zip.NewWriter(&out)
		w, _ := z.Create(program)
		w.Write(body)
		z.Close()
	} else {
		z, _ := gzip.NewWriterLevel(&out, gzip.BestSpeed)
		a := tar.NewWriter(z)
		a.WriteHeader(&tar.Header{Name: filepath.ToSlash(filepath.Dir(program)) + "/README.md", Mode: 0o644, Size: 2})
		a.Write([]byte("hi"))
		a.WriteHeader(&tar.Header{Name: program, Mode: 0o755, Size: int64(len(body))})
		a.Write(body)
		a.Close()
		z.Close()
	}
	s.files[archive] = out.Bytes()
	s.files["arm32on64-1.2.3-checksums.txt"] = fmt.Appendf(nil, "%064d  arm32on64-1.2.3-other.zip\n%x  %s\n", 0, sha256.Sum256(out.Bytes()), archive)
}

// left is what lies in the executable's folder.
func left(t *testing.T, exe string) []string {
	entries, err := os.ReadDir(filepath.Dir(exe))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// TestLatest reads the version from where the latest release's page leads.
func TestLatest(t *testing.T) {
	s := serve(t)
	src := s.source(t, "linux")
	for to, want := range map[string]string{
		"https://example.org/a/b/releases/tag/v1.2.3":      "1.2.3",
		"https://example.org/a/b/releases/tag/v1.3.0-rc.1": "1.3.0-rc.1",
		"https://example.org/a/b/releases":                 "", // none was published yet
		"https://example.org/a/b/releases/tag/nightly":     "",
		"https://example.org/login/v1.2.3":                 "",
		"":                                                 "", // not found
	} {
		s.latest = to
		if got, err := src.Latest(context.Background()); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v", to, got, err)
		}
	}
	s.Close()
	if _, err := src.Latest(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "could not reach GitHub: ") || strings.ContainsAny(err.Error(), "/") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("without a network: %v", err)
	}
	src.Base = "http://nowhere.invalid"
	if _, err := src.Latest(context.Background()); err == nil || err.Error() != "could not reach GitHub: the address of nowhere.invalid was not found" {
		t.Errorf("a name that is none: %v", err)
	}
}

// TestInstall puts the release for each system in place of the executable, and leaves nothing else there.
func TestInstall(t *testing.T) {
	t.Setenv(says, "1.2.3")
	for goos, name := range map[string]string{"linux": "linux-x64.tar.gz", "windows": "windows-x64.zip"} {
		s := serve(t)
		folder, program := "arm32on64-1.2.3-"+strings.SplitN(name, ".", 2)[0], "arm32on64"
		if goos == "windows" {
			program += ".exe"
		}
		s.release(t, "arm32on64-1.2.3-"+name, folder+"/"+program)
		src := s.source(t, goos)
		var done, total int64
		got, err := src.Install(context.Background(), "1.2.3", func(d, t int64) { done, total = d, t })
		want, _ := filepath.EvalSymlinks(src.Path)
		if err != nil || got != want {
			t.Fatalf("%s: %q, %v", goos, got, err)
		}
		if size := int64(len(s.files["arm32on64-1.2.3-"+name])); done != size || total != size {
			t.Errorf("%s: told of %d of %d bytes, not %d", goos, done, total, size)
		}
		st, err := os.Stat(src.Path)
		if err != nil || st.Size() < 1000 || runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v, %v", goos, st, err)
		}
		if files := left(t, src.Path); len(files) != 1 {
			t.Errorf("%s: %v lie there", goos, files)
		}
	}
}

// TestInstallWhileItRuns replaces the executable of a program that runs, as it is when arm32on64 updates itself, and the
// next look for a release clears away what that leaves on Windows.
func TestInstallWhileItRuns(t *testing.T) {
	t.Setenv(says, "1.2.3")
	s := serve(t)
	program, archive := "arm32on64", "linux-x64.tar.gz"
	if runtime.GOOS == "windows" {
		program, archive = "arm32on64.exe", "windows-x64.zip"
	}
	s.release(t, "arm32on64-1.2.3-"+archive, "arm32on64-1.2.3-"+strings.SplitN(archive, ".", 2)[0]+"/"+program)
	src := s.source(t, map[bool]string{true: "windows", false: "linux"}[runtime.GOOS == "windows"])
	// The old one is this test too, with a byte more, to tell the two apart.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src.Path, append(body, 0), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(src.Path, "--version")
	cmd.Env = append(os.Environ(), says+"=stays")
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(out, make([]byte, len("ready"))); err != nil {
		t.Fatal(err)
	}
	_, err = src.Install(context.Background(), "1.2.3", nil)
	if err != nil {
		t.Error(err)
	}
	if st, err := os.Stat(src.Path); err != nil || st.Size() != int64(len(body)) {
		t.Errorf("in place: %v, %v", st, err)
	}
	t.Logf("while it runs: %v", left(t, src.Path))
	// It ran on through all of it.
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Errorf("the one that ran: %v", err)
	}
	Tidy(src.Path)
	if files := left(t, src.Path); len(files) != 1 || files[0] != program {
		t.Errorf("%v lie there", files)
	}
}

// TestInstallKeepsALink replaces the file that a link in the PATH leads to, not the link.
func TestInstallKeepsALink(t *testing.T) {
	t.Setenv(says, "1.2.3")
	s := serve(t)
	s.release(t, "arm32on64-1.2.3-linux-x64.tar.gz", "arm32on64-1.2.3-linux-x64/arm32on64")
	src := s.source(t, "linux")
	link := filepath.Join(t.TempDir(), "a32")
	if err := os.Symlink(src.Path, link); err != nil {
		t.Skip("no links here:", err)
	}
	if _, err := os.Stat(link); err != nil {
		t.Skip("links lead nowhere here:", err) // under Wine
	}
	real := src.Path
	src.Path = link
	if _, err := src.Install(context.Background(), "1.2.3", nil); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(link); err != nil || to != real {
		t.Errorf("the link is %q, %v", to, err)
	}
	if b, _ := os.ReadFile(real); string(b) == "old" {
		t.Error("the old executable is still there")
	}
}

// TestInstallLeavesTheOldOne keeps the executable and its folder as they were whenever the release is not what it should be.
func TestInstallLeavesTheOldOne(t *testing.T) {
	const archive, program = "arm32on64-1.2.3-linux-x64.tar.gz", "arm32on64-1.2.3-linux-x64/arm32on64"
	for name, c := range map[string]struct {
		version string
		spoil   func(s *server)
		want    string
	}{
		"another file":      {"1.2.3", func(s *server) { s.files[archive] = append(s.files[archive], 0) }, "checksum mismatch for " + archive},
		"not listed":        {"1.2.3", func(s *server) { s.files["arm32on64-1.2.3-checksums.txt"] = []byte("\n") }, "is not in the release's checksums"},
		"no checksums":      {"1.2.3", func(s *server) { delete(s.files, "arm32on64-1.2.3-checksums.txt") }, "could not download arm32on64-1.2.3-checksums.txt: GitHub answered 404"},
		"not there":         {"1.2.3", func(s *server) { delete(s.files, archive) }, "could not download " + archive},
		"cut off":           {"1.2.3", func(s *server) { s.cut = true }, "was cut off"},
		"another version":   {"1.2.2", func(*server) {}, `the release has another version in it: "arm32on64 1.2.2"`},
		"one that does not": {"fails", func(*server) {}, "the new version does not run on this system: no such system call"},
		"no program in it":  {"1.2.3", func(s *server) { s.release(t, archive, "arm32on64-1.2.3-linux-x64/other") }, "there is no " + program + " in it"},
	} {
		t.Setenv(says, c.version)
		s := serve(t)
		s.release(t, archive, program)
		c.spoil(s)
		src := s.source(t, "linux")
		_, err := src.Install(context.Background(), "1.2.3", nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if b, err := os.ReadFile(src.Path); err != nil || string(b) != "old" || len(left(t, src.Path)) != 1 {
			t.Errorf("%s: %d bytes there, %v, beside %v", name, len(b), err, left(t, src.Path))
		}
	}
}

// TestSilence gives up on a server that takes the connection and then says nothing, before its answer or in the middle of
// a download, and not on a slow one.
func TestSilence(t *testing.T) {
	was := patience
	patience = 300 * time.Millisecond
	t.Cleanup(func() { patience = was })
	s := serve(t)
	s.holds = make(chan struct{})
	// Before the server closes, which waits for its answers.
	t.Cleanup(func() { close(s.holds) })
	s.release(t, "arm32on64-1.2.3-linux-x64.tar.gz", "arm32on64-1.2.3-linux-x64/arm32on64")
	src := s.source(t, "linux")
	src.Client = From("1.2.2").Client
	src.Client.CheckRedirect = nil
	for mute, want := range map[bool]string{false: "was cut off: GitHub stopped sending", true: "could not reach GitHub"} {
		s.mute.Store(mute)
		began := time.Now()
		_, err := src.Install(context.Background(), "1.2.3", nil)
		if err == nil || !strings.Contains(err.Error(), want) || time.Since(began) > 5*time.Second {
			t.Errorf("no beginning %t: %v after %v", mute, err, time.Since(began))
		}
		if got := left(t, src.Path); len(got) != 1 {
			t.Errorf("left %q", got)
		}
	}
	// A piece now and then is enough.
	slow := &told{r: iotest.OneByteReader(strings.NewReader("slow")), came: func() {}}
	if b, err := io.ReadAll(slow); err != nil || string(b) != "slow" || slow.done != 4 {
		t.Errorf("%q, %v", b, err)
	}
}

// TestInstallWhereNothingMayBeWritten says so before it downloads anything.
func TestInstallWhereNothingMayBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("everything may be written here")
	}
	s := serve(t)
	src := s.source(t, "linux")
	dir := filepath.Dir(src.Path)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if _, err := src.Install(context.Background(), "1.2.3", nil); err == nil || !strings.Contains(err.Error(), "update it the way it was installed") {
		t.Error(err)
	}
}

// TestNoReleaseForThisSystem says so for one that has none.
func TestNoReleaseForThisSystem(t *testing.T) {
	src := serve(t).source(t, "freebsd")
	if _, err := src.Install(context.Background(), "1.2.3", nil); err == nil || !strings.Contains(err.Error(), "there is no release for freebsd on amd64") {
		t.Error(err)
	}
}

// TestNoNewerBuildForMacOS says on macOS that 0.7.0 was the last build for it, downloads nothing, and leaves the program
// that is there as it is, even where a release has an archive by the old name.
func TestNoNewerBuildForMacOS(t *testing.T) {
	t.Setenv(says, "1.2.3")
	s := serve(t)
	s.release(t, "arm32on64-1.2.3-macos-x64.tar.gz", "arm32on64-1.2.3-macos-x64/arm32on64")
	src := s.source(t, "darwin")
	if err := src.Ended(); err == nil || err.Error() != "there is no newer build for macOS: 0.7.0 was the last" {
		t.Errorf("Ended: %v", err)
	}
	var told bool
	if _, err := src.Install(context.Background(), "1.2.3", func(int64, int64) { told = true }); err == nil || !strings.Contains(err.Error(), "0.7.0 was the last") || told {
		t.Errorf("Install: %v, told of a download: %t", err, told)
	}
	// The one program, as it was, and nothing beside it.
	if b, err := os.ReadFile(src.Path); err != nil || string(b) != "old" {
		t.Errorf("the program is %q: %v", b, err)
	}
	if files := left(t, src.Path); len(files) != 1 {
		t.Errorf("%v lie there", files)
	}
	// Every other system goes on as before.
	for _, goos := range []string{"linux", "windows", "freebsd"} {
		if err := (Source{OS: goos}).Ended(); err != nil {
			t.Errorf("%s: %v", goos, err)
		}
	}
}

// TestOnlyHTTPS follows a download to another host, and to none without encryption.
func TestOnlyHTTPS(t *testing.T) {
	via := []*http.Request{{URL: &url.URL{Scheme: "https", Host: "github.com"}}}
	if err := onlyHTTPS(&http.Request{URL: &url.URL{Scheme: "https", Host: "objects.example.org"}}, via); err != nil {
		t.Error(err)
	}
	if err := onlyHTTPS(&http.Request{URL: &url.URL{Scheme: "http", Host: "github.com"}}, via); err == nil {
		t.Error("followed to an address without encryption")
	}
}

// TestFromSource tells a build from the source by its version.
func TestFromSource(t *testing.T) {
	for v, want := range map[string]bool{"0.3.0": false, "1.0.0-rc.1": false, "0.2.1-dev": true, "0.2.1-dev+abc1234.dirty": true, "dev": true, "": true} {
		if FromSource(v) != want {
			t.Errorf("%q: %v", v, !want)
		}
	}
}

// TestLook keeps what a look found for a day, and counts one without an answer too.
func TestLook(t *testing.T) {
	// Where each system has its caches.
	for _, v := range []string{"XDG_CACHE_HOME", "HOME", "LocalAppData"} {
		t.Setenv(v, t.TempDir())
	}
	s := serve(t)
	src := s.source(t, "linux")
	if k := Recall(); k.Version != "" || !k.Due(time.Now()) {
		t.Errorf("before any look: %+v", k)
	}
	s.latest = "https://example.org/releases/tag/v1.2.3"
	if k, err := src.Look(context.Background()); err != nil || k.Version != "1.2.3" {
		t.Errorf("%+v, %v", k, err)
	}
	k := Recall()
	if k.Version != "1.2.3" || k.Due(time.Now()) || !k.Due(time.Now().Add(Every)) || !k.Due(time.Now().Add(-time.Hour)) {
		t.Errorf("kept %+v", k)
	}
	// Without an answer the version from before stays known.
	s.latest = ""
	before := k.Looked
	time.Sleep(10 * time.Millisecond)
	if _, err := src.Look(context.Background()); err == nil {
		t.Error("an answer out of nothing")
	}
	if k := Recall(); k.Version != "1.2.3" || !k.Looked.After(before) {
		t.Errorf("after a look without an answer: %+v", k)
	}
	// One that the person did not wait for is none.
	was := Recall()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := src.Look(ctx); !errors.Is(err, context.Canceled) || !Recall().Looked.Equal(was.Looked) {
		t.Errorf("stopped: %v, %+v", err, Recall())
	}
	// A file that somebody else wrote over is none either.
	if err := os.WriteFile(file(), []byte(`{"version":"1.2.3; rm","looked":"2026-12-17T00:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if k := Recall(); k != (Known{}) {
		t.Errorf("read %+v", k)
	}
}

// TestImage reads the image's name as the image sets it, takes off a tag or digest given with it, keeps a registry's port,
// and takes no value that is no image's name.
func TestImage(t *testing.T) {
	for value, want := range map[string]string{
		"":                                    "",
		"ghcr.io/kanggu12/arm32on64":          "ghcr.io/kanggu12/arm32on64",
		" ghcr.io/kanggu12/arm32on64\n":       "ghcr.io/kanggu12/arm32on64",
		"ghcr.io/kanggu12/arm32on64:latest":   "ghcr.io/kanggu12/arm32on64",
		"ghcr.io/kanggu12/arm32on64@sha256:0": "ghcr.io/kanggu12/arm32on64",
		"localhost:5000/arm32on64":            "localhost:5000/arm32on64",
		"localhost:5000/arm32on64:0.9":        "localhost:5000/arm32on64",
		"arm32on64:local":                     "arm32on64",
		"GHCR.io/Kanggu12/arm32on64":          "",
		"ghcr.io/kanggu12/arm 32":             "",
		"ghcr.io/kanggu12/arm32on64; rm -r":   "",
		"\x1b[2Jghcr.io/kanggu12/arm32on64":   "",
	} {
		t.Setenv(ImageEnv, value)
		if got := Image(); got != want {
			t.Errorf("%q: %q, want %q", value, got, want)
		}
	}
}
