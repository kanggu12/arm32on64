package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/spf13/cobra"
)

// controlsResult is what controls prints under --json: the app's mapping, and the file it was written to or read from.
type controlsResult struct {
	core.ControlsResult
	File string `json:"file,omitempty"`
}

// cmdControls shows, exports, imports or clears a packed app's game controller mapping.
func cmdControls(g *globals) *cobra.Command {
	var serial, export, from string
	var clear bool
	c := &cobra.Command{
		Use:   "controls PACKAGE",
		Short: "Show, export, import or clear a packed app's game controller mapping",
		Long: `controls shows where a game controller's buttons, sticks, d-pad and triggers press
a packed app's window, as the app's settings screen on the phone placed them.
--export writes them to a file, --import puts a file's in their place, on this
phone or another, and --clear removes them; FILE - is standard output or input.
The app takes a change as it comes to the front again. docs/controller.md has the
file's format.`,
		Example: `  arm32on64 controls com.example.game
  arm32on64 controls com.example.game --export game-controls.txt
  arm32on64 controls com.example.game --import game-controls.txt`,
		Args: exactArgs(1, "one package name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			pkg := args[0]
			// At most one thing to do; nothing is to show.
			given := 0
			for _, on := range []bool{export != "", from != "", clear} {
				if on {
					given++
				}
			}
			if given > 1 {
				return usageError{errors.New("controls takes one of --export, --import and --clear")}
			}
			// A wrong name is a wrong command line, found before any device is asked.
			if err := checkPackage(pkg); err != nil {
				return err
			}
			// A wrong file too: what is wrong in it, by its line, before any device is asked.
			var m core.Controls
			if from != "" {
				var err error
				if m, err = core.ReadControlsFile(from, cmd.InOrStdin()); err != nil {
					return err
				}
				if m.Count() == 0 {
					return fmt.Errorf("%s has no places: --clear removes a mapping", from)
				}
			}
			svc := newService(g)
			dev, err := pickDevice(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			var res core.ControlsResult
			switch {
			case from != "" || clear:
				res, err = svc.SetControls(cmd.Context(), dev, pkg, m)
			default:
				res, err = svc.Controls(cmd.Context(), dev, pkg)
			}
			if err != nil {
				return err
			}
			if export != "" {
				if res.Controls.Count() == 0 {
					return fmt.Errorf("%s on %s has no controller mapping to export", pkg, dev)
				}
				// On standard output the file is all there is: JSON and words would be in it.
				if err := core.WriteControlsFile(export, res.Controls, cmd.OutOrStdout()); err != nil || export == "-" {
					return err
				}
			}
			out := cmd.OutOrStdout()
			if g.jsonOut {
				// The file by its whole path; none for standard input, or for a mapping only shown or cleared.
				file := export + from
				if file != "" && file != "-" {
					file = absPath(file)
				} else {
					file = ""
				}
				return printJSON(out, controlsResult{ControlsResult: res, File: file})
			}
			switch {
			case export != "":
				fmt.Fprintf(out, "wrote the controller mapping of %s on %s to %s: %s\n", pkg, dev, export, res.Controls.Words())
			case from != "":
				fmt.Fprintf(out, "set the controller mapping of %s on %s: %s; the app takes it as it comes to the front\n", pkg, dev, res.Controls.Words())
			case clear:
				fmt.Fprintf(out, "cleared the controller mapping of %s on %s\n", pkg, dev)
			default:
				printControls(out, res)
			}
			return nil
		},
	}
	addSerial(c, &serial)
	c.Flags().StringVar(&export, "export", "", "write the mapping to `FILE`")
	c.Flags().StringVar(&from, "import", "", "put the mapping in `FILE` in the place of the app's")
	c.Flags().BoolVar(&clear, "clear", false, "remove the app's mapping")
	addJSON(c, g)
	return c
}

// printControls lists an app's mapping, a layout at a time: each control, its name for people, and where it presses.
func printControls(w io.Writer, res core.ControlsResult) {
	if res.Controls.Count() == 0 {
		fmt.Fprintf(w, "%s on %s has no controller mapping\n", res.Package, res.Serial)
		return
	}
	fmt.Fprintf(w, "controller mapping of %s on %s: %s\n", res.Package, res.Serial, res.Controls.Words())
	for _, layout := range []struct {
		name   string
		places []core.Place
	}{{core.ShapeLandscape, res.Controls.Landscape}, {core.ShapePortrait, res.Controls.Portrait}} {
		if len(layout.places) == 0 {
			continue
		}
		fmt.Fprintf(w, "  %s\n", layout.name)
		for _, p := range layout.places {
			// The file's name, which --import takes, then the words, then the place.
			fmt.Fprintf(w, "    %-13s %-18s %s\n", p.Control, core.ControlWords[p.Control], core.PlaceWords(p))
		}
	}
}
