// Package tui is the terminal interface. This build has none: Run says so, and the
// command line offers every action as a command.
package tui

import (
	"errors"

	"github.com/kanggu12/arm32on64/internal/core"
)

// Version is this build's version, as the interface shows it.
var Version = "dev"

// Run would open the interface on the terminal.
func Run(s core.Service) error {
	return errors.New("this build has no terminal interface: run `arm32on64 --help` for the commands")
}
