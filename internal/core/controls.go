package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Controls is a game controller's mapping for one packed app: the places on the app's window that the controller's
// buttons, sticks, d-pad and triggers press, one layout for a window wider than tall and one for a window that is not
// (docs/controller.md). The runtime and the app's bootstrap read its file, as ParseControls reads it.
type Controls struct {
	Landscape []Place `json:"landscape"` // for a window wider than tall
	Portrait  []Place `json:"portrait"`  // for the rest
}

// Place is one control's place on the window.
type Place struct {
	Control string  `json:"control"`          // the control's name, one of ControlNames
	X       float64 `json:"x"`                // from 0 at the window's left edge to 1 at its right
	Y       float64 `json:"y"`                // from 0 at its top to 1 at its bottom
	Radius  float64 `json:"radius,omitempty"` // a stick as a joystick: how far the stick moves the finger, a fraction of the window's shorter side
}

// ControlNames are the controls a mapping can place, in the order the file lists them. A stick is a joystick (lstick,
// rstick), or four directions pressed like buttons (lstick-up and so on), not both in one layout.
var ControlNames = []string{
	"a", "b", "x", "y", "l1", "r1", "l2", "r2", "l3", "r3", "start", "select",
	"up", "down", "left", "right",
	"lstick", "lstick-up", "lstick-down", "lstick-left", "lstick-right",
	"rstick", "rstick-up", "rstick-down", "rstick-left", "rstick-right",
}

// ControlWords are each control's name for people, by its name in the file.
var ControlWords = map[string]string{
	"a": "A", "b": "B", "x": "X", "y": "Y", "l1": "L1", "r1": "R1", "l2": "L2", "r2": "R2", "l3": "L3", "r3": "R3",
	"start": "Start", "select": "Select", "up": "D-pad up", "down": "D-pad down", "left": "D-pad left", "right": "D-pad right",
	"lstick": "Left stick", "lstick-up": "Left stick up", "lstick-down": "Left stick down", "lstick-left": "Left stick left",
	"lstick-right": "Left stick right", "rstick": "Right stick", "rstick-up": "Right stick up", "rstick-down": "Right stick down",
	"rstick-left": "Right stick left", "rstick-right": "Right stick right",
}

// The two layouts' names in the file.
const (
	ShapeLandscape = "landscape"
	ShapePortrait  = "portrait"
)

// ControlsMost is the longest mapping file read, 16 KB: every control in both layouts takes about a kilobyte.
const ControlsMost = 16384

// ControlsMostDigits is the longest number in it, in characters: three decimals are kept.
const ControlsMostDigits = 12

// MarshalJSON writes a layout without places as an empty list, not as null.
func (c Controls) MarshalJSON() ([]byte, error) {
	type plain Controls
	if c.Landscape == nil {
		c.Landscape = []Place{}
	}
	if c.Portrait == nil {
		c.Portrait = []Place{}
	}
	return json.Marshal(plain(c))
}

// Count is how many places the mapping has; 0 is no mapping.
func (c Controls) Count() int { return len(c.Landscape) + len(c.Portrait) }

// joystick reports whether a control is a stick as a joystick, which has a radius.
func joystick(name string) bool { return name == "lstick" || name == "rstick" }

// stickOf is the joystick a stick's direction belongs to, or "" for a control that is none.
func stickOf(name string) string {
	stick, _, ok := strings.Cut(name, "-")
	if !ok {
		return ""
	}
	return stick
}

// ParseControls reads a mapping file. A file that is wrong anywhere is refused whole, with the number of the line, in
// the words the runtime and the bootstrap have for it: those two then map nothing.
func ParseControls(text string) (Controls, error) {
	if len(text) > ControlsMost {
		return Controls{}, errors.New("the mapping is longer than 16 KB")
	}
	var out Controls
	// The layout the lines are for now, nil before the first, and which came, as each comes once.
	var layout *[]Place
	shape := ""
	seen := map[string]bool{}
	for i, line := range strings.Split(text, "\n") {
		n := i + 1
		// A comment runs from # to the line's end.
		line, _, _ = strings.Cut(line, "#")
		// Spaces, tabs and the carriage return of a file from Windows part words.
		w := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' })
		if len(w) == 0 {
			continue
		}
		name := LowerASCII(w[0])
		if len(w) == 1 && (name == ShapeLandscape || name == ShapePortrait) {
			if seen[name] {
				return Controls{}, fmt.Errorf("line %d: %s is there twice", n, name)
			}
			seen[name] = true
			shape = name
			layout = &out.Landscape
			if name == ShapePortrait {
				layout = &out.Portrait
			}
			continue
		}
		if !slices.Contains(ControlNames, name) {
			return Controls{}, fmt.Errorf("line %d: %s is not a control of a controller", n, w[0])
		}
		if layout == nil {
			return Controls{}, fmt.Errorf("line %d: a place before landscape or portrait", n)
		}
		want := 3
		if joystick(name) {
			want = 4
		}
		if len(w) != want {
			if want == 4 {
				return Controls{}, fmt.Errorf("line %d: %s takes x, y and a radius", n, name)
			}
			return Controls{}, fmt.Errorf("line %d: %s takes x and y", n, name)
		}
		var v [3]float64
		for j := 1; j < want; j++ {
			radius := j == 3
			x, ok := controlNumber(w[j])
			// More digits than any place needs is a mistake, not a finer place.
			if ok && len(w[j]) > ControlsMostDigits {
				return Controls{}, fmt.Errorf("line %d: %s has more than %d characters", n, w[j], ControlsMostDigits)
			}
			// A place on the window, or a radius that is neither a dot nor more than the window.
			if !ok || (radius && (x < 0.01 || x > 0.5)) || (!radius && x > 1) {
				if radius {
					return Controls{}, fmt.Errorf("line %d: %s is not a radius from 0.01 to 0.5", n, w[j])
				}
				return Controls{}, fmt.Errorf("line %d: %s is not a number from 0 to 1", n, w[j])
			}
			v[j-1] = x
		}
		has := func(control string) bool {
			return slices.ContainsFunc(*layout, func(p Place) bool { return p.Control == control })
		}
		if has(name) {
			return Controls{}, fmt.Errorf("line %d: %s is in %s twice", n, name, shape)
		}
		// A stick is a joystick or four directions in one layout, not both: the first of its five in their order that
		// is there is named, as the runtime and the bootstrap name it.
		stick := name
		if !joystick(name) {
			stick = stickOf(name)
		}
		if stick != "" {
			i := slices.Index(ControlNames, stick)
			for _, o := range ControlNames[i : i+5] {
				if o != name && has(o) && (joystick(o) || joystick(name)) {
					return Controls{}, fmt.Errorf("line %d: %s goes with %s in %s: a stick is a joystick or four directions", n, name, o, shape)
				}
			}
		}
		*layout = append(*layout, Place{Control: name, X: v[0], Y: v[1], Radius: v[2]})
	}
	out.Landscape = sortPlaces(out.Landscape)
	out.Portrait = sortPlaces(out.Portrait)
	return out, nil
}

// sortPlaces puts places in the order of ControlNames, as the file is written; nil for none.
func sortPlaces(ps []Place) []Place {
	if len(ps) == 0 {
		return nil
	}
	slices.SortFunc(ps, func(a, b Place) int {
		return slices.Index(ControlNames, a.Control) - slices.Index(ControlNames, b.Control)
	})
	return ps
}

// controlNumber reads a number as the file has it: digits with a point and more digits, either side may be left out but
// not both. No sign, no exponent and no comma, as the runtime and the bootstrap read it.
func controlNumber(s string) (float64, bool) {
	if s == "" {
		return 0, false
	}
	point, digits := false, false
	for _, c := range s {
		switch {
		case c == '.' && !point:
			point = true
		case c >= '0' && c <= '9':
			digits = true
		default:
			return 0, false
		}
	}
	if !digits {
		return 0, false
	}
	// Digits and a point alone by now, which ParseFloat reads to the nearest value: 0.3 is 0.3 in what --json prints. One
	// too large for a float is still a number, as the runtime and the bootstrap read it, past any end.
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil || errors.Is(err, strconv.ErrRange)
}

// Text is the mapping file as it is written: each place with three decimals, the layouts and controls in their order. ""
// for no mapping.
func (c Controls) Text() string {
	if c.Count() == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# arm32on64 controller\n")
	for _, layout := range []struct {
		name   string
		places []Place
	}{{ShapeLandscape, c.Landscape}, {ShapePortrait, c.Portrait}} {
		if len(layout.places) == 0 {
			continue
		}
		b.WriteString(layout.name + "\n")
		for _, p := range sortPlaces(slices.Clone(layout.places)) {
			b.WriteString(p.Control + " " + three(p.X) + " " + three(p.Y))
			if joystick(p.Control) {
				b.WriteString(" " + three(p.Radius))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// three is a number with three decimals, as the runtime and the bootstrap write it: the float of 32 bits that they keep,
// rounded to thousandths half up, so that a place half way between two is written the same by all three.
func three(v float64) string {
	return strconv.FormatFloat(math.Round(float64(float32(v))*1000)/1000, 'f', 3, 64)
}

// Words say what a mapping has in a few words: how many places, for which layouts.
func (c Controls) Words() string {
	switch {
	case c.Count() == 0:
		return "none"
	case len(c.Portrait) == 0:
		return plural(len(c.Landscape), "place") + " in landscape"
	case len(c.Landscape) == 0:
		return plural(len(c.Portrait), "place") + " in portrait"
	}
	return plural(len(c.Landscape), "place") + " in landscape, " + strconv.Itoa(len(c.Portrait)) + " in portrait"
}

// PlaceWords say where a place is, as a person reads it: in percent of the window, and the radius of a joystick.
func PlaceWords(p Place) string {
	s := fmt.Sprintf("%s, %s", percent(p.X), percent(p.Y))
	if joystick(p.Control) {
		s += ", radius " + percent(p.Radius)
	}
	return s
}

// percent is a fraction as a whole percentage.
func percent(v float64) string { return strconv.Itoa(int(math.Round(v*100))) + " %" }

// plural is a count and a noun, with an s for more than one.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// ReadControlsFile reads a mapping file that a person gives: from standard input for "-". A wrong one says so with the
// file's name.
func ReadControlsFile(path string, stdin io.Reader) (Controls, error) {
	var r io.Reader = stdin
	name := "standard input"
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return Controls{}, fmt.Errorf("cannot read the mapping: %w", err)
		}
		defer f.Close()
		r, name = f, filepath.Base(path)
	}
	// One byte more than a mapping may have, which ParseControls refuses: a file of any size is never read whole.
	b, err := io.ReadAll(io.LimitReader(r, ControlsMost+1))
	if err != nil {
		return Controls{}, fmt.Errorf("cannot read the mapping: %w", err)
	}
	c, err := ParseControls(string(b))
	if err != nil {
		return Controls{}, fmt.Errorf("%s, %w", name, err)
	}
	return c, nil
}

// WriteControlsFile writes a mapping's file where a person says: to standard output for "-", else through a file of its
// own beside it, renamed over it, so that it is whole or not there.
func WriteControlsFile(path string, c Controls, stdout io.Writer) error {
	if path == "-" {
		_, err := io.WriteString(stdout, c.Text())
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".arm32on64-controller-*")
	if err != nil {
		return fmt.Errorf("cannot write the mapping: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(c.Text()); err != nil {
		tmp.Close()
		return fmt.Errorf("cannot write the mapping: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("cannot write the mapping: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("cannot write the mapping: %w", err)
	}
	return nil
}

// ControlsResult is an app's mapping on a device, as Controls and SetControls give it.
type ControlsResult struct {
	Package  string   `json:"package"`
	Serial   string   `json:"serial"`
	Controls Controls `json:"controls"`
}

// Controller reads and changes the game controller's mapping of a packed app on a device. A change applies at once: an
// app that runs takes it at its controller's next press.
type Controller interface {
	// Controls reads an app's mapping; an app without one has an empty one.
	Controls(ctx context.Context, serial, pkg string) (ControlsResult, error)
	// SetControls puts a mapping in the place of the app's own; an empty one removes it.
	SetControls(ctx context.Context, serial, pkg string, c Controls) (ControlsResult, error)
}
