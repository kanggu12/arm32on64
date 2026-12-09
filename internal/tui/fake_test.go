package tui

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"time"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// testService is the made-up service of internal/core/fake with what the
// screens' tests need besides: a device waiting for USB debugging, a pack
// held part way, a report that is not written to disk, and the extras the
// core does not have (starting an app, the signing key).
type testService struct {
	*fake.Service
	// extra devices are listed after the made-up ones.
	extra []core.Device
	// none lists no device at all.
	none bool
	// holdAfter is how many progress reports a pack makes before it is
	// held there; 0 lets it run to its end.
	holdAfter int
	// key is the signing key; keyErr what reading it answers.
	key    KeyInfo
	keyErr error
	// packed is the options of the last pack, as the interface asked.
	packed core.PackOptions
	// installedOn is the device of the last install.
	installedOn string
}

// newTestService is the made-up service with a third device, which waits
// for USB debugging to be allowed, and a signing key.
func newTestService() *testService {
	return &testService{
		Service: fake.New(),
		extra:   []core.Device{{Serial: "R3CW70QX2LM", State: "unauthorized"}},
		key: KeyInfo{Exists: true, Algorithm: "RSA 3072", Created: time.Date(2026, 11, 30, 9, 12, 0, 0, time.UTC),
			Fingerprint: "3FA21C9B77D04E15A9C30B62D8F12E4790AB5C3DE8126F04B7A931CE0D58E19C",
			Path:        "/home/dev/.config/arm32on64/signing-key.p12"},
	}
}

// Devices lists the made-up devices and the extra ones.
func (s *testService) Devices(ctx context.Context) ([]core.Device, error) {
	if s.none {
		return nil, nil
	}
	devs, err := s.Service.Devices(ctx)
	if err != nil {
		return nil, err
	}
	return append(devs, s.extra...), nil
}

// hold passes progress on until the pack is to be held, and says whether
// it was.
func (s *testService) hold(progress func(core.Step)) (func(core.Step), func() bool) {
	n := 0
	return func(st core.Step) {
			n++
			if s.holdAfter == 0 || n <= s.holdAfter {
				progress(st)
			}
		}, func() bool {
			return s.holdAfter > 0 && n > s.holdAfter
		}
}

// Pack packs, or stops part way for a frame of the work under way.
func (s *testService) Pack(ctx context.Context, opts core.PackOptions, progress func(core.Step)) (core.PackResult, error) {
	s.packed = opts
	p, held := s.hold(progress)
	res, err := s.Service.Pack(ctx, opts, p)
	if held() {
		return core.PackResult{}, errStillRunning
	}
	return res, err
}

// Install installs, or stops part way for a frame of the work under way.
func (s *testService) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	s.packed, s.installedOn = opts, serial
	p, held := s.hold(progress)
	res, err := s.Service.Install(ctx, serial, opts, p)
	if held() {
		return core.InstallResult{}, errStillRunning
	}
	return res, err
}

// Report says where the report would be, without writing it.
func (s *testService) Report(ctx context.Context, serial, pkg, outDir string) (string, error) {
	if msg, ok := s.Fail["Report"]; ok {
		return "", errors.New(msg)
	}
	return filepath.Join(outDir, "arm32on64-report-"+pkg+".zip"), nil
}

// Start starts nothing.
func (s *testService) Start(ctx context.Context, serial, pkg string) error {
	if msg, ok := s.Fail["Start"]; ok {
		return errors.New(msg)
	}
	return nil
}

// KeyInfo is the made-up key.
func (s *testService) KeyInfo(ctx context.Context) (KeyInfo, error) { return s.key, s.keyErr }

// ExportKey exports nothing.
func (s *testService) ExportKey(ctx context.Context, path, password string) error {
	if msg, ok := s.Fail["ExportKey"]; ok {
		return errors.New(msg)
	}
	return nil
}

// ImportKey takes a new made-up key.
func (s *testService) ImportKey(ctx context.Context, path, password string) error {
	if msg, ok := s.Fail["ImportKey"]; ok {
		return errors.New(msg)
	}
	s.key.Fingerprint = "A7C0E2194B5D88F31C6A0E97D2B4F5061E8C3A9D7B2F40E6C1958D3A0F7E2B64"
	s.key.Created = time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	return nil
}

// The test service has every extra the screens look for.
var (
	_ Starter   = (*testService)(nil)
	_ KeyKeeper = (*testService)(nil)
)

// bareService is the made-up service alone, with none of the extras.
type bareService struct{ *fake.Service }

// memFS is a made-up file system: a home folder with a Downloads folder of
// app files and others.
type memFS struct {
	entries  map[string]fileEntry // by path
	homeDir  string
	startDir string
}

// newMemFS is the made-up folders the file page's tests browse.
func newMemFS() *memFS {
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 10, 0, 0, 0, time.UTC) }
	fs := &memFS{entries: map[string]fileEntry{}, homeDir: "/home/dev", startDir: "/home/dev/Downloads"}
	add := func(path string, dir bool, size int64, mod time.Time) {
		fs.entries[path] = fileEntry{name: filepath.Base(path), dir: dir, size: size, mod: mod}
	}
	add("/home", true, 0, time.Time{})
	add("/home/dev", true, 0, time.Time{})
	add("/home/dev/Downloads", true, 0, time.Time{})
	add("/home/dev/Documents", true, 0, time.Time{})
	add("/home/dev/.config", true, 0, time.Time{})
	add("/home/dev/arm32on64-signing-key.p12", false, 2_741, day(11, 30))
	add("/home/dev/Downloads/old-builds", true, 0, time.Time{})
	add("/home/dev/Downloads/screenshots", true, 0, time.Time{})
	add("/home/dev/Downloads/.cache", true, 0, time.Time{})
	add("/home/dev/Downloads/marble-run.apk", false, 87_412_736, day(12, 3))
	add("/home/dev/Downloads/pixel-farm.apks", false, 412_091_392, day(11, 28))
	add("/home/dev/Downloads/star-atlas-64.apk", false, 64_225_280, day(10, 14))
	add("/home/dev/Downloads/survey-kit.xapk", false, 205_520_896, day(12, 8))
	add("/home/dev/Downloads/tile-drift.apkm", false, 31_457_280, time.Date(2025, 6, 2, 10, 0, 0, 0, time.UTC))
	add("/home/dev/Downloads/notes.pdf", false, 1_204_224, day(12, 1))
	add("/home/dev/Downloads/readme.txt", false, 2_048, day(12, 1))
	add("/home/dev/Downloads/old-builds/marble-run-1.7.apk", false, 80_000_000, time.Date(2025, 3, 9, 10, 0, 0, 0, time.UTC))
	return fs
}

// readDir lists a made-up folder.
func (f *memFS) readDir(dir string) ([]fileEntry, error) {
	if e, ok := f.entries[dir]; !ok || !e.dir {
		if dir != "/" {
			return nil, errors.New("open " + dir + ": no such file or directory")
		}
	}
	var out []fileEntry
	for p, e := range f.entries {
		if filepath.Dir(p) == dir && p != dir {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// stat describes a made-up path.
func (f *memFS) stat(path string) (fileEntry, error) {
	if e, ok := f.entries[filepath.Clean(path)]; ok {
		return e, nil
	}
	return fileEntry{}, errors.New("stat " + path + ": no such file or directory")
}

// home is the made-up home folder.
func (f *memFS) home() string { return f.homeDir }

// start is the made-up folder the command ran in.
func (f *memFS) start() string { return f.startDir }
