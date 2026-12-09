package apk

import (
	"bytes"
	"image"
	"image/png"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"

	"github.com/kanggu12/arm32on64/internal/arsc"
	"github.com/kanggu12/arm32on64/internal/core"
)

// iconSize is the largest icon Inspect returns, in pixels: plenty for a terminal or a
// list, and small enough to pass around.
const iconSize = 192

// Info says what the app file is, as core.ApkInfo.
func (in *Input) Info() core.ApkInfo {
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
	info.Packed, _ = in.Packed()
	// A packed app's arm64-v8a code is the runtime packing added, not the app's own.
	if info.Packed {
		info.Has64 = false
	}
	if in.Bundle {
		for _, a := range in.APKs {
			info.Splits = append(info.Splits, a.Name)
		}
	}
	for _, o := range in.OBBs {
		info.OBBs = append(info.OBBs, o.Name)
	}
	tables := in.tables()
	info.Label = base.Info.Label
	if info.Label == "" && base.Info.LabelRef != 0 {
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
	var out []*arsc.Table
	for _, a := range in.APKs {
		e := find(a.Zip, "resources.arsc")
		if e == nil {
			continue
		}
		data, err := readEntry(e, 64<<20)
		if err != nil {
			continue
		}
		if t, err := arsc.Parse(data); err == nil {
			out = append(out, t)
		}
	}
	return out
}

// icon returns the launcher icon as PNG: the densest bitmap there is, shrunk to iconSize.
// Adaptive icons are drawings in XML; their bitmap fallbacks are used, and an app with
// only an XML icon has no icon here.
func (in *Input) icon(tables []*arsc.Table) []byte {
	base := in.Base().Info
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
	bestDensity := -1
	var best image.Image
	for _, c := range candidates {
		name := strings.ToLower(c.String)
		if !strings.HasSuffix(name, ".png") && !strings.HasSuffix(name, ".webp") {
			continue
		}
		d := int(c.Config.Density)
		if c.Config.Density == arsc.DensityNone || c.Config.Density == arsc.DensityAny {
			d = 0
		}
		if d <= bestDensity {
			continue
		}
		data, err := in.ReadFile(c.String, 8<<20)
		if err != nil {
			continue
		}
		var img image.Image
		if strings.HasSuffix(name, ".webp") {
			img, err = webp.Decode(bytes.NewReader(data))
		} else {
			img, err = png.Decode(bytes.NewReader(data))
		}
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
		draw.CatmullRom.Scale(dst, dst.Bounds(), best, b, draw.Src, nil)
		best = dst
	}
	var out bytes.Buffer
	if err := png.Encode(&out, best); err != nil {
		return nil
	}
	return out.Bytes()
}

// Inspect opens an app file and says what it is.
func Inspect(file string) (core.ApkInfo, error) {
	in, err := Open(file)
	if err != nil {
		return core.ApkInfo{}, err
	}
	defer in.Close()
	return in.Info(), nil
}
