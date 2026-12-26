// Package update finds the newest release of arm32on64 and puts its executable in place of the one that runs, the way
// the installers do (scripts/install.sh, scripts/install.ps1): downloaded over HTTPS, held against the release's
// checksums, run once where it will be, and only then given the name.
package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/kanggu12/arm32on64/internal/version"
)

// Releases is the page of the releases, where people read what is new in one.
const Releases = "https://github.com/kanggu12/arm32on64/releases"

// Source is where releases are, and which one is here.
type Source struct {
	Base    string       // what Releases is, or a test's own server
	Client  *http.Client // how to ask there
	Version string       // the version that runs
	OS      string       // the system, in Go's words
	Arch    string       // the processor, in Go's words
	Path    string       // the executable to replace; "" for the one that runs
}

// From is the source of releases for the program that runs, which is of the given version.
func From(running string) Source {
	// With the limits that connecting has, and one for the answer.
	way := http.DefaultTransport.(*http.Transport).Clone()
	way.ResponseHeaderTimeout = patience
	return Source{Base: Releases, Version: running, OS: runtime.GOOS, Arch: runtime.GOARCH, Client: &http.Client{CheckRedirect: onlyHTTPS, Transport: way}}
}

// patience is how long GitHub may say nothing: before it answers, and in the middle of a download. A variable, so that a
// test need not wait that long.
var patience = 30 * time.Second

// errSilent is a download that stands still.
var errSilent = errors.New("GitHub stopped sending")

// onlyHTTPS follows a redirect, as GitHub sends a download to another host, to nowhere without encryption: a downgrade on
// the way could hand over another executable with checksums of its own.
func onlyHTTPS(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return fmt.Errorf("%s leads to an address without encryption", via[0].URL.Host)
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	return nil
}

// released is a release's version as its tag has it.
var released = regexp.MustCompile(`^v(\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?)$`)

// FromSource says whether a version is of a build made from the source, which no release replaces.
func FromSource(v string) bool {
	return !released.MatchString("v"+v) || strings.Contains(v, "-dev")
}

// Latest returns the version of the newest release: the one that the page of the latest release leads to. It sends nothing
// but the request.
func (s Source) Latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.Base+"/latest", nil)
	if err != nil {
		return "", err
	}
	// Where it leads is the answer: the page itself is not needed.
	c := *s.Client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Do(req)
	if err != nil {
		return "", unreachable(ctx, err)
	}
	res.Body.Close()
	to, err := res.Location()
	if err != nil {
		return "", fmt.Errorf("could not find the latest release: %s answered %s", req.URL.Host, res.Status)
	}
	m := released.FindStringSubmatch(path.Base(to.Path))
	// Without a release GitHub leads to the list of them.
	if m == nil || path.Base(path.Dir(to.Path)) != "tag" {
		return "", errors.New("could not find the latest release: there is none")
	}
	return m[1], nil
}

// unreachable says of a request that got no answer what matters to a person: not which address was dialed, and what for.
func unreachable(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var name *net.DNSError
	if errors.As(err, &name) {
		return fmt.Errorf("could not reach GitHub: the address of %s was not found", name.Name)
	}
	// The cause lies innermost, under what was being done.
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	return fmt.Errorf("could not reach GitHub: %w", err)
}

// errNoMac is what a look for a release, and an update, say on macOS: releases after 0.7.0 have no build for it.
var errNoMac = errors.New("there is no newer build for macOS: 0.7.0 was the last")

// Ended says why no release can take the place of the program here, on a system whose builds have ended: macOS, whose
// last was 0.7.0. It is nil on every other system.
func (s Source) Ended() error {
	// Go's word for macOS.
	if s.OS == "darwin" {
		return errNoMac
	}
	return nil
}

// ImageEnv is the environment variable that arm32on64's container image sets to its own name, without a tag. The program
// in an image cannot take another's place: a newer release comes as the image of that version, which the person pulls.
const ImageEnv = "ARM32ON64_IMAGE"

// imageName is a container image's name as a registry spells it: an optional host with a port, and lowercase parts
// between slashes.
var imageName = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)*$`)

// Image is the name of the container image this program runs in, as ImageEnv gives it; "" outside one, and for a value
// that is no image's name, which would make a command to pull that does not work.
func Image() string {
	name := strings.TrimSpace(os.Getenv(ImageEnv))
	// A digest or tag given with it is not the name: the release's own version goes there.
	if at := strings.IndexByte(name, '@'); at >= 0 {
		name = name[:at]
	}
	// A colon after the last slash starts a tag; one before it is a registry's port.
	if colon := strings.LastIndexByte(name, ':'); colon > strings.LastIndexByte(name, '/') {
		name = name[:colon]
	}
	if !imageName.MatchString(name) {
		return ""
	}
	return name
}

// names are the words of a release's file names for this system and processor, and the executable's name in there.
func (s Source) names() (target, ending, program string, err error) {
	// Before anything is downloaded: on macOS there is nothing newer to download.
	if err := s.Ended(); err != nil {
		return "", "", "", err
	}
	system := map[string]string{"linux": "linux", "windows": "windows"}[s.OS]
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[s.Arch]
	if system == "" || arch == "" {
		return "", "", "", fmt.Errorf("there is no release for %s on %s: build it from the source", s.OS, s.Arch)
	}
	if s.OS == "windows" {
		return system + "-" + arch, ".zip", "arm32on64.exe", nil
	}
	return system + "-" + arch, ".tar.gz", "arm32on64", nil
}

// The most that is read of a release's files: an answer without an end fills no memory.
const maxArchive, maxSums, maxProgram = 512 << 20, 1 << 20, 1 << 30

// Install downloads the release of a version and puts its executable in place, and returns where that is. report is told
// how much of the download is there.
func (s Source) Install(ctx context.Context, to string, report func(done, total int64)) (string, error) {
	target, ending, program, err := s.names()
	if err != nil {
		return "", err
	}
	exe, err := s.executable()
	if err != nil {
		return "", err
	}
	// Told before the download: whether the place takes a new file, which a package manager's or another user's does not.
	dir := filepath.Dir(exe)
	place, err := os.CreateTemp(dir, ".arm32on64-*.new")
	if err != nil {
		return "", fmt.Errorf("cannot write to %s, where arm32on64 is: update it the way it was installed (%w)", dir, reason(err))
	}
	fresh := place.Name()
	// Whatever stops the rest, the executable that is there stays, and nothing lies beside it.
	defer os.Remove(fresh)
	defer place.Close()

	folder := "arm32on64-" + to + "-" + target
	archive, err := s.get(ctx, to, folder+ending, maxArchive, report)
	if err != nil {
		return "", err
	}
	sums, err := s.get(ctx, to, "arm32on64-"+to+"-checksums.txt", maxSums, nil)
	if err != nil {
		return "", err
	}
	if err := checked(archive, sums, folder+ending); err != nil {
		return "", err
	}
	if ending == ".zip" {
		err = unzip(place, archive, folder+"/"+program)
	} else {
		err = untar(place, archive, folder+"/"+program)
	}
	if err == nil {
		// On the disk before it has the old one's name: a computer that loses its power then has one of the two.
		err = place.Sync()
	}
	if err == nil {
		err = place.Close()
	}
	if err != nil {
		return "", fmt.Errorf("unpacking %s: %w", folder+ending, err)
	}
	if err := os.Chmod(fresh, 0o755); err != nil {
		return "", err
	}
	if err := runs(ctx, fresh, to); err != nil {
		return "", err
	}
	return exe, replace(exe, fresh)
}

// executable is the file of the program that runs, not a link to it: the link stays, and leads to the new one.
func (s Source) executable() (string, error) {
	exe := s.Path
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return "", err
		}
	}
	return filepath.EvalSymlinks(exe)
}

// reason is an error without the name of the file, which the message has in its own words.
func reason(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// get downloads a file of a release.
func (s Source) get(ctx context.Context, to, name string, most int64, report func(done, total int64)) ([]byte, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Base+"/download/v"+to+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	res, err := s.Client.Do(req)
	if err != nil {
		return nil, unreachable(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("could not download %s: GitHub answered %s", name, res.Status)
	}
	var out bytes.Buffer
	if res.ContentLength > 0 && res.ContentLength <= most {
		out.Grow(int(res.ContentLength))
	}
	// Wound up again by each piece that comes.
	silence := time.AfterFunc(patience, func() { stop(errSilent) })
	defer silence.Stop()
	n, err := io.Copy(&out, &told{r: io.LimitReader(res.Body, most+1), total: res.ContentLength, report: report, came: func() { silence.Reset(patience) }})
	switch {
	case context.Cause(ctx) == errSilent:
		return nil, fmt.Errorf("the download of %s was cut off: %w", name, errSilent)
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, fmt.Errorf("the download of %s was cut off: %w", name, err)
	case n > most:
		return nil, fmt.Errorf("%s is larger than any release", name)
	}
	return out.Bytes(), nil
}

// told reads on, and says how far it is each time another quarter of a MiB is there.
type told struct {
	r           io.Reader
	done, total int64
	last        int64
	report      func(done, total int64)
	came        func() // told of each piece
}

func (t *told) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.done += int64(n)
	if n > 0 {
		t.came()
	}
	if t.report != nil && (t.done-t.last >= 1<<18 || err == io.EOF) {
		t.last = t.done
		t.report(t.done, max(t.total, t.done))
	}
	return n, err
}

// checked holds a download against the release's list of checksums, as sha256sum writes it: "HASH  NAME".
func checked(data, sums []byte, name string) error {
	got := sha256.Sum256(data)
	lines := bufio.NewScanner(bytes.NewReader(sums))
	for lines.Scan() {
		if f := strings.Fields(lines.Text()); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			if strings.EqualFold(f[0], hex.EncodeToString(got[:])) {
				return nil
			}
			return fmt.Errorf("checksum mismatch for %s: the download is not the release's file", name)
		}
	}
	return fmt.Errorf("%s is not in the release's checksums", name)
}

// untar writes one file of a .tar.gz.
func untar(w io.Writer, data []byte, name string) error {
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			return fmt.Errorf("there is no %s in it", name)
		}
		if err != nil {
			return err
		}
		if h.Name == name && h.Typeflag == tar.TypeReg {
			return whole(w, t)
		}
	}
}

// unzip writes one file of a .zip.
func unzip(w io.Writer, data []byte, name string) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		if f.Name == name {
			r, err := f.Open()
			if err != nil {
				return err
			}
			defer r.Close()
			return whole(w, r)
		}
	}
	return fmt.Errorf("there is no %s in it", name)
}

// whole copies all of a file, up to a size that no release comes near.
func whole(w io.Writer, r io.Reader) error {
	n, err := io.Copy(w, io.LimitReader(r, maxProgram+1))
	if err == nil && n > maxProgram {
		return errors.New("the program in it is larger than any release's")
	}
	return err
}

// runs starts the new executable where it will be, and has it say which release it is: one that does not run on this
// system takes nobody's place.
func runs(ctx context.Context, file, want string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, file, "--version")
	// The new one looks for no newer one.
	cmd.Env = append(os.Environ(), Off+"=1")
	said, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("the new version does not run on this system: %s", strings.TrimSpace(string(said)+" "+err.Error()))
	}
	if got := strings.TrimSpace(string(said)); got != "arm32on64 "+want {
		return fmt.Errorf("the release has another version in it: %q", got)
	}
	return nil
}

// aside ends the name of an executable that a newer one replaced while it ran, on Windows.
const aside = ".old"

// replace gives the new executable the old one's name, in one step.
func replace(exe, fresh string) error {
	if runtime.GOOS != "windows" {
		// The program that runs keeps the old file until it ends.
		return os.Rename(fresh, exe)
	}
	// Windows writes nothing over a program that runs, but it moves one: the running copy goes on under another name,
	// which the next update or the next look for one removes (Tidy), as the installer does.
	Tidy(exe)
	old := exe + "." + time.Now().Format("20060102150405") + aside
	if err := os.Rename(exe, old); err != nil {
		return fmt.Errorf("cannot move the running arm32on64 aside: %w", reason(err))
	}
	if err := os.Rename(fresh, exe); err != nil {
		// The old one goes back, so that there is a program under the name.
		return errors.Join(fmt.Errorf("cannot put the new arm32on64 in place: %w", reason(err)), os.Rename(old, exe))
	}
	// Goes only when nothing runs it.
	os.Remove(old)
	return nil
}

// Tidy removes the executables that earlier updates moved aside, as far as nothing runs them. exe "" is the program that
// runs.
func Tidy(exe string) {
	if runtime.GOOS != "windows" {
		return
	}
	if exe == "" {
		var err error
		if exe, err = (Source{}).executable(); err != nil {
			return
		}
	}
	entries, err := os.ReadDir(filepath.Dir(exe))
	if err != nil {
		return
	}
	// By name, not by a pattern: a folder may have a bracket in its name.
	for _, e := range entries {
		if n := e.Name(); !e.IsDir() && strings.HasPrefix(n, filepath.Base(exe)+".") && strings.HasSuffix(n, aside) {
			os.Remove(filepath.Join(filepath.Dir(exe), n))
		}
	}
}

// IsNewer reports whether a release comes after the version that runs.
func (s Source) IsNewer(release string) bool { return version.Newer(release, s.Version) }
