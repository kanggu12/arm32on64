// Package shown makes text from elsewhere safe to show in a terminal: an app's name, a
// file's, a device's model, an error that quotes them. Such text may hold control
// characters and escape sequences, which a terminal acts on instead of showing them: to
// move the cursor and write over other lines, set the window's title or the clipboard, or
// change the colors. The characters that turn the writing direction would reorder a line.
// The command line and the interface both go through it.
package shown

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// direction reports whether r is one of the characters that turn the writing direction of
// what follows: the embeddings, overrides and isolates, and the two marks.
func direction(r rune) bool {
	return r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0x200e || r == 0x200f
}

// text is s with its escape sequences taken out, the direction characters too, and every
// other control character a space; keep says which controls stay.
func text(s string, keep func(rune) bool) string {
	return strings.Map(func(r rune) rune {
		switch {
		case keep(r):
			return r
		case unicode.IsControl(r):
			// A space, so that the words beside it stay apart.
			return ' '
		case direction(r):
			return -1
		}
		return r
	}, ansi.Strip(s))
}

// Line is text from elsewhere as one line that only says something: a line end in it is a
// space too.
func Line(s string) string {
	return text(s, func(rune) bool { return false })
}

// Text is the same for what a command prints, lines that it ends and columns it lines up
// with tabs.
func Text(s string) string {
	return text(s, func(r rune) bool { return r == '\n' || r == '\t' })
}

// Writer passes what is written on through Text: a command's output, made of words of its
// own and of others, reaches the terminal with no sequence in it that the terminal acts on.
type Writer struct {
	w io.Writer
}

// NewWriter returns a Writer to w. One of w itself is returned as it is.
func NewWriter(w io.Writer) io.Writer {
	if _, ok := w.(*Writer); ok {
		return w
	}
	return &Writer{w: w}
}

// Write writes p through Text, and says all of p was written when what came of it was.
func (s *Writer) Write(p []byte) (int, error) {
	// A sequence or a character can be cut between two writes: neither half is acted on,
	// as each loses its escape or comes out as U+FFFD.
	if _, err := io.WriteString(s.w, Text(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Raw is the writer under w when w is a Writer, and w otherwise: for JSON, which escapes
// what it holds itself.
func Raw(w io.Writer) io.Writer {
	if s, ok := w.(*Writer); ok {
		return s.w
	}
	return w
}

// JSON escapes in encoded JSON what encoding/json leaves as it is and a terminal may act on:
// DEL, the C1 controls and the direction characters, each as \uXXXX. They stand only in
// strings, where the escape means the same character, so a program reads the same values.
func JSON(b []byte) []byte {
	var out bytes.Buffer
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == 0x7f || r >= 0x80 && r <= 0x9f && n > 1 || direction(r) {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.Write(b[:n])
		}
		b = b[n:]
	}
	return out.Bytes()
}
