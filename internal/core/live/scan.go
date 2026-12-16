package live

import (
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/version"
)

// Scan finds the apps on a device that have 32-bit ARM code only, and the packed ones, with what a backup of each gets.
func (s *Service) Scan(ctx context.Context, serial string, progress func(core.Step)) ([]core.PhoneApp, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.device(ctx, c, serial)
	if err != nil {
		return nil, err
	}
	step(progress, "Reading the apps", 0, 0)
	pkgs, err := c.PackageInfos(ctx, serial)
	if err != nil {
		return nil, err
	}
	packed, err := packedPackages(ctx, c, serial)
	if err != nil {
		return nil, err
	}
	// The package manager knows which code it runs an app with: one with 64-bit code runs with that on a phone that has it.
	pkgs = slices.DeleteFunc(pkgs, func(p adb.Package) bool {
		return p.System || p.ABI != adb.AnyABI && !strings.HasPrefix(p.ABI, "armeabi") && !slices.Contains(packed, p.Name)
	})
	tops, err := topFolders(ctx, c, serial)
	if err != nil {
		return nil, err
	}
	user := c.User(ctx, serial)
	apps, errs := make([]*core.PhoneApp, len(pkgs)), make([]error, len(pkgs))
	next := make(chan int)
	var readers sync.WaitGroup
	var done atomic.Int64
	// One question to the device at a time would leave most of its cores idle.
	for range min(readAtOnce, len(pkgs)) {
		readers.Go(func() {
			for i := range next {
				apps[i], errs[i] = readPhoneApp(ctx, c, d, pkgs[i], user, tops)
				step(progress, "Reading the apps", done.Add(1), int64(len(pkgs)))
			}
		})
	}
	for i := range pkgs {
		next <- i
	}
	close(next)
	readers.Wait()
	out := []core.PhoneApp{}
	for i, a := range apps {
		// The device gone, or the person stopped it: there is no list. One app that cannot be read hides no other.
		if err := errs[i]; err != nil && (adb.Lost(err) || ctx.Err() != nil) {
			return nil, err
		}
		if a != nil {
			out = append(out, *a)
		}
	}
	// By name, as a person looks for an app.
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].App.Label) < strings.ToLower(out[j].App.Label) })
	return out, nil
}

// readPhoneApp reads what an app on a device is from its APKs there. It is nil for an app that has 64-bit code too, which
// a device without it does not say.
func readPhoneApp(ctx context.Context, c *adb.Client, d core.Device, p adb.Package, user int, tops []string) (*core.PhoneApp, error) {
	a := &core.PhoneApp{Data: dataAccess(d, p, user), Folders: ownFolders(p.Name, tops)}
	info, rules, err := phoneAPKs(ctx, c, d, p)
	if err != nil {
		if ctx.Err() != nil || adb.Lost(err) {
			return nil, err
		}
		// Known by what the package manager says: the app is there, and its backup reads it whole.
		info = core.ApkInfo{Package: p.Name, Label: p.Name, VersionName: p.VersionName, VersionCode: p.VersionCode, TargetSDK: p.TargetSDK,
			ABIs: []string{p.ABI}}
		if p.ABI == adb.AnyABI {
			info.ABIs = []string{"armeabi"}
		}
	}
	if verdict, _ := info.Verdict(); verdict != core.NeedsPacking && verdict != core.PackedBefore {
		return nil, nil
	}
	switch {
	case info.Packed && version.Newer(dataSince, info.PackedBy):
		a.Data = core.DataRefresh
	case info.Packed:
		a.Data = core.DataAll
	case a.Data == core.DataAll && rules.None:
		a.Data = core.DataShared
	case a.Data == core.DataAll && len(rules.Only)+len(rules.Not) > 0:
		a.Data = core.DataPart
	}
	a.App = info
	return a, nil
}

// dataSince is the first version whose packed apps hand out their data, and the builds that led to it.
const dataSince = "0.3.0-dev"

// phoneAPKs describes an app from its APKs on the device, of which it reads the parts it needs, and says what it lets
// Android back up there.
func phoneAPKs(ctx context.Context, c *adb.Client, d core.Device, p adb.Package) (core.ApkInfo, apk.BackupRules, error) {
	files, err := c.APKs(ctx, d.Serial, p.Name)
	if err != nil {
		return core.ApkInfo{}, apk.BackupRules{}, err
	}
	var parts []apk.Part
	for _, f := range files {
		parts = append(parts, apk.Part{Name: path.Base(f.Path), R: c.OpenFile(ctx, d.Serial, d.SDK, f), Size: f.Size})
	}
	in, err := apk.OpenParts(p.Name, parts)
	if err != nil {
		return core.ApkInfo{}, apk.BackupRules{}, err
	}
	defer in.Close()
	info := in.Info()
	// Where it is on the device is nobody's to open.
	info.Path = ""
	return info, in.BackupRules(d.SDK), nil
}

// dataAccess says what Android's backup has of an app that is not packed. Android 12 and later leave the data of an app
// made for them out of it, and adb asks for the first user's alone.
func dataAccess(d core.Device, p adb.Package, user int) core.DataAccess {
	if user != 0 || !p.Backup || d.SDK >= 31 && p.TargetSDK >= 31 {
		return core.DataShared
	}
	return core.DataAll
}

// mediaDir is where Android has a folder for each app in the shared storage, for what others may see of it. Unlike the ones
// in Android/data, adb reads and writes it on every version, and no backup of Android's has it.
const mediaDir = "Android/media/"

// topFolders lists the folders at the top of the device's shared storage, and the ones in mediaDir.
func topFolders(ctx context.Context, c *adb.Client, serial string) ([]string, error) {
	// A slash follows each folder's name, and one more in front tells them from what the shell says of a failure.
	out, err := c.Shell(ctx, serial, "cd "+c.Storage(ctx, serial)+"/ && for f in * .* "+mediaDir+"*; do [ -d \"$f\" ] && echo \"/$f/\"; done; true")
	if err != nil {
		if ctx.Err() != nil || adb.Lost(err) {
			return nil, err
		}
		// A device without one.
		return nil, nil
	}
	var tops []string
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		name, ok := strings.CutPrefix(line, "/")
		if name = strings.TrimSuffix(name, "/"); ok && name != "" && name != "." && name != ".." {
			tops = append(tops, name)
		}
	}
	return tops, nil
}

// ownFolders are the ones of these folders of the shared storage that are an app's by their name: its package name.
func ownFolders(pkg string, tops []string) []string {
	var out []string
	for _, t := range tops {
		if strings.EqualFold(strings.TrimPrefix(strings.TrimPrefix(t, mediaDir), "."), pkg) {
			out = append(out, t)
		}
	}
	return out
}

// sharedFolder checks the name of a folder of the shared storage that a person gives, and returns it in its plain form.
func sharedFolder(name string) (string, error) {
	// As a path on the phone, whatever slashes this computer writes.
	clean := path.Clean(strings.Trim(strings.ReplaceAll(name, `\`, "/"), "/"))
	// The whole path too, as a file manager on the phone shows it.
	for _, top := range []string{"sdcard/", "storage/emulated/0/"} {
		clean = strings.TrimPrefix(clean, top)
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean == "sdcard" {
		return "", fmt.Errorf("%q is not a folder of the phone's shared storage: give its name there, such as games/example", name)
	}
	if first, _, _ := strings.Cut(clean, "/"); strings.EqualFold(first, "Android") && !strings.HasPrefix(clean, mediaDir) {
		return "", fmt.Errorf("%s comes along by itself, as far as Android lets it be read: leave it out", clean)
	}
	return clean, nil
}
