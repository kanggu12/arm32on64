// Package live is the core.Service that does the real work: it reads and packs app files
// on this computer and talks to devices through adb.
package live

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
	"github.com/kanggu12/arm32on64/internal/runtime"
	"github.com/kanggu12/arm32on64/internal/sign"
)

// Options sets up the service.
type Options struct {
	Version    string // this tool's version, written into packed apps
	RuntimeDir string // a runtime bundle folder; "" for the one built in
	KeyPath    string // the signing key file; "" for the default place
}

// Service is the real service. Its zero value is not ready: use New.
type Service struct {
	opts Options

	mu      sync.Mutex
	adb     *adb.Client     // found on first use
	runtime *runtime.Bundle // loaded on first use
}

// New returns the service. Nothing is looked up until a method needs it, so a command
// that needs no adb works without one.
func New(o Options) *Service {
	if o.Version == "" {
		o.Version = "dev"
	}
	return &Service{opts: o}
}

// The service does everything core.Service asks.
var _ core.Service = (*Service)(nil)

// client returns the adb client, finding adb on first use.
func (s *Service) client() (*adb.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.adb == nil {
		c, err := adb.Find()
		if err != nil {
			return nil, err
		}
		s.adb = c
	}
	return s.adb, nil
}

// bundle returns the runtime bundle, loading it on first use.
func (s *Service) bundle() (*runtime.Bundle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runtime == nil {
		b, err := runtime.Load(s.opts.RuntimeDir)
		if err != nil {
			return nil, err
		}
		s.runtime = b
	}
	return s.runtime, nil
}

// keyPath returns where the signing key lives.
func (s *Service) keyPath() (string, error) {
	if s.opts.KeyPath != "" {
		return s.opts.KeyPath, nil
	}
	return sign.DefaultPath()
}

// key loads the signing key, making one on first use.
func (s *Service) key() (*sign.Key, error) {
	p, err := s.keyPath()
	if err != nil {
		return nil, err
	}
	k, _, err := sign.LoadOrCreate(p)
	return k, err
}

// Devices lists the devices adb sees.
func (s *Service) Devices(ctx context.Context) ([]core.Device, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	return c.Devices(ctx)
}

// Inspect reads an app file.
func (s *Service) Inspect(ctx context.Context, path string) (core.ApkInfo, error) {
	return apk.Inspect(path)
}

// Pack writes a packed copy of an app file.
func (s *Service) Pack(ctx context.Context, opts core.PackOptions, progress func(core.Step)) (core.PackResult, error) {
	res, err := s.pack(ctx, opts, progress, "")
	return res.PackResult, err
}

// pack packs with the runtime and key, keeping the signed APKs in workDir when given.
func (s *Service) pack(ctx context.Context, opts core.PackOptions, progress func(core.Step), workDir string) (pack.Result, error) {
	b, err := s.bundle()
	if err != nil {
		return pack.Result{}, err
	}
	k, err := s.key()
	if err != nil {
		return pack.Result{}, err
	}
	return pack.Pack(ctx, pack.Options{PackOptions: opts, Runtime: b, Key: k, Version: s.opts.Version,
		Progress: progress, WorkDir: workDir})
}

// device returns a device adb may talk to.
func (s *Service) device(ctx context.Context, c *adb.Client, serial string) (core.Device, error) {
	devices, err := c.Devices(ctx)
	if err != nil {
		return core.Device{}, err
	}
	for _, d := range devices {
		if d.Serial != serial {
			continue
		}
		switch d.State {
		case "device":
			return d, nil
		case "unauthorized":
			return d, fmt.Errorf("%s waits for USB debugging to be allowed: confirm the prompt on its screen", serial)
		default:
			return d, fmt.Errorf("%s is %s: reconnect it", serial, d.State)
		}
	}
	return core.Device{}, fmt.Errorf("no device %s: `arm32on64 devices` lists the devices adb sees", serial)
}

// hostABI picks the 64-bit ABI to pack for: the device's first of arm64-v8a and x86_64.
// An x86_64 emulator gets an x86_64 test build, which leaves the 32-bit folders out.
func hostABI(d core.Device) (string, error) {
	for _, abi := range d.ABIs {
		if abi == "arm64-v8a" || abi == "x86_64" {
			return abi, nil
		}
	}
	return "", fmt.Errorf("%s runs neither arm64-v8a nor x86_64 code (it runs %v)", d.Serial, d.ABIs)
}

// Install packs an app file and installs it with its expansion files.
func (s *Service) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	c, err := s.client()
	if err != nil {
		return core.InstallResult{}, err
	}
	d, err := s.device(ctx, c, serial)
	if err != nil {
		return core.InstallResult{}, err
	}
	if opts.HostABI == "" {
		if opts.HostABI, err = hostABI(d); err != nil {
			return core.InstallResult{}, err
		}
	}
	// The packed APKs as separate files, for the install; removed after.
	work, err := os.MkdirTemp("", "arm32on64-install-")
	if err != nil {
		return core.InstallResult{}, err
	}
	defer os.RemoveAll(work)
	// Without an output asked for, the packed file goes to the work folder too.
	if opts.Output == "" {
		info, err := apk.Inspect(opts.Input)
		if err != nil {
			return core.InstallResult{}, err
		}
		opts.Output = pack.DefaultOutput(filepath.Join(work, filepath.Base(opts.Input)), opts.HostABI, len(info.Splits) > 0)
	}
	res, err := s.pack(ctx, opts, progress, work)
	if err != nil {
		return core.InstallResult{}, err
	}
	pkg := res.Info.Package
	updated, err := c.Installed(ctx, serial, pkg)
	if err != nil {
		return core.InstallResult{}, err
	}
	step(progress, "Installing", 0, 1)
	if err := c.Install(ctx, serial, res.APKs); err != nil {
		return core.InstallResult{}, err
	}
	step(progress, "Installing", 1, 1)
	out := core.InstallResult{Pack: res.PackResult, Serial: serial, Updated: updated}
	// The output was the work folder's: it is gone after this, so it is not reported.
	if filepath.Dir(res.Output) == work {
		out.Pack.Output = ""
	}
	obbs, err := s.pushOBBs(ctx, c, serial, pkg, opts.Input, work, progress)
	out.OBBs = obbs
	return out, err
}

// step reports progress when someone listens.
func step(progress func(core.Step), name string, done, total int64) {
	if progress != nil {
		progress(core.Step{Name: name, Done: done, Total: total})
	}
}

// pushOBBs copies the app's expansion files to its folder, /sdcard/Android/obb/<package>/.
// Android 11 and later keep that folder from the shell, so the file goes through the
// app's bootstrap provider; older Android takes a plain copy.
func (s *Service) pushOBBs(ctx context.Context, c *adb.Client, serial, pkg, input, work string, progress func(core.Step)) ([]string, error) {
	in, err := apk.Open(input)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	if len(in.OBBs) == 0 {
		return nil, nil
	}
	var done []string
	for i, o := range in.OBBs {
		step(progress, "Copying expansion files", int64(i), int64(len(in.OBBs)))
		local := o.Path
		// One inside a bundle is unpacked first: adb copies files.
		if local == "" {
			local = filepath.Join(work, o.Name)
			if err := unpack(o, local); err != nil {
				return done, err
			}
		}
		if err := pushOBB(ctx, c, serial, pkg, local, o); err != nil {
			return done, err
		}
		if local != o.Path {
			os.Remove(local)
		}
		done = append(done, o.Name)
	}
	step(progress, "Copying expansion files", int64(len(in.OBBs)), int64(len(in.OBBs)))
	return done, nil
}

// pushOBB copies one expansion file, through the provider or, failing that, directly,
// and checks its size on the device when it can.
func pushOBB(ctx context.Context, c *adb.Client, serial, pkg, local string, o apk.OBB) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	base := "content://" + pkg + bootstrap.AuthoritySuffix
	out, viaProvider := c.ExecIn(ctx, serial, "content write --uri "+base+"/obb/"+o.Name, f)
	if viaProvider == nil {
		// exec-in reports no exit status, and may return before the device has written
		// the last bytes: the copy counts when the app lists the file with its whole
		// size, within a few seconds.
		for try := 0; try < 20; try++ {
			files, err := providerFiles(ctx, c, serial, base+"/obb")
			if err == nil && files[o.Name] == o.Size {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
		viaProvider = fmt.Errorf("the app did not take it: %s", strings.TrimSpace(out))
	}
	// Android 10 and older: the shell may write the folder itself.
	dir := "/sdcard/Android/obb/" + pkg
	if _, err := c.Shell(ctx, serial, "mkdir -p "+dir); err != nil {
		return fmt.Errorf("copying %s: the app did not take it (%v), and the shell may not write %s", o.Name, viaProvider, dir)
	}
	if err := c.Push(ctx, serial, local, dir+"/"+o.Name); err != nil {
		return fmt.Errorf("copying %s: %w", o.Name, err)
	}
	return nil
}

// providerFiles lists files through the bootstrap provider's query: name to size.
func providerFiles(ctx context.Context, c *adb.Client, serial, uri string) (map[string]int64, error) {
	out, err := c.Shell(ctx, serial, "content query --uri "+uri)
	if err != nil {
		return nil, err
	}
	files := map[string]int64{}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		// "Row: 0 name=<name>, size=<bytes>": the size comes last, so a name with ", " in
		// it is read whole.
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Row: ")
		if !ok {
			continue
		}
		_, rest, ok = strings.Cut(rest, " name=")
		if !ok {
			continue
		}
		i := strings.LastIndex(rest, ", size=")
		if i < 0 {
			continue
		}
		n, err := strconv.ParseInt(rest[i+len(", size="):], 10, 64)
		if err != nil {
			continue
		}
		files[rest[:i]] = n
	}
	if strings.Contains(out, "Exception") || strings.Contains(out, "Error while") {
		return files, fmt.Errorf("%s", firstLine(out))
	}
	return files, nil
}

// firstLine is the first line of text.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// unpack writes an expansion file from a bundle to a local file.
func unpack(o apk.OBB, path string) error {
	rc, err := o.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.ReadFrom(rc); err != nil {
		f.Close()
		return fmt.Errorf("unpacking %s: %w", o.Name, err)
	}
	return f.Close()
}

// Start opens an app's launcher activity.
func (s *Service) Start(ctx context.Context, serial, pkg string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	return c.Start(ctx, serial, pkg)
}

// KeyInfo describes the signing key, without making one.
func (s *Service) KeyInfo(ctx context.Context) (core.KeyInfo, error) {
	p, err := s.keyPath()
	if err != nil {
		return core.KeyInfo{}, err
	}
	info := core.KeyInfo{Path: p}
	st, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return info, nil
	}
	if err != nil {
		return info, err
	}
	k, _, err := sign.LoadOrCreate(p)
	if err != nil {
		return info, err
	}
	info.Exists = true
	info.Fingerprint = k.Fingerprint()
	info.Algorithm = fmt.Sprintf("RSA %d", k.Private.N.BitLen())
	// The file's time: when the key was made or imported.
	info.Created = st.ModTime().UTC().Truncate(time.Second)
	return info, nil
}

// ExportKey writes the key, sealed with a password. A key is made first if there is none,
// so that it can be kept before the first app is packed.
func (s *Service) ExportKey(ctx context.Context, path, password string) error {
	k, err := s.key()
	if err != nil {
		return err
	}
	return k.Export(path, password)
}

// ImportKey makes the exported key at path this computer's key.
func (s *Service) ImportKey(ctx context.Context, path, password string) error {
	dest, err := s.keyPath()
	if err != nil {
		return err
	}
	_, err = sign.Import(path, password, dest)
	return err
}
