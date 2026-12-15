package tui

import (
	"context"
	"errors"
	"image/color"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kanggu12/arm32on64/internal/core"
)

// cell is one cell of a drawn frame: its character and its background, ""
// for the terminal's own, "reverse" for reverse video.
type cell struct {
	r  rune
	bg string
}

// grid reads a frame's colours into cells, row by row, as a terminal
// draws it: a character a cell, a wide one in two.
func grid(frame string) [][]cell {
	var out [][]cell
	for _, line := range strings.Split(frame, "\n") {
		var row []cell
		bg := ""
		for i := 0; i < len(line); {
			if strings.HasPrefix(line[i:], "\x1b[") {
				end := strings.IndexByte(line[i:], 'm')
				bg = sgrBackground(line[i+2:i+end], bg)
				i += end + 1
				continue
			}
			r, size := decodeRune(line[i:])
			for k := 0; k < max(1, ansi.StringWidth(string(r))); k++ {
				row = append(row, cell{r: r, bg: bg})
			}
			i += size
		}
		out = append(out, row)
	}
	return out
}

// decodeRune is the first character of s and its length in bytes.
func decodeRune(s string) (rune, int) {
	for i, r := range s {
		if i == 0 {
			n := len(string(r))
			return r, n
		}
	}
	return 0, 1
}

// sgrBackground is the background after an SGR sequence's parameters, from
// the one before it.
func sgrBackground(params, bg string) string {
	if params == "" {
		return ""
	}
	ps := strings.Split(params, ";")
	for i := 0; i < len(ps); i++ {
		n, _ := strconv.Atoi(ps[i])
		switch {
		case n == 0 || n == 49:
			bg = ""
		case n == 7:
			bg = "reverse"
		case n == 48 && i+1 < len(ps) && ps[i+1] == "2" && i+4 < len(ps):
			bg = strings.Join(ps[i+2:i+5], ",")
			i += 4
		case n == 48 && i+1 < len(ps) && ps[i+1] == "5" && i+2 < len(ps):
			bg = "256:" + ps[i+2]
			i += 2
		case n == 38 && i+1 < len(ps) && ps[i+1] == "2":
			i += 4
		case n == 38 && i+1 < len(ps) && ps[i+1] == "5":
			i += 2
		case (n >= 40 && n <= 47) || (n >= 100 && n <= 107):
			bg = "basic:" + ps[i]
		}
	}
	return bg
}

// TestNoLineRunsCloseBesideAnEdge holds the rule that two parallel edges
// are flush or a full cell apart: no line drawn inside a cell (│, ─, a
// half or an eighth block) stands beside where a surface (a box, a sheet,
// a tile, a selected row, a keycap) begins or ends, a fraction of a cell
// from that edge. Pictures drawn in half blocks, the mark and the icons,
// are not surfaces.
func TestNoLineRunsCloseBesideAnEdge(t *testing.T) {
	eachModel(t, func(t *testing.T, name string, m model) {
		linesBesideEdges(t, name, grid(m.render()), surfaces(m.th))
	})
}

// eachModel calls f with every scene at every size measured, light and
// dark, and once more without colour.
func eachModel(t *testing.T, f func(t *testing.T, name string, m model)) {
	each := func(t *testing.T, themes []bool, suffix string) {
		for _, sc := range scenes {
			for _, sz := range measureSizes {
				for _, dark := range themes {
					name := sc.name + " " + itoa(sz[0]) + "x" + itoa(sz[1]) + suffix
					if !dark {
						name += " light"
					}
					m := sc.model(sz[0], sz[1], dark)
					if m.th.plain != (suffix != "") {
						t.Fatalf("%s: NO_COLOR is not what the theme reads", name)
					}
					f(t, name, m)
				}
			}
		}
	}
	each(t, []bool{true, false}, "")
	t.Run("no colour", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		each(t, []bool{true}, " no colour")
	})
}

// surfaces are the backgrounds a theme lays down as surfaces, as the grid
// writes them, with reverse video, which stands in for them without
// colour.
func surfaces(th theme) map[string]bool {
	out := map[string]bool{"reverse": true}
	for _, c := range []color.Color{th.selected, th.tile, th.sheet, th.key} {
		if c != nil {
			out[hexRGB(c)] = true
		}
	}
	return out
}

// linesBesideEdges reports each line drawn in a cell whose neighbour,
// across the side the line is drawn away from, starts or ends a surface.
func linesBesideEdges(t *testing.T, name string, g [][]cell, surface map[string]bool) {
	t.Helper()
	at := func(y, x int) (cell, bool) {
		if y < 0 || y >= len(g) || x < 0 || x >= len(g[y]) {
			return cell{}, false
		}
		return g[y][x], true
	}
	for y, row := range g {
		for x, c := range row {
			// The sides of the cell the line is drawn away from: a
			// surface's edge there is a fraction of a cell from the line.
			var sides [][2]int
			switch c.r {
			case '│', '┃', '┆', '╎':
				sides = [][2]int{{0, -1}, {0, 1}}
			case '▏', '▎', '▍', '▌':
				sides = [][2]int{{0, 1}}
			case '▕', '▐':
				sides = [][2]int{{0, -1}}
			case '─', '━', '┄', '╌':
				sides = [][2]int{{-1, 0}, {1, 0}}
			case '▁', '▂', '▃', '▄':
				sides = [][2]int{{-1, 0}}
			case '▔', '▀':
				sides = [][2]int{{1, 0}}
			}
			// A half block with a colour of its own behind it is two
			// pixels of a picture, not a line.
			if c.bg != "" && !surface[c.bg] && strings.ContainsRune("▀▄▌▐", c.r) {
				continue
			}
			for _, s := range sides {
				n, ok := at(y+s[0], x+s[1])
				if ok && n.bg != c.bg && (surface[n.bg] || surface[c.bg]) {
					t.Errorf("%s: %q at row %d, column %d runs beside an edge (%q there, %q here)", name, c.r, y, x, n.bg, c.bg)
				}
			}
		}
	}
}

// TestDockedSheetsMeetTheEdge holds a sheet docked to the right: flush with
// the window's edge from the body's first row to the row above the keys,
// its left edge straight, a cell of plain background beside it, and the
// row above it clear over its width.
func TestDockedSheetsMeetTheEdge(t *testing.T) {
	eachModel(t, func(t *testing.T, name string, m model) {
		if !strings.Contains(name, "sheet") {
			return
		}
		w, h := m.width, m.height
		g := grid(m.render())
		const top = 2
		left := w - sheetWidth(w)
		// With colour the sheet is its surface, edge to edge; without, a
		// rule down its left side and nothing behind it.
		in := func(c cell) bool { return c.bg == hexRGB(m.th.sheet) }
		edge := in
		if m.th.plain {
			in = func(c cell) bool { return c.bg == "" }
			edge = func(c cell) bool { return c.r == '│' }
		}
		for y := top; y <= h-2; y++ {
			if !edge(g[y][left]) || !in(g[y][w-1]) {
				t.Errorf("%s: row %d: the sheet does not run from column %d to the edge", name, y, left)
			}
			if c := g[y][left-1]; c.bg != "" || c.r != ' ' {
				t.Errorf("%s: row %d: the cell beside the sheet is %q on %q", name, y, c.r, c.bg)
			}
		}
		// Above it, a clear row over its width and the cell beside it; under
		// it, the keys.
		for x := left - 1; x < w; x++ {
			if c := g[top-1][x]; c.r != ' ' || c.bg != "" {
				t.Errorf("%s: the row above the sheet has %q at column %d", name, c.r, x)
				break
			}
		}
		if c := g[h-1][w-1]; !m.th.plain && in(c) {
			t.Errorf("%s: the sheet runs into the keys' row", name)
		}
		if c := g[h-1][left]; m.th.plain && edge(c) {
			t.Errorf("%s: the sheet runs into the keys' row", name)
		}
	})
}

// hostile is a name with everything in it a terminal would act on: colours,
// a window title, a cleared screen, a return, breaks, a tab, the eight-bit
// form of an escape, and characters that turn the writing direction.
const hostile = "\x1b[41mBad\x1b]0;title\a\x1b[2J\rna\nme\t\u009b5m\u202eemag\x00\x7f"

// hostileService gives every name and every sentence that comes from
// elsewhere in that form.
type hostileService struct{ *testService }

// Devices lists a phone with such a name.
func (h hostileService) Devices(ctx context.Context, _ func([]core.Device)) ([]core.Device, error) {
	if err := h.testService.Fail["Devices"]; err != "" {
		return nil, errors.New(err)
	}
	return []core.Device{{Serial: "SERIAL1", State: "device", Model: hostile, Android: hostile, ABIs: []string{hostile}, PackABI: "arm64-v8a"},
		{Serial: hostile, State: hostile}}, nil
}

// List lists an app with such a name.
func (h hostileService) List(ctx context.Context, serial string) ([]core.InstalledApp, error) {
	if err := h.testService.Fail["List"]; err != "" {
		return nil, errors.New(err)
	}
	return []core.InstalledApp{{Package: "org.example.bad", Label: hostile, VersionName: hostile, RuntimeVersion: hostile,
		Engine: hostile, Settings: core.Settings{core.KeyFrameRate: hostile, core.KeyAccuracy: hostile}, Sources: map[string]string{core.KeyFrameRate: hostile}}}, nil
}

// Inspect describes an app with such a name.
func (h hostileService) Inspect(ctx context.Context, path string) (core.ApkInfo, error) {
	info, err := h.testService.Inspect(ctx, path)
	info.Label, info.Package, info.VersionName, info.ABIs = hostile, hostile, hostile, []string{hostile}
	return info, err
}

// Plan says such changes.
func (h hostileService) Plan(ctx context.Context, opts core.PackOptions) (core.PackPlan, error) {
	return core.PackPlan{Changes: []string{hostile, hostile}}, nil
}

// Install installs such an app.
func (h hostileService) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	progress(core.Step{Name: hostile, Done: 1, Total: 2})
	if err := h.testService.Fail["Install"]; err != "" {
		return core.InstallResult{}, errors.New(err)
	}
	return core.InstallResult{Serial: serial, Pack: core.PackResult{Output: "/" + hostile, NewKey: "/" + hostile, Changes: []string{hostile},
		Info: core.ApkInfo{Label: hostile}}}, nil
}

// Report saves a report under such a name.
func (h hostileService) Report(ctx context.Context, serial, pkg, outDir string) (string, error) {
	return outDir + "/" + hostile, nil
}

// TestNamesOnlyEverSayThemselves holds every screen that shows a name or an
// error from elsewhere: whatever is in it, a frame has no character a
// terminal acts on but the interface's own colours, and its lines are the
// screen's width.
func TestNamesOnlyEverSayThemselves(t *testing.T) {
	own := regexp.MustCompile("\x1b\\[[0-9;:]*m")
	for _, c := range []struct{ keys, fail string }{
		{"", ""}, {"down", ""}, {"tab", ""}, {"tab s", ""}, {"tab enter", ""}, {"tab enter enter down down enter a", ""}, {"tab enter r", ""}, {"tab enter r enter", ""},
		{"", "Devices"}, {"", "List"}, {"tab s", "Start"}, {"tab enter r", "Report"}, {"k", "KeyInfo"}, {"p", ""}, {"p down down", ""}, {"p type:/" + hostile, ""},
		{"p enter", ""}, {"p enter", "Inspect"}, {"p enter enter", ""}, {"p enter enter enter p", ""}, {"p enter enter enter p", "Install"},
	} {
		for _, sz := range [][2]int{{80, 24}, {120, 40}} {
			s := newTestService()
			if c.fail != "" {
				s.Fail[c.fail] = hostile + "\r\n" + hostile
			}
			fs := newMemFS()
			fs.entries["/home/user/Downloads/"+hostile+".apk"] = fileEntry{name: hostile + ".apk", size: 1}
			m := press(snapshot(hostileService{s}, fs, sz[0], sz[1], true, nil), strings.Split(c.keys, " ")...)
			if c.keys == "" {
				m = snapshot(hostileService{s}, fs, sz[0], sz[1], true, nil)
			}
			name := c.keys + " " + c.fail + " " + itoa(sz[0])
			lines := strings.Split(m.render(), "\n")
			if len(lines) != sz[1] {
				t.Errorf("%s: %d lines", name, len(lines))
			}
			for i, l := range lines {
				for _, r := range own.ReplaceAllString(l, "") {
					if unicode.IsControl(r) || r == '\u202e' {
						t.Errorf("%s: line %d has %q: %.60q", name, i, r, l)
						break
					}
				}
				if strings.Contains(l, "\x1b[41m") || lipgloss.Width(l) != sz[0] {
					t.Errorf("%s: line %d is %d cells, or takes a colour from outside", name, i, lipgloss.Width(l))
				}
			}
		}
	}
}

// TestPathLinesCountCells holds a path's lines to their width in cells: a
// Korean character takes two.
func TestPathLinesCountCells(t *testing.T) {
	path := "/home/user/" + strings.Repeat("내려받은 앱/", 12) + "퍼즐.apk"
	lines := pathLines(path, 30)
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 30 {
			t.Errorf("%q is %d cells, want 30 at most", l, w)
		}
	}
	if got := strings.Join(lines, ""); got != path {
		t.Errorf("the lines say %q", got)
	}
}

// hexRGB is a colour as the grid writes a background: "r,g,b", or "" for
// none.
func hexRGB(c color.Color) string {
	if c == nil {
		return ""
	}
	r, g, b, _ := c.RGBA()
	return itoa(int(r>>8)) + "," + itoa(int(g>>8)) + "," + itoa(int(b>>8))
}

// TestDotsFollowTheirValues holds the dot that marks a setting changed or
// not at its default: one space after its value, wherever the value ends,
// in every tile and every table alike, never out in the space between
// columns. A run of dots is a password, hidden.
func TestDotsFollowTheirValues(t *testing.T) {
	eachFrame(t, func(t *testing.T, name string, w, h int, frame string) {
		for y, line := range strings.Split(ansi.Strip(frame), "\n") {
			rs := []rune(line)
			for x, r := range rs {
				if r != '•' || (x > 0 && rs[x-1] == '•') || (x+1 < len(rs) && rs[x+1] == '•') {
					continue
				}
				if x < 2 || rs[x-1] != ' ' || rs[x-2] == ' ' {
					t.Errorf("%s: row %d: a dot apart from its value: %q", name, y, strings.TrimSpace(line))
				}
			}
		}
	})
}
