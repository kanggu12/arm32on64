// Command arm32on64 packs Android apps that only have 32-bit ARM code so that phones
// without 32-bit support run them, and installs, lists and tunes them on devices.
package main

import (
	"os"

	"github.com/kanggu12/arm32on64/internal/cli"
)

func main() { os.Exit(cli.Execute()) }
