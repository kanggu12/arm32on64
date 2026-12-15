package tui

import (
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"sort"
	"time"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// testService is the made-up service of internal/core/fake with what the
// screens' tests need besides: no device at all, a pack held part way, the
// options of the last pack, and a report, an export and an import that
// touch no file, the made-up folders being none of this computer's.
type testService struct {
	*fake.Service
	// none lists no device at all.
	none bool
	// devices, when set, are listed instead of the made-up ones.
	devices []core.Device
	// leaveAfter is how many times the devices are listed before the first
	// one goes away; 0 keeps it.
	leaveAfter, listed int
	// unheard is the serial of a device that has not said yet what it is:
	// the reading stays under way, with the others known.
	unheard string
	// unlisted is the serial of a device whose packed apps are still read.
	unlisted string
	// silent makes the first app listed one that stops when it starts, of
	// which only the device's own words are known.
	silent bool
	// holdAfter is how many progress reports a pack makes before it is
	// held there; 0 lets it run to its end.
	holdAfter int
	// asks, when set, is what the device asks the person while the app is
	// installed: the install is held there, as it is until they answer.
	asks string
	// cut, when set, is how an install ends while the expansion files are
	// copied, the app itself on the device.
	cut error
	// noKey stands for a computer that has made no key yet.
	noKey bool
	// imported is set once a key was imported: it has a new fingerprint.
	imported bool
	// file, when set, changes what the app file is said to be.
	file func(*core.ApkInfo)
	// packed is the options of the last pack, as the interface asked.
	packed core.PackOptions
	// installedOn is the device of the last install.
	installedOn string
}

// newTestService is the made-up service.
func newTestService() *testService { return &testService{Service: fake.New()} }

// Devices lists the made-up devices, or none.
func (s *testService) Devices(ctx context.Context, got func([]core.Device)) ([]core.Device, error) {
	if s.none {
		return nil, nil
	}
	if s.unheard != "" && got != nil {
		devs := slices.Clone(s.devices)
		for i, d := range devs {
			if d.Serial == s.unheard {
				devs[i] = core.Device{Serial: d.Serial, State: core.Asking}
			}
		}
		got(devs)
		return nil, errStillRunning
	}
	if s.devices != nil {
		return s.devices, nil
	}
	devs, err := s.Service.Devices(ctx, got)
	if s.listed++; s.leaveAfter > 0 && s.listed > s.leaveAfter && len(devs) > 0 {
		devs = devs[1:]
	}
	return devs, err
}

// List lists the made-up apps, their settings copied: what was read before
// an Apply does not change with it, as with a real device.
func (s *testService) List(ctx context.Context, serial string) ([]core.InstalledApp, error) {
	if serial == s.unlisted {
		return nil, errStillRunning
	}
	apps, err := s.Service.List(ctx, serial)
	for i := range apps {
		apps[i].Settings, apps[i].Sources = maps.Clone(apps[i].Settings), maps.Clone(apps[i].Sources)
	}
	if s.silent && len(apps) > 0 {
		apps[0] = core.InstalledApp{Package: apps[0].Package, Label: apps[0].Label, VersionName: apps[0].VersionName, Problem: "it stops when it starts"}
	}
	return apps, err
}

// obbBytes is the made-up expansion file's size: the real service counts
// that step in bytes, gigabytes for some apps, where the made-up one counts
// ten ticks.
const obbBytes = 2_147_483_648 + 123_456_789

// hold passes progress on until the pack is to be held, and says whether
// it was.
func (s *testService) hold(progress func(core.Step)) (func(core.Step), func() bool) {
	n, asked := 0, false
	return func(st core.Step) {
			n++
			if st.Name == "Installing" && s.asks != "" {
				// Asked at once, and nothing more is said until the answer.
				if asked = true; st.Done == 0 {
					progress(core.Step{Name: st.Name, Asks: s.asks})
				}
				return
			}
			if st.Name == "Copying expansion files" {
				st.Done, st.Total, st.Bytes = st.Done*obbBytes/st.Total, obbBytes, true
			}
			if s.holdAfter == 0 || n <= s.holdAfter {
				progress(st)
			}
		}, func() bool {
			return asked || s.holdAfter > 0 && n > s.holdAfter
		}
}

// Inspect describes the app file, changed as the test asks.
func (s *testService) Inspect(ctx context.Context, path string) (core.ApkInfo, error) {
	info, err := s.Service.Inspect(ctx, path)
	if err == nil && s.file != nil {
		s.file(&info)
	}
	return info, err
}

// described is a pack's result for the app file as Inspect describes it,
// with a line for what it does not carry, as the real service has one.
func (s *testService) described(res *core.PackResult) {
	if s.file == nil {
		return
	}
	s.file(&res.Info)
	if line := res.Info.LeftOut(); line != "" {
		res.Changes = append(res.Changes, line)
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
	s.described(&res)
	s.makeKey(ctx, &res)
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
	s.described(&res.Pack)
	if !opts.AsIs {
		s.makeKey(ctx, &res.Pack)
	}
	if err == nil {
		err = s.cut
	}
	return res, err
}

// makeKey says where the key was made with a computer's first pack, as the
// real service does.
func (s *testService) makeKey(ctx context.Context, res *core.PackResult) {
	if s.noKey {
		info, _ := s.Service.KeyInfo(ctx)
		res.NewKey, s.noKey = info.Path, false
	}
}

// Report says where the report would be, without writing it.
func (s *testService) Report(ctx context.Context, serial, pkg, outDir string) (string, error) {
	if msg, ok := s.Fail["Report"]; ok {
		return "", errors.New(msg)
	}
	return path.Join(outDir, "arm32on64-report-"+pkg+".zip"), nil
}

// KeyInfo is the made-up key, a new one once one was imported, or none.
func (s *testService) KeyInfo(ctx context.Context) (core.KeyInfo, error) {
	info, err := s.Service.KeyInfo(ctx)
	switch {
	case s.noKey:
		return core.KeyInfo{Path: info.Path}, err
	case s.imported:
		info.Fingerprint = "a7c0e2194b5d88f31c6a0e97d2b4f5061e8c3a9d7b2f40e6c1958d3a0f7e2b64"
		info.Created = time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	}
	return info, err
}

// ExportKey exports nothing.
func (s *testService) ExportKey(ctx context.Context, path, password string) error {
	if msg, ok := s.Fail["ExportKey"]; ok {
		return errors.New(msg)
	}
	return nil
}

// ImportKey takes a new made-up key.
func (s *testService) ImportKey(ctx context.Context, path, password string) (string, error) {
	if msg, ok := s.Fail["ImportKey"]; ok {
		return "", errors.New(msg)
	}
	old := ""
	if !s.noKey {
		old = "/home/user/.config/arm32on64/signing-key.pem.old"
	}
	s.imported, s.noKey = true, false
	return old, nil
}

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
	fs := &memFS{entries: map[string]fileEntry{}, homeDir: "/home/user", startDir: "/home/user/Downloads"}
	add := func(p string, dir bool, size int64, mod time.Time) {
		fs.entries[p] = fileEntry{name: path.Base(p), dir: dir, size: size, mod: mod}
	}
	add("/home", true, 0, time.Time{})
	add("/home/user", true, 0, time.Time{})
	add("/home/user/Downloads", true, 0, time.Time{})
	add("/home/user/Documents", true, 0, time.Time{})
	add("/home/user/.config", true, 0, time.Time{})
	add("/home/user/arm32on64-signing-key.json", false, 2_741, day(11, 30))
	add("/home/user/Downloads/old-builds", true, 0, time.Time{})
	add("/home/user/Downloads/screenshots", true, 0, time.Time{})
	add("/home/user/Downloads/.cache", true, 0, time.Time{})
	add("/home/user/Downloads/marble-run.apk", false, 87_412_736, day(12, 3))
	add("/home/user/Downloads/pixel-farm.apks", false, 412_091_392, day(11, 28))
	add("/home/user/Downloads/star-atlas-64.apk", false, 64_225_280, day(10, 14))
	add("/home/user/Downloads/survey-kit.xapk", false, 205_520_896, day(12, 8))
	add("/home/user/Downloads/tile-drift.apkm", false, 31_457_280, time.Date(2025, 6, 2, 10, 0, 0, 0, time.UTC))
	add("/home/user/Downloads/notes.pdf", false, 1_204_224, day(12, 1))
	add("/home/user/Downloads/readme.txt", false, 2_048, day(12, 1))
	add("/home/user/Downloads/old-builds/marble-run-1.7.apk", false, 80_000_000, time.Date(2025, 3, 9, 10, 0, 0, 0, time.UTC))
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
		if path.Dir(p) == dir && p != dir {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// stat describes a made-up path.
func (f *memFS) stat(p string) (fileEntry, error) {
	if e, ok := f.entries[path.Clean(p)]; ok {
		return e, nil
	}
	return fileEntry{}, errors.New("stat " + p + ": no such file or directory")
}

// home is the made-up home folder.
func (f *memFS) home() string { return f.homeDir }

// start is the made-up folder the command ran in.
func (f *memFS) start() string { return f.startDir }

// paths are forward slashes on every computer: the made-up folders are the
// same wherever the tests run, Windows included.
func (f *memFS) paths() pathRules { return slashPaths }

// slashPaths are the path rules of the made-up folders.
var slashPaths = pathRules{sep: "/", join: path.Join, dir: path.Dir, base: path.Base, clean: path.Clean, isAbs: path.IsAbs}
