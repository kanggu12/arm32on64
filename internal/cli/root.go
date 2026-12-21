// Package cli is the arm32on64 command line. Every command is one method of core.Service,
// the same one the terminal interface uses.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/live"
	"github.com/kanggu12/arm32on64/internal/shown"
	"github.com/kanggu12/arm32on64/internal/tui"
	"github.com/kanggu12/arm32on64/internal/version"
)

// Exit statuses.
const (
	exitOK          = 0   // done
	exitFailed      = 1   // the command ran and failed
	exitUsage       = 2   // the command line was wrong
	exitInterrupted = 130 // ctrl+c
)

// flags shared by every command.
type globals struct {
	runtime  string   // --runtime: a runtime bundle folder
	jsonOut  bool     // --json: machine-readable output, on the commands that print results
	steps    bool     // --steps: each step as a line of JSON on stderr, on the commands that report steps
	after    func()   // says that there is a new release; nil for a command that does not
	stopping stopping // what was said of a stop that takes its time
}

// newService is how commands get their service; tests replace it.
var newService = func(g *globals) core.Service {
	return live.New(live.Options{Version: version.String(), RuntimeDir: g.runtime})
}

// usageError marks an error in how the command was called.
type usageError struct{ error }

// Execute runs the command line and returns the exit status.
func Execute() int {
	// ctrl+c cancels the context: adb calls and packing stop and clean up their files. So
	// does a request to end, and the terminal going away, unless the person asked for the
	// command to outlive it (nohup).
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	// Output to a pipe nobody reads any more (`| head` that has read enough) stops the work
	// the same way, through closedPipe below.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Caught, so that such a write fails instead of killing the command before it cleans
	// up. The signal itself says nothing more: a pipe to adb that closes fails its write too,
	// and adb's own words say why.
	pipes := make(chan os.Signal, 1)
	signal.Notify(pipes, syscall.SIGPIPE)
	go func() {
		for range pipes {
		}
	}()
	// Asked twice, it ends at once, whatever it is in the middle of.
	go func() {
		<-ctx.Done()
		stop()
	}()
	g := &globals{}
	root := newRoot(g)
	// Results on stdout, messages on stderr, so a result can be piped.
	root.SetOut(closedPipe{os.Stdout, cancel})
	root.SetErr(closedPipe{os.Stderr, cancel})
	err := root.ExecuteContext(ctx)
	g.stopping.over()
	status := report(err, ctx, os.Stderr)
	if g.after != nil {
		g.after()
	}
	// A program that asked for JSON gets the failure as JSON too, where it reads the result. A
	// wrong command line may have been refused before its --json was reached.
	if g.jsonOut && status != exitOK || status == exitUsage && asksJSON(os.Args[1:]) {
		printFailure(os.Stdout, err, status)
	}
	return status
}

// asksJSON reports whether --json is among the arguments. What comes after -- is no flag.
func asksJSON(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "--json", "--json=true":
			return true
		}
	}
	return false
}

// closedPipe writes to stdout or stderr, and stops the command when nobody reads them any
// more: what is left to print has no reader, and the work it reports on would go on unseen.
type closedPipe struct {
	f    *os.File
	stop context.CancelFunc
}

func (p closedPipe) Write(b []byte) (int, error) {
	n, err := p.f.Write(b)
	// The reader went away; any other error is the caller's to handle.
	if errors.Is(err, syscall.EPIPE) {
		p.stop()
	}
	return n, err
}

// stopped is the word for work that the person stopped, with what is half in place if anything is, and where the half that
// is done is kept.
func stopped(err error) string {
	say := "stopped"
	if half := (*core.UnfinishedError)(nil); errors.As(err, &half) {
		say += ": " + half.Error()
	}
	if kept := (*core.KeptError)(nil); errors.As(err, &kept) {
		say += ". " + kept.Where()
	}
	return say
}

// lines is an error's words as they are shown: each of its lines, such as each of the failures of a refresh of several
// apps, on a line of its own, and nothing else in them that a terminal acts on.
func lines(s string) string {
	parts := strings.Split(s, "\n")
	for i, p := range parts {
		parts[i] = shown.Line(p)
	}
	return strings.Join(parts, "\n")
}

// report prints what an error means and gives the exit status for it.
func report(err error, ctx context.Context, w io.Writer) int {
	if err == nil {
		return exitOK
	}
	// Stopped by the person: whatever failed after that is a consequence, not news, but for data that is half in place.
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		fmt.Fprintln(w, "arm32on64:", lines(stopped(err)))
		return exitInterrupted
	}
	// The tool's name first, as other command-line tools put theirs. The message is one sentence, and the names it quotes
	// are anybody's.
	fmt.Fprintln(w, "arm32on64:", lines(err.Error()))
	var ue usageError
	msg := err.Error()
	// Ours, and cobra's own wordings for a wrong command line, which it gives no type.
	if errors.As(err, &ue) || strings.HasPrefix(msg, "unknown command") || strings.HasPrefix(msg, "unknown flag") ||
		strings.HasPrefix(msg, "unknown shorthand flag") || strings.Contains(msg, "arg(s)") || strings.HasPrefix(msg, "invalid argument") {
		fmt.Fprintln(w, `Run "arm32on64 --help" for the commands.`)
		return exitUsage
	}
	return exitFailed
}

// newRoot builds the command tree.
func newRoot(g *globals) *cobra.Command {
	root := &cobra.Command{
		Use:   "arm32on64",
		Short: "Run 32-bit Android apps on phones without 32-bit support",
		Long: `arm32on64 packs an Android app that only has 32-bit ARM code with a runtime that
runs that code on 64-bit-only phones, signs it, and installs it. The packed app is
still one app for every phone: a phone that runs 32-bit code keeps running the
app's own libraries.

Run it without a command in a terminal to open the interface.

Exit status: 0 done, 1 failed, 2 wrong command line, 130 stopped with ctrl+c.`,
		Version: version.String(),
		// report prints errors once, in one form; cobra would print the usage after each.
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// A script or a pipe gets an error, not an interface it cannot use.
			if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
				return usageError{errors.New("no command given, and no terminal for the interface")}
			}
			// The interface shows the same version as --version.
			tui.Version = version.String()
			// The marks the console can draw, each a single cell wide.
			tui.SetMarks(tui.MarksFor(runtime.GOOS, os.Getenv, consoleCodePage()))
			return tui.Run(cmd.Context(), newService(g))
		},
	}
	// The same line as the version command prints.
	root.SetVersionTemplate("arm32on64 {{.Version}}\n")
	// Global: pack, install and the interface all pack with it.
	root.PersistentFlags().StringVar(&g.runtime, "runtime", "", "runtime bundle folder to pack with, instead of the built-in one")
	// In the order a person uses them, which cobra would sort by letter: find a device, look at an app, pack it, then manage it.
	cobra.EnableCommandSorting = false
	root.AddCommand(
		cmdDevices(g), cmdInspect(g), cmdPack(g), cmdInstall(g), cmdScan(g), cmdMove(g), cmdBackup(g), cmdRestore(g),
		cmdList(g), cmdSet(g), cmdControls(g), cmdStart(g), cmdRefresh(g), cmdReport(g), cmdSettings(g), cmdKey(g), cmdUpdate(g), cmdVersion(g),
	)
	// Looked for while the command runs, and said under all that it prints.
	root.PersistentPreRun = func(cmd *cobra.Command, args []string) {
		// What is printed for people holds names from app files, devices and backups: none of it reaches the terminal as
		// a sequence it acts on. JSON goes past this, escaped (printJSON).
		root.SetOut(shown.NewWriter(root.OutOrStdout()))
		root.SetErr(shown.NewWriter(root.ErrOrStderr()))
		g.after = lookForRelease(cmd, g)
	}
	// Wrong arguments are a usage error, whatever cobra calls them.
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		// A mistyped command is what is wrong, not its flags, which are then looked up on the group.
		if c.HasSubCommands() && c.Flags().NArg() > 0 {
			return cobra.NoArgs(c, c.Flags().Args())
		}
		return usageError{err}
	})
	// Shell completion still works; it just does not crowd the list of commands.
	root.CompletionOptions.HiddenDefaultCmd = true
	// After every command added above, so it reaches them.
	fitHelp(root)
	// Last: shell completion and help are commands by now, with texts of their own.
	refuseUnknown(root)
	return root
}

// refuseUnknown makes a word that is no command a wrong command line wherever one is
// expected. By itself, cobra answers one under a group such as key, and after help, with a
// help text and status 0: a script with a typo in it would take its work for done.
func refuseUnknown(root *cobra.Command) {
	// Cobra adds these two only when it runs.
	root.InitDefaultCompletionCmd()
	root.InitDefaultHelpCmd()
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			walk(sub)
		}
		// A group without a command is still asked what it has: its help.
		if c.HasSubCommands() && !c.Runnable() {
			c.Args = cobra.NoArgs
			c.RunE = func(cmd *cobra.Command, args []string) error { return cmd.Help() }
		}
		if c.Name() == "help" {
			// It names a command, with every word.
			c.Args = func(cmd *cobra.Command, args []string) error {
				if _, rest, err := root.Find(args); err != nil || len(rest) > 0 {
					return usageError{fmt.Errorf("unknown command %q for %q", strings.Join(args, " "), root.Name())}
				}
				return nil
			}
		}
	}
	walk(root)
}

// isTerminal reports whether f is a terminal.
func isTerminal(f *os.File) bool { return f != nil && term.IsTerminal(int(f.Fd())) }

// addJSON adds --json to a command that prints results.
func addJSON(c *cobra.Command, g *globals) {
	c.Flags().BoolVar(&g.jsonOut, "json", false, "print the result as JSON")
}

// addSteps adds --steps to a command that reports its steps as it goes: a program that shows them, such as arm32on64's
// app on the phone, reads them from stderr as they come, a line of JSON each, while the result comes on stdout.
func addSteps(c *cobra.Command, g *globals) {
	c.Flags().BoolVar(&g.steps, "steps", false, "write each step to stderr as it happens, as a line of JSON")
}

// printJSON writes v as indented JSON, the values exactly as they are, with whatever a terminal would act on escaped.
func printJSON(w io.Writer, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	// Indented: read by people as often as by programs, and jq takes either.
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	// Past the filter for people's text, which would change the values.
	_, err := shown.Raw(w).Write(shown.JSON(b.Bytes()))
	return err
}

// exactArgs is cobra.ExactArgs as a usage error with words of this tool.
func exactArgs(n int, what string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != n {
			return usageError{fmt.Errorf("%s takes %s", cmd.Name(), what)}
		}
		return nil
	}
}

// cmdVersion prints the version.
func cmdVersion(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), map[string]string{"version": version.String()})
			}
			fmt.Fprintln(cmd.OutOrStdout(), "arm32on64", version.String())
			return nil
		},
	}
	addJSON(c, g)
	return c
}
