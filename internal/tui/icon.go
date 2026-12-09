package tui

import (
	"bytes"
	"image"
	"image/color"
	// The decoders an app's launcher icon may come in.
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"charm.land/lipgloss/v2"
)

// iconPixels is the side of an app's icon as the screen draws it, in
// pixels: 16 across, which is 16 cells, and 16 down, which is 8 rows.
const iconPixels = 16

// icon draws an app's launcher icon in half blocks, two pixels to a cell,
// iconPixels on a side, or returns nothing when there is no colour to draw
// it with or the icon cannot be read.
func (t theme) icon(data []byte) []string {
	if len(data) == 0 || t.plain || markSet == MarksASCII {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	px := shrink(img, iconPixels)
	out := make([]string, 0, iconPixels/2)
	for y := 0; y+1 < iconPixels; y += 2 {
		var b strings.Builder
		for x := 0; x < iconPixels; x++ {
			hi, lo := px[y][x], px[y+1][x]
			switch {
			case hi == nil && lo == nil:
				b.WriteByte(' ')
			case lo == nil:
				b.WriteString(fg(hi).Render("▀"))
			case hi == nil:
				b.WriteString(fg(lo).Render("▄"))
			default:
				b.WriteString(lipgloss.NewStyle().Foreground(hi).Background(lo).Render("▀"))
			}
		}
		out = append(out, b.String())
	}
	return out
}

// shrink averages an image down to n×n pixels, each the mean of the source
// pixels it covers, weighted by their opacity; a pixel mostly transparent
// is nil, so the terminal's own background shows there.
func shrink(img image.Image, n int) [][]color.Color {
	b := img.Bounds()
	out := make([][]color.Color, n)
	for y := 0; y < n; y++ {
		out[y] = make([]color.Color, n)
		for x := 0; x < n; x++ {
			// The source rectangle this pixel covers.
			x0, x1 := b.Min.X+x*b.Dx()/n, b.Min.X+(x+1)*b.Dx()/n
			y0, y1 := b.Min.Y+y*b.Dy()/n, b.Min.Y+(y+1)*b.Dy()/n
			var r, g, bl, a, count float64
			for sy := y0; sy < max(y1, y0+1); sy++ {
				for sx := x0; sx < max(x1, x0+1); sx++ {
					cr, cg, cb, ca := img.At(sx, sy).RGBA()
					// Premultiplied already: summing weights by opacity.
					r, g, bl, a = r+float64(cr), g+float64(cg), bl+float64(cb), a+float64(ca)
					count++
				}
			}
			// Less than half opaque reads as the background.
			if count == 0 || a/count < 0x8000 {
				continue
			}
			// Un-premultiply the mean to a solid colour.
			out[y][x] = color.RGBA{uint8(r / a * 255), uint8(g / a * 255), uint8(bl / a * 255), 255}
		}
	}
	return out
}
