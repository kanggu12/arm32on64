package live

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
)

// Refresh gives a packed app on a device this version's runtime: its APKs come from the device, are packed again and
// installed over the app, which keeps its data and settings.
func (s *Service) Refresh(ctx context.Context, serial, pkg string, settings core.Settings, progress func(core.Step)) (core.InstallResult, error) {
	settings, err := settings.Validate()
	if err != nil {
		return core.InstallResult{}, err
	}
	c, d, err := s.ready(ctx, serial)
	if err != nil {
		return core.InstallResult{}, err
	}
	there, err := c.Installed(ctx, serial, pkg)
	if err != nil {
		return core.InstallResult{}, err
	}
	if !there {
		return core.InstallResult{}, fmt.Errorf("%s is not installed on %s", pkg, serial)
	}
	packed, err := packedPackages(ctx, c, serial)
	if err != nil {
		return core.InstallResult{}, err
	}
	if !contains(packed, pkg) {
		return core.InstallResult{}, fmt.Errorf("%s on %s was not packed by arm32on64: `arm32on64 move` takes the original app and its data to another phone", pkg, serial)
	}
	host, err := hostABI(d)
	if err != nil {
		return core.InstallResult{}, err
	}
	work, err := tempFolder()
	if err != nil {
		return core.InstallResult{}, err
	}
	defer os.RemoveAll(work)
	apks, err := c.APKs(ctx, serial, pkg)
	if err != nil {
		return core.InstallResult{}, err
	}
	var total, sent int64
	for _, f := range apks {
		total += f.Size
	}
	var files []string
	for i, f := range apks {
		// A folder for each, as their names are the app's and stay.
		local := filepath.Join(work, "app", strconv.Itoa(i)+"-"+filepath.Base(filepath.FromSlash(f.Path)))
		if err := os.MkdirAll(filepath.Dir(local), 0o700); err != nil {
			return core.InstallResult{}, apk.TempRoom(err)
		}
		before := sent
		if err := c.ReadFile(ctx, serial, d.SDK, f, work, func(r io.Reader) error {
			out, err := os.Create(local)
			if err != nil {
				return err
			}
			defer out.Close()
			if _, err := io.Copy(out, &counter{r: r, report: func(n int64) {
				if progress != nil {
					progress(core.Step{Name: "Reading", Done: before + n, Total: total, Bytes: true})
				}
			}}); err != nil {
				return err
			}
			return out.Close()
		}); err != nil {
			return core.InstallResult{}, fmt.Errorf("reading %s on %s: %w", pkg, serial, apk.TempRoom(err))
		}
		sent += f.Size
		files = append(files, local)
	}
	in, err := apk.OpenAPKs(pkg, files)
	if err != nil {
		return core.InstallResult{}, err
	}
	defer in.Close()
	signed := filepath.Join(work, "packed")
	if err := os.Mkdir(signed, 0o700); err != nil {
		return core.InstallResult{}, apk.TempRoom(err)
	}
	// Signed as the APKs read from the device are, with the key's own certificate or the app's: they are what is installed.
	// The shared one only where they are signed by the key in it, their signature checked as Android checks it.
	how := signing{cert: pack.CertOwn, fromPhone: true}
	k, err := s.keyThere()
	if err != nil {
		return core.InstallResult{}, err
	}
	if signer, err := in.Signer(ctx); ctx.Err() != nil {
		return core.InstallResult{}, ctx.Err()
	} else if err == nil && k != nil && len(signer.Certs) == 1 && k.Shared(signer.Certs[0]) {
		how = signing{cert: pack.CertShared, why: "the app on " + serial + " has it", fromPhone: true}
	}
	res, err := s.pack(ctx, core.PackOptions{Input: pkg, HostABI: host, Settings: settings}, in, progress, signed, how)
	failed := core.InstallResult{Pack: core.PackResult{NewKey: res.NewKey}}
	if err != nil {
		return failed, err
	}
	step(progress, "Installing", 0, 0)
	if err := installTelling(ctx, c, serial, res.APKs, true, progress); err != nil {
		return failed, takenProvider(ctx, c, serial, pkg, otherKey(ctx, c, serial, pkg, err))
	}
	step(progress, "Installing", 1, 1)
	// The expansion files are the device's, and stay.
	return core.InstallResult{Pack: res.PackResult, Serial: serial, Updated: true, Shadowed: shadowed(ctx, c, serial, pkg, settings, true)}, nil
}
