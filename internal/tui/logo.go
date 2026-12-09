package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// logoPixels is the mark: a 32-bit register riding on a 64-bit one. The
// tile "t" is half as wide as the slab "s" under it and sits over its low
// half, drawn on the right as register diagrams draw bit 0, in the brand's
// colour; the slab is in ink; two rows of nothing keep the layers apart.
// Two square pixels stack in a terminal cell, which is about twice as tall
// as it is wide, so 8×8 pixels draw as 8 cells by 4 rows, the size of the
// family's marks; each layer is a lower half block over an upper one, never
// a full block, so the layers stay light.
var logoPixels = []string{
	"........",
	"....tttt",
	"....tttt",
	"........",
	"........",
	"ssssssss",
	"ssssssss",
	"........",
}

// logoASCII is the mark for a console that draws blocks two cells wide:
// one character a cell, the same size.
var logoASCII = []string{
	"    ####",
	"        ",
	"########",
	"        ",
}

// logoWidth and logoHeight are the mark's size in cells.
const (
	logoWidth  = 8
	logoHeight = 4
)

// logo draws the mark in half blocks: the upper pixel of a cell as the
// character, the lower one as its background where both are drawn.
func (t theme) logo() []string {
	// paint is a pixel's style; a pixel of nothing has none.
	paint := func(p byte) lipgloss.Style {
		switch p {
		case 't':
			return fg(t.brand)
		case 's':
			return fg(t.ink)
		}
		return lipgloss.NewStyle()
	}
	if markSet == MarksASCII {
		out := make([]string, len(logoASCII))
		for i, l := range logoASCII {
			// The tile's row in the brand, the slab's in ink.
			p := byte('t')
			if i > 0 {
				p = 's'
			}
			out[i] = strings.ReplaceAll(l, "#", paint(p).Render("#"))
		}
		return out
	}
	out := make([]string, 0, logoHeight)
	for y := 0; y+1 < len(logoPixels); y += 2 {
		var b strings.Builder
		for x := 0; x < len(logoPixels[y]); x++ {
			hi, lo := logoPixels[y][x], logoPixels[y+1][x]
			switch {
			case hi == '.' && lo == '.':
				b.WriteByte(' ')
			case lo == '.':
				b.WriteString(paint(hi).Render("▀"))
			case hi == '.':
				b.WriteString(paint(lo).Render("▄"))
			case hi == lo:
				b.WriteString(paint(hi).Render("█"))
			default:
				// Two layers in one cell: never in this mark, which keeps a
				// row between them, but drawn right if it ever is.
				b.WriteString(paint(hi).Background(t.ink).Render("▀"))
			}
		}
		out = append(out, b.String())
	}
	return out
}

// chipWidth is the header mark's width in cells.
const chipWidth = 4

// chip is the mark in one row for the header: the slab as the lower half
// of four cells, the tile as the upper half of two of them. At rest the
// tile sits on the right, as in the mark; while something runs, turn moves
// it along the slab, so the mark only moves when there is work.
func (t theme) chip(turn int) string {
	// at is the first of the tile's two cells: 2 at rest, then 1, 0, 1, 2.
	at := 2
	if turn > 0 {
		at = []int{2, 1, 0, 1}[turn%4]
	}
	if markSet == MarksASCII {
		// One character a cell: the slab low, the tile high.
		cells := []byte("____")
		cells[at], cells[at+1] = '#', '#'
		return fg(t.brand).Render(string(cells))
	}
	if t.plain {
		// No colour: the tile's cells as upper blocks, the slab's as lower
		// ones, a step that still reads as one layer above another.
		cells := []string{"▄", "▄", "▄", "▄"}
		cells[at], cells[at+1] = "▀", "▀"
		return strings.Join(cells, "")
	}
	var b strings.Builder
	for i := 0; i < chipWidth; i++ {
		if i == at || i == at+1 {
			// The tile on the slab: brand above, ink below.
			b.WriteString(lipgloss.NewStyle().Foreground(t.brand).Background(t.ink).Render("▀"))
		} else {
			b.WriteString(fg(t.ink).Render("▄"))
		}
	}
	return b.String()
}

// wordmark is the name as the mark writes it, all bold: "arm" in ink, "32"
// in the brand's colour, the quiet "on", and "64" in ink, so the name
// itself is the two layers.
func (t theme) wordmark() string {
	return bold(t.ink).Render("arm") + bold(t.brand).Render("32") + bold(t.muted).Render("on") + bold(t.ink).Render("64")
}

// brandLine is the wordmark with this build's version beside it, in ink:
// the way every screen names what runs.
func (t theme) brandLine(version string) string {
	return t.wordmark() + "  " + fg(t.ink).Render(version)
}

// logoBlock is the mark with up to logoHeight lines of text beside it,
// starting level with its tile.
func (t theme) logoBlock(text ...string) []string {
	mark := t.logo()
	out := make([]string, len(mark))
	for i, m := range mark {
		out[i] = m
		if i < len(text) && text[i] != "" {
			out[i] += "   " + text[i]
		}
	}
	return out
}
