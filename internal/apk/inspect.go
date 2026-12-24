package apk

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"

	"github.com/kanggu12/arm32on64/internal/arsc"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// iconSize is the largest icon Inspect returns, in pixels: plenty for a terminal or a
// list, and small enough to pass around.
const iconSize = 192

// iconMost is the most pixels a side of an icon that is read: launchers show 192 at the most, and apps carry 1024 at the
// most for stores. A picture larger than this is not an icon.
const iconMost = 4096

// Info says what the app file is, as core.ApkInfo. It is worked out once: the icon alone
// is a picture to read, shrink and write, and a pack asks for the app's name several times.
// Its lists are shared: whoever changes one copies it first.
func (in *Input) Info() core.ApkInfo {
	if in.info == nil {
		info := in.describe()
		in.info = &info
	}
	return *in.info
}

// describe works Info out.
func (in *Input) describe() core.ApkInfo {
	// The base APK holds the manifest that names the app; splits only add to it.
	base := in.Base()
	info := core.ApkInfo{
		Path:        in.Path,
		Package:     base.Info.Package,
		VersionName: base.Info.VersionName,
		VersionCode: base.Info.VersionCode,
		MinSDK:      base.Info.MinSDK,
		TargetSDK:   base.Info.TargetSDK,
		ABIs:        in.ABIs(),
		Has64:       in.HasABI("arm64-v8a"),
		Engine:      in.Engine(),
		SizeBytes:   in.Size(),
	}
	info.Packed, info.PackedBy = in.Packed()
	info.Backup = in.Backup
	info.Partial = in.Partial()
	// A packed app's arm64-v8a code is the runtime packing added, not the app's own.
	if info.Packed {
		info.Has64 = false
	}
	// The parts of a bundle by their names inside it, as a person unpacking it sees them.
	if in.Bundle {
		for _, a := range in.APKs {
			info.Splits = append(info.Splits, a.Name)
		}
	}
	for _, o := range in.OBBs {
		info.OBBs = append(info.OBBs, o.Name)
	}
	info.NotCarried = in.NotCarried
	tables := in.tables()
	// A name written in the manifest, or the one its resource reference points at.
	info.Label = base.Info.Label
	if info.Label == "" && base.Info.LabelRef != 0 {
		// The first table that has it: the base's, or a language split's.
		for _, t := range tables {
			if s, ok := t.String(base.Info.LabelRef); ok && s != "" {
				info.Label = s
				break
			}
		}
	}
	// No name at all: the package name is what Android shows then.
	if info.Label == "" {
		info.Label = info.Package
	}
	info.IconPNG = in.icon(tables)
	return info
}

// tables parses the resource table of every APK that has one: density splits carry
// their own.
func (in *Input) tables() []*arsc.Table {
	// Read once: an app on a phone comes over adb.
	if in.parsed != nil {
		return in.parsed
	}
	out := []*arsc.Table{}
	for _, a := range in.APKs {
		e := zipx.Find(a.Zip, "resources.arsc")
		// A split with only code or libraries has no table.
		if e == nil {
			continue
		}
		// A limit: a table larger than any real app's is not read into memory.
		data, err := zipx.ReadAll(e, 64<<20)
		// A table that cannot be read costs the name and icon, not the inspection.
		if err != nil {
			continue
		}
		if t, err := arsc.Parse(data); err == nil {
			out = append(out, t)
		}
	}
	in.parsed = out
	return out
}

// icon returns the launcher icon as PNG: the densest bitmap there is, shrunk to iconSize.
// Adaptive icons are drawings in XML; their bitmap fallbacks are used, and an app with
// only an XML icon has no icon here.
func (in *Input) icon(tables []*arsc.Table) []byte {
	base := in.Base().Info
	// Every file the icon resource names, across densities and splits.
	var candidates []arsc.Value
	for _, ref := range []uint32{base.IconRef, base.RoundIcon} {
		if ref == 0 {
			continue
		}
		for _, t := range tables {
			candidates = append(candidates, t.Files(ref)...)
		}
		// The round icon only when the square one gave nothing.
		if len(candidates) > 0 {
			break
		}
	}
	// The densest bitmap wins: it shrinks better than a small one grows.
	bestDensity := -1
	var best image.Image
	for _, c := range candidates {
		// Bitmaps only: an XML drawing would need Android to draw it.
		name := strings.ToLower(c.String)
		if !strings.HasSuffix(name, ".png") && !strings.HasSuffix(name, ".webp") {
			continue
		}
		// No density or any density: the least wanted, as Android ranks them.
		d := int(c.Config.Density)
		if c.Config.Density == arsc.DensityNone || c.Config.Density == arsc.DensityAny {
			d = 0
		}
		if d <= bestDensity {
			continue
		}
		// An icon larger than 8 MiB is not an icon.
		data, err := in.ReadFile(c.String, 8<<20)
		if err != nil {
			continue
		}
		decode, size := png.Decode, png.DecodeConfig
		if strings.HasSuffix(name, ".webp") {
			decode, size = webp.Decode, webp.DecodeConfig
		}
		// The picture's size first: a few MB of PNG can say 40000 pixels a side, which take gigabytes once decoded.
		if c, err := size(bytes.NewReader(data)); err != nil || c.Width > iconMost || c.Height > iconMost {
			continue
		}
		img, err := decode(bytes.NewReader(data))
		if err != nil {
			continue
		}
		best, bestDensity = img, d
	}
	if best == nil {
		return nil
	}
	// Larger icons shrink to iconSize; smaller ones stay as they are.
	b := best.Bounds()
	if b.Dx() > iconSize || b.Dy() > iconSize {
		w, h := iconSize, iconSize*b.Dy()/b.Dx()
		if b.Dy() > b.Dx() {
			w, h = iconSize*b.Dx()/b.Dy(), iconSize
		}
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		// Catmull-Rom keeps edges sharp when shrinking, where bilinear blurs them.
		draw.CatmullRom.Scale(dst, dst.Bounds(), best, b, draw.Src, nil)
		best = dst
	}
	// PNG whatever it was: every terminal and toolkit reads it.
	var out bytes.Buffer
	if err := png.Encode(&out, best); err != nil {
		return nil
	}
	return out.Bytes()
}

// Inspect opens an app file and says what it is, all but whether it needs Vulkan (InspectWithVulkan): for what reads an
// app file to check it, such as packing that reads what it wrote, and a backup's app.
func Inspect(file string) (core.ApkInfo, error) { return inspect(file, false) }

// InspectWithVulkan is Inspect with whether the app's 32-bit code needs Vulkan, as packing will find it, for those who show
// it: its 32-bit libraries are read for it.
func InspectWithVulkan(file string) (core.ApkInfo, error) { return inspect(file, true) }

// inspect is Inspect, with Vulkan or without.
func inspect(file string, vulkan bool) (core.ApkInfo, error) {
	in, err := Open(file)
	// A backup of the data alone is no app file, and says as much of the app as it knows.
	var data *DataOnlyError
	if errors.As(err, &data) {
		s := data.Saved
		return core.ApkInfo{Path: file, Package: s.Package, Label: s.Label, VersionName: s.VersionName, VersionCode: s.VersionCode,
			SizeBytes: s.Bytes, Backup: &s}, nil
	}
	if err != nil {
		return core.ApkInfo{}, err
	}
	// The file stays open while Info reads entries from it, and no longer.
	defer in.Close()
	info := in.Info()
	if !vulkan {
		return info, nil
	}
	if info.Vulkan, err = in.Vulkan(); err != nil {
		return core.ApkInfo{}, Damaged(file, err)
	}
	return info, nil
}
