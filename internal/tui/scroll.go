package tui

import (
	"fmt"
	"slices"
)

// Text that is longer than its place: the part in sight, and under it, in a
// row of its own, how much more there is and which way.

// farthest is how far n lines scroll in h rows, the sign's row among them.
func farthest(n, h int) int {
	if n <= h {
		return 0
	}
	return n - max(1, h-1)
}

// part is the lines in sight in h rows from line at on, with the sign under
// them when that is not all. paged says that the arrows choose something
// else there, so the sign names the keys that scroll.
func (t theme) part(lines []string, at, h int, paged bool) []string {
	if len(lines) <= h || h < 2 {
		return lines[:min(len(lines), max(0, h))]
	}
	at = max(0, min(at, farthest(len(lines), h)))
	up, down := at, len(lines)-at-(h-1)
	say, key := "", "pgup pgdn"
	switch {
	case up == 0:
		key = "pgdn"
		say = "↓ " + plural(down, "more line", "more lines")
	case down == 0:
		key = "pgup"
		say = "↑ " + plural(up, "more line", "more lines")
	default:
		say = fmt.Sprintf("↑ %d  ↓ %s", up, plural(down, "more line", "more lines"))
	}
	say = fg(t.muted).Render(say)
	if paged {
		say += "  " + bold(t.muted).Render(key)
	}
	return append(slices.Clone(lines[at:at+h-1]), say)
}

// scrolled is where a key leaves n lines that stand at line at in h rows:
// pgup and pgdn move by what is in sight, and the arrows, where they choose
// nothing, by a line.
func scrolled(key string, at, n, h int) int {
	last := farthest(n, h)
	// A line stays in sight from one page to the next.
	page := max(1, h-2)
	// A window made taller may have left it farther than it goes.
	at = min(at, last)
	switch key {
	case "up":
		at--
	case "down":
		at++
	case "pgup":
		at -= page
	case "pgdown":
		at += page
	}
	return max(0, min(at, last))
}
