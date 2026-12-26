package cli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/kanggu12/arm32on64/internal/core"
)

// cmdUpdate updates arm32on64 itself.
func cmdUpdate(g *globals) *cobra.Command {
	check := false
	c := &cobra.Command{
		Use:   "update",
		Short: "Update arm32on64 itself to the newest release",
		Long: `update downloads the newest release of arm32on64 from GitHub, holds it against the
release's checksums, and puts it in place of the one that runs. The signing key and
the apps on your phones stay as they are; refresh gives the apps the new runtime.

In arm32on64's container image, whose program cannot be replaced, update says which
image to pull instead.

Once a day at most, a command in a terminal looks whether there is a new release, and
says so. Set ARM32ON64_NO_UPDATE_CHECK=1 to keep it from looking.`,
		Example: `  arm32on64 update
  arm32on64 update --check`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			w := cmd.OutOrStdout()
			if check {
				r, err := newService(g).LatestRelease(cmd.Context(), true)
				switch {
				case err != nil:
					return err
				case g.jsonOut:
					return printJSON(w, r)
				case r.Newer && r.Source:
					fmt.Fprintf(w, "arm32on64 %s is out, and this was built from the source (%s)\n  what is new: %s\n", r.Version, r.Running, r.Page)
				case r.Newer && r.Image != "":
					fmt.Fprint(w, pullLines(r.Version, r.Running, r.Image, r.Page))
				case r.Newer:
					fmt.Fprintf(w, "arm32on64 %s is out, and this is %s: `arm32on64 update` installs it\n  what is new: %s\n", r.Version, r.Running, r.Page)
				default:
					fmt.Fprintf(w, "arm32on64 %s is the newest release, and this is %s\n", r.Version, r.Running)
				}
				return nil
			}
			res, err := newService(g).UpdateTool(cmd.Context(), progress(cmd, g))
			switch {
			case err != nil:
				return err
			case g.jsonOut:
				return printJSON(w, res)
			case res.Newest != "":
				fmt.Fprint(w, pullLines(res.Newest, res.From, res.Image, res.Page))
			case res.From == res.To:
				fmt.Fprintf(w, "arm32on64 %s is the newest release\n", res.To)
			default:
				fmt.Fprintf(w, "updated arm32on64 from %s to %s in %s\n  what is new: %s\n", res.From, res.To, res.Path, res.Page)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&check, "check", false, "say whether there is a newer release, and change nothing")
	addJSON(c, g)
	addSteps(c, g)
	return c
}

// lookTime is how long looking for a new release may take, from the start of the command it goes on beside.
const lookTime = 2 * time.Second

// tellsOfReleases reports whether a command says that there is a new release: to a person at a terminal, who asked for
// something else, and to no script. Tests replace it.
var tellsOfReleases = func(cmd *cobra.Command, g *globals) bool {
	switch cmd.Name() {
	case "arm32on64", "update": // the interface and this one say it themselves
		return false
	case "version", "help": // over in no time, which looking would not be
		return false
	}
	return !g.jsonOut && isTerminal(os.Stdout) && isTerminal(os.Stderr) && os.Getenv("CI") == ""
}

// lookForRelease looks for a new release beside the command that runs, at most once a day, and returns what says so when
// the command is over, done or failed: a new release may be what it takes.
func lookForRelease(cmd *cobra.Command, g *globals) func() {
	if !tellsOfReleases(cmd, g) {
		return nil
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), lookTime)
	found := make(chan core.Release, 1)
	go func() {
		// Not finding out is no news.
		r, _ := newService(g).LatestRelease(ctx, false)
		found <- r
	}()
	return func() {
		defer cancel()
		switch r := <-found; {
		case !r.Fresh || !r.Newer:
		case r.Image != "":
			// In the container image the same line names the image that has it.
			fmt.Fprintf(cmd.ErrOrStderr(), "\n%s\n", pullWords(r.Version, r.Running, r.Image))
		default:
			fmt.Fprintf(cmd.ErrOrStderr(), "\narm32on64 %s is out, and this is %s: `arm32on64 update` installs it\n", r.Version, r.Running)
		}
	}
}

// pullWords says, in arm32on64's container image, that a newer release is out, and the pulls that bring it: of the
// image's untagged name, which the guide's commands and the compose file run, and with the compose file.
func pullWords(newest, running, image string) string {
	return fmt.Sprintf("arm32on64 %s is out, and this image is %s: `docker pull %s`, or `docker compose pull`, brings it",
		newest, running, image)
}

// pullLines are pullWords, the tag that stays with that release, and where its notes are.
func pullLines(newest, running, image, page string) string {
	return fmt.Sprintf("%s\n  pinned to it: %s:%s\n  what is new: %s\n", pullWords(newest, running, image), image, newest, page)
}
