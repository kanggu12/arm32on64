package cli

import (
	"io"

	"github.com/kanggu12/arm32on64/internal/core"
)

// What the commands that act print under --json; the commands that read print the
// service's own types.

// setResult is what set changed.
type setResult struct {
	Package  string        `json:"package"`
	Serial   string        `json:"serial"`
	Settings core.Settings `json:"settings"` // as given; "" put a setting back to the packed value
}

// startResult is the app start opened.
type startResult struct {
	Package string `json:"package"`
	Serial  string `json:"serial"`
}

// pathResult is the file report or key export wrote.
type pathResult struct {
	Path string `json:"path"`
}

// importResult is the key import made this computer's, and where the one it replaced is
// kept ("" when there was none).
type importResult struct {
	Fingerprint string `json:"fingerprint"`
	Replaced    string `json:"replaced"`
}

// failure is what a command that failed prints under --json, on stdout, for a program
// that reads only that: the message stderr has, and the exit status.
type failure struct {
	Error  string `json:"error"`
	Status int    `json:"status"`
}

// printFailure writes a failure as JSON; status is what report gave for err.
func printFailure(w io.Writer, err error, status int) {
	msg := "stopped"
	// Stopped by the person: the error after that is a consequence, as report says.
	if status != exitInterrupted {
		msg = err.Error()
	}
	// Nothing more to do if stdout is gone too.
	_ = printJSON(w, failure{Error: msg, Status: status})
}
