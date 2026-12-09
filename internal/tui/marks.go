package tui

import "strings"

// MarkSet is which characters the screen draws its marks with: ✓ for done,
// ✗ for not, ⏎ for the Enter key, the blocks of bars and of the logo, the
// lines of boxes and the arrows between words.
type MarkSet int

const (
	// MarksUnicode draws them all as they are: Windows Terminal, the
	// terminals of macOS and Linux and of editors have fonts for every one.
	MarksUnicode MarkSet = iota
	// MarksPlain swaps the marks the Windows console's own fonts lack
	// (Consolas, Lucida Console) for ASCII ones, a box showing otherwise.
	MarksPlain
	// MarksASCII swaps every character that is not ASCII but for the words
	// themselves: the Windows console on an East Asian code page draws a
	// character Unicode leaves ambiguous two cells wide, which would push a
	// screen measured with one off its lines.
	MarksASCII
)

// markSet is the marks this process draws; SetMarks sets it once, first.
var markSet = MarksUnicode

// SetMarks sets the marks the screen draws: the command line decides from
// the console it runs in, before Run.
func SetMarks(m MarkSet) { markSet = m }

// sep is the dot between pieces of text: a bar where the marks are ASCII,
// as a full stop would read as the end of a sentence.
func sep() string {
	if markSet == MarksASCII {
		return "|"
	}
	return "·"
}

// Each stand-in is ASCII, which every font has, and one cell wide like the
// mark it replaces, so a screen measured with the marks still fits. ⏎
// alone becomes a word, put in before anything is measured.
var (
	// lacking are the marks a Windows console font has no glyph for.
	lacking = []string{"▏", "|", "▬", "=", "✓", "+", "✗", "x", "▸", ">", "❯", ">", "•", "*",
		"⠋", "|", "⠙", "/", "⠹", "-", "⠸", "\\", "⠼", "|", "⠴", "/", "⠦", "-", "⠧", "\\", "⠇", "|", "⠏", "/"}
	// wideMarks are the characters an East Asian console draws two cells wide.
	wideMarks = []string{"▪", "#", "█", "#", "▀", "\"", "▄", "_", "▌", "|", "▏", "|", "▬", "=", "·", ".", "…", "~", "→", ">", "←", "<",
		"↑", "^", "↓", "v", "–", "-", "—", "-", "│", "|", "─", "-", "╭", "+", "╮", "+", "╰", "+", "╯", "+",
		"┌", "+", "┐", "+", "└", "+", "┘", "+", "├", "+", "┤", "+", "┬", "+", "┴", "+", "┼", "+", "●", "*", "○", "o"}
	// arrows in words not yet measured take two cells, so "22 → 24" does
	// not read as "greater than".
	arrows = []string{"→", "->", "←", "<-"}
	// laidOut swaps marks in a screen already laid out; unmeasured in words
	// that are measured after.
	laidOut = map[MarkSet]*strings.Replacer{
		MarksPlain: strings.NewReplacer(append([]string{"⏎", ">", "⌫", "<"}, lacking...)...),
		MarksASCII: strings.NewReplacer(append(append([]string{"⏎", ">", "⌫", "<"}, lacking...), wideMarks...)...),
	}
	unmeasured = map[MarkSet]*strings.Replacer{
		MarksPlain: strings.NewReplacer(append([]string{"⏎", "Enter", "⌫", "Backspace"}, lacking...)...),
		MarksASCII: strings.NewReplacer(append(append(append([]string{"⏎", "Enter", "⌫", "Backspace"}, arrows...), lacking...), wideMarks...)...),
	}
)

// marks swaps the marks of a laid-out screen for the set this process
// draws, each for a stand-in of its own width.
func marks(s string) string {
	if r := laidOut[markSet]; r != nil {
		return r.Replace(s)
	}
	return s
}

// words swaps the marks of words not yet measured, ⏎ for the word Enter.
func words(s string) string {
	if r := unmeasured[markSet]; r != nil {
		return r.Replace(s)
	}
	return s
}
