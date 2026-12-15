// Package tui is the terminal interface: a home screen of the connected
// devices and the apps packed on them, a wizard that packs an app file and
// installs it, the settings of one packed app, and the signing key. Every
// action goes through core.Service, the same as the command line's.
package tui

import (
	"image/color"
	"os"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// category is what a colour means to the person looking. Surfaces stay
// neutral grey; colour is only ever one of these, or the brand's own.
type category int

const (
	// catNative: runs 32-bit code itself, or a step that is done.
	catNative category = iota
	// catNeeds: needs arm32on64 for 32-bit apps, or a packed app; the
	// brand's colour, since it is what the tool is for, not a warning.
	catNeeds
	// catWarn: worth a second look, such as a device that waits for the
	// person to allow USB debugging.
	catWarn
	// catFail: something failed or cannot be done.
	catFail
	// catOff: nothing to say about it, such as an offline device.
	catOff
)

// theme is one set of colours, for a dark or a light terminal.
type theme struct {
	// dark is the background the colours are chosen for.
	dark bool
	// plain is set when NO_COLOR asks for no colour, and on a terminal with
	// too few to tell the surfaces apart: what a colour would say is said by
	// a mark, a word or reverse video instead.
	plain bool
	// ink and muted are the two text levels; faint is for separators,
	// quieter than muted yet still read; rule draws the lines.
	ink, muted, faint, rule color.Color
	// brand is the tool's own colour: the logo's tile, the chosen item,
	// what needs arm32on64, and work under way.
	brand color.Color
	// cat holds the colour of each category.
	cat map[category]color.Color
	// selected is the background of the selected row and of the wizard's
	// panel; tile is one level above it, for settings tiles; sheet is a
	// docked sheet's, which stands on the terminal's own background; key is
	// the keycaps' and the sunken text fields'; track the empty part of a
	// bar.
	selected, tile, sheet, key, track color.Color
}

// noColor reports whether NO_COLOR, the convention for turning colour off
// everywhere, is set.
func noColor() bool { return os.Getenv("NO_COLOR") != "" }

// tooFew reports whether a terminal's colours are too few for the theme.
// Its greys are a shade apart: at 16 colours a key and its cap, or the
// selected row and the background, come out as one.
func tooFew(p colorprofile.Profile) bool { return p < colorprofile.ANSI256 }

// newTheme returns the theme for a dark or a light background, or the plain
// one without colour. Every colour words are written in reads at 4.5:1 or
// more on the background, on the selected row and on a tile; faint, for
// separators and hints, on the first two (measure_test.go measures them).
func newTheme(dark, plain bool) theme {
	if plain {
		// Not one colour, so that a terminal with 16 draws no nearest ones
		// either, and no surfaces: a selected row is drawn in reverse video
		// (selectRow), the empty part of a bar in dots.
		none := color.Color(lipgloss.NoColor{})
		return theme{dark: dark, plain: true, ink: none, muted: none, faint: none, rule: none, brand: none,
			cat: map[category]color.Color{catNative: none, catNeeds: none, catWarn: none, catFail: none, catOff: none}}
	}
	// ld picks the light or the dark value of a pair.
	ld := lipgloss.LightDark(dark)
	// The brand: an azure no other tool of the family uses as its own.
	brand := ld(lipgloss.Color("#0A62BF"), lipgloss.Color("#62B0FF"))
	return theme{
		dark:  dark,
		ink:   ld(lipgloss.Color("#15171A"), lipgloss.Color("#E6E8EB")),
		muted: ld(lipgloss.Color("#555C66"), lipgloss.Color("#9CA3AD")),
		faint: ld(lipgloss.Color("#676E78"), lipgloss.Color("#828A95")),
		rule:  ld(lipgloss.Color("#D9DDE2"), lipgloss.Color("#30353C")),
		brand: brand,
		cat: map[category]color.Color{
			catNative: ld(lipgloss.Color("#187A43"), lipgloss.Color("#5CD68A")),
			catNeeds:  brand,
			catWarn:   ld(lipgloss.Color("#975006"), lipgloss.Color("#F2B24C")),
			catFail:   ld(lipgloss.Color("#BF2A35"), lipgloss.Color("#FF6B6B")),
			catOff:    ld(lipgloss.Color("#555C66"), lipgloss.Color("#9CA3AD")),
		},
		// On a light background a raised surface is lighter than the panel
		// under it, as paper on a desk; on a dark one, lighter as well, as a
		// surface nearer the light.
		selected: ld(lipgloss.Color("#EEF1F5"), lipgloss.Color("#1F2329")),
		tile:     ld(lipgloss.Color("#FFFFFF"), lipgloss.Color("#2A2F36")),
		// A sheet's surface is its only edge, so it must differ from the
		// terminal's background: white would vanish on a light one.
		sheet: ld(lipgloss.Color("#EEF1F5"), lipgloss.Color("#2A2F36")),
		key:   ld(lipgloss.Color("#E3E7EC"), lipgloss.Color("#2C3138")),
		track: ld(lipgloss.Color("#DFE3E8"), lipgloss.Color("#2E333A")),
	}
}

// dim is how what stands behind a box or beside a sheet is drawn: in the
// rules' colour, or faint where there is no colour.
func (t theme) dim() lipgloss.Style {
	if t.plain {
		return lipgloss.NewStyle().Faint(true)
	}
	return fg(t.rule)
}

// selectRow draws a selected row in w cells on bg, or in reverse video
// where there is no colour.
func (t theme) selectRow(row string, bg color.Color, w int) string {
	if t.plain {
		return lipgloss.NewStyle().Reverse(true).Render(ansi.Strip(fit(row, w)))
	}
	return highlight(row, bg, w)
}

// trackCell is the empty part of a bar: the bar's own block in the track's
// colour, or a dot where there is no colour to tell it by.
func (t theme) trackCell() string {
	if t.plain {
		return "·"
	}
	return block
}

// fg is a style with a foreground colour.
func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// bold is a bold style in a colour.
func bold(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Bold(true).Foreground(c) }

// block is the small square that leads a row: one cell wide in every
// terminal, where "●" is two in East Asian settings.
const block = "▪"

// dot is a row's leading square in its category's colour.
func (t theme) dot(c category) string { return fg(t.cat[c]).Render(block) }

// keyCap draws a key as a small raised cap and what it does after it.
func (t theme) keyCap(key, label string) string {
	// The key's own word where the console has no glyph for its mark.
	k := lipgloss.NewStyle().Background(t.key).Foreground(t.ink).Bold(true).Padding(0, 1).Render(words(key))
	return k + " " + fg(t.muted).Render(label)
}

// bar draws how far something is, done of total, in w cells: the part done
// in c, the rest as the track. A bar that is not done never fills, and one
// that has begun always shows a cell, so full means done and empty means
// not started.
func (t theme) bar(w int, done, total int64, c color.Color) string {
	if w <= 0 {
		return ""
	}
	lit := 0
	switch {
	case total <= 0 || done <= 0:
		lit = 0
	case done >= total:
		lit = w
	default:
		lit = int(float64(done) / float64(total) * float64(w))
		// Begun shows; not done does not fill.
		lit = max(1, min(w-1, lit))
	}
	return fg(c).Render(strings.Repeat(block, lit)) + fg(t.track).Render(strings.Repeat(t.trackCell(), w-lit))
}

// rider is a bar for work whose size is not known: a short run of the brand
// riding along the track, at step pos, as the logo's tile rides its slab.
func (t theme) rider(w, pos int, c color.Color) string {
	if w <= 0 {
		return ""
	}
	// The run is a fifth of the bar, three cells at least.
	run := max(3, w/5)
	run = min(run, w)
	// It travels from the left end to the right one and starts again.
	at := pos % max(1, w-run+1)
	return fg(t.track).Render(strings.Repeat(t.trackCell(), at)) + fg(c).Render(strings.Repeat(block, run)) + fg(t.track).Render(strings.Repeat(t.trackCell(), w-run-at))
}

// clean is text from elsewhere, an app's name, a file's or an error, as one
// line that only says something: a control character or an escape sequence
// in it would move the cursor, change the colours or write on other rows,
// and the characters that turn the writing direction would reorder the row.
// An emptied one is a space, so the words beside it stay apart.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return ' '
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f:
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// fit pads or cuts s to exactly w cells, with "…" right after the last
// word kept where it was cut.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) > w {
		cut := ansi.Truncate(s, w-1, "")
		// A space the cut ends on goes, so "…" stands against the word.
		for strings.HasSuffix(ansi.Strip(cut), " ") {
			cut = ansi.Truncate(cut, lipgloss.Width(cut)-1, "")
		}
		s = cut + "…"
	}
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

// fitPieces is fit for a line of pieces between dots, "a · b · c": where it
// is too long, the last pieces go whole, so no piece is cut in a word. Only
// a first piece too long by itself is cut.
func fitPieces(s string, w int) string {
	joint := " " + sep() + " "
	pieces := strings.Split(s, joint)
	// The pieces go from the end while what is left is too wide.
	for len(pieces) > 1 && lipgloss.Width(strings.Join(pieces, joint)) > w {
		pieces = pieces[:len(pieces)-1]
	}
	return fit(strings.Join(pieces, joint), w)
}

// trunc cuts s to at most w cells, with "…" where it was cut; it never
// pads.
func trunc(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	return fit(s, w)
}

// fitRight is fit with the text against the right edge.
func fitRight(s string, w int) string {
	if lipgloss.Width(s) > w {
		return fit(s, w)
	}
	return strings.Repeat(" ", w-lipgloss.Width(s)) + s
}

// middle shortens a long path in its middle, between names, keeping its
// start and its end, which say the most: ~/Downloads/…/old-puzzle-2.4.1.apk.
// A name too long by itself is cut in its own middle.
func middle(s string, w int) string {
	s = clean(s)
	if lipgloss.Width(s) <= w || w < 8 {
		return fit(s, w)
	}
	slash := "/"
	if !strings.Contains(s, slash) {
		slash = `\`
	}
	names := strings.Split(s, slash)
	// What it stands under stays, with the folders after it that take no
	// more than a third of the room.
	head := 1
	for head < len(names)-1 && 3*lipgloss.Width(strings.Join(names[:head+1], slash)) < w {
		head++
	}
	start := strings.Join(names[:head], slash) + slash + "…" + slash
	// Then as many of the last names as fit.
	for from := head + 1; from < len(names); from++ {
		if short := start + strings.Join(names[from:], slash); lipgloss.Width(short) <= w {
			return fit(short, w)
		}
	}
	// Not even the last name fits.
	name := names[len(names)-1]
	if start = ""; len(names) > 1 {
		start = "…" + slash
	}
	// A third of the room for the name's start, the rest for its end, which
	// says what kind of file it is.
	keep := w - lipgloss.Width(start) - 1
	tail := ansi.TruncateLeft(name, lipgloss.Width(name)-(keep-keep/3), "")
	return fit(start+ansi.Truncate(name, keep/3, "")+"…"+tail, w)
}

// highlight paints a laid-out row's background bg across w cells, also
// behind words that set and reset their own colours.
func highlight(row string, bg color.Color, w int) string {
	if bg == nil {
		// No surface: the row as it is.
		return fit(row, w)
	}
	// The escape sequence that turns this background on, taken from a
	// rendered space.
	on := lipgloss.NewStyle().Background(bg).Render(" ")
	on = on[:strings.Index(on, " ")]
	// Every reset inside the row turns the background back on after it.
	row = strings.ReplaceAll(fit(row, w), "\x1b[m", "\x1b[m"+on)
	row = strings.ReplaceAll(row, "\x1b[0m", "\x1b[0m"+on)
	return on + row + "\x1b[m"
}

// wrap breaks s into lines of at most w cells, at spaces; a word longer
// than a line is cut where the line ends.
func wrap(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		lines := wrapLines(para, w)
		// A word alone on the last line reads as left over: narrower lines,
		// as many of them, bring a word of the line before down to it.
		for n := w - 1; len(lines) > 1 && lone(lines) && n > w/2; n-- {
			if try := wrapLines(para, n); len(try) == len(lines) && !lone(try) {
				lines = try
				break
			}
		}
		out = append(out, lines...)
	}
	return out
}

// lone reports whether the last of some lines is a single word.
func lone(lines []string) bool { return !strings.Contains(lines[len(lines)-1], " ") }

// units are the words a number is measured in, as the screens write them.
var units = map[string]bool{"fps": true, "ms": true, "s": true, "Hz": true, "B": true, "KB": true, "MB": true,
	"GB": true, "TB": true, "KiB": true, "MiB": true, "GiB": true, "%": true, "bit": true, "bits": true}

// isNumber reports whether a word is a number: digits, with a point or a
// comma between them.
func isNumber(word string) bool {
	if word == "" || word[0] < '0' || word[0] > '9' {
		return false
	}
	return strings.Trim(word, "0123456789.,") == ""
}

// isUnit reports whether a word is a unit, a comma or a full stop after it
// or not.
func isUnit(word string) bool { return units[strings.TrimRight(word, ".,;:)")] }

// glueUnits joins each number to the unit after it, "60" and "fps" into
// "60 fps", so a line never breaks between the two. It is done here rather
// than with a no-break space in the words: it holds for the service's words
// too, and the text stays plain, which the ASCII consoles need.
func glueUnits(words []string) []string {
	out := make([]string, 0, len(words))
	for i := 0; i < len(words); i++ {
		if i+1 < len(words) && isNumber(words[i]) && isUnit(words[i+1]) {
			out = append(out, words[i]+" "+words[i+1])
			i++
			continue
		}
		out = append(out, words[i])
	}
	return out
}

// wrapLines breaks one paragraph into lines of w cells at most, between
// words, each line as full as it goes.
func wrapLines(para string, w int) []string {
	var out []string
	line := ""
	for _, word := range glueUnits(strings.Fields(clean(para))) {
		switch {
		case line == "":
			line = word
		case lipgloss.Width(line)+1+lipgloss.Width(word) <= w:
			line += " " + word
		default:
			out = append(out, line)
			line = word
		}
		// A word wider than the line goes on lines of its own.
		for lipgloss.Width(line) > w {
			out = append(out, ansi.Truncate(line, w, ""))
			line = ansi.TruncateLeft(line, w, "")
		}
	}
	return append(out, line)
}

// padCells pads s with spaces to w cells; it never cuts.
func padCells(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}
