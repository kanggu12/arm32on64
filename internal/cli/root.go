// Package cli is the arm32on64 command line. Every command is one method of core.Service,
// the same one the terminal interface uses.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/live"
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
	runtime string // --runtime: a runtime bundle folder
	jsonOut bool   // --json: machine-readable output, on the commands that print results
}

// newService is how commands get their service; tests replace it.
var newService = func(g *globals) core.Service {
	return live.New(live.Options{Version: version.String(), RuntimeDir: g.runtime})
}

// usageError marks an error in how the command was called.
type usageError struct{ error }

// Execute runs the command line and returns the exit status.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	root := newRoot(&globals{})
	root.SetOut(os.Stdout)
	root.SetErr(os.Stderr)
	err := root.ExecuteContext(ctx)
	return report(err, ctx, os.Stderr)
}

// report prints what an error means and gives the exit status for it.
func report(err error, ctx context.Context, w io.Writer) int {
	if err == nil {
		return exitOK
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		fmt.Fprintln(w, "arm32on64: stopped")
		return exitInterrupted
	}
	fmt.Fprintln(w, "arm32on64:", err)
	var ue usageError
	msg := err.Error()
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
		Version:       version.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
				return usageError{errors.New("no command given, and no terminal for the interface")}
			}
			tui.Version = version.String()
			return tui.Run(newService(g))
		},
	}
	root.SetVersionTemplate("arm32on64 {{.Version}}\n")
	root.PersistentFlags().StringVar(&g.runtime, "runtime", "", "runtime bundle folder to pack with, instead of the built-in one")
	root.AddCommand(
		cmdDevices(g), cmdInspect(g), cmdPack(g), cmdInstall(g), cmdList(g), cmdSet(g), cmdStart(g),
		cmdReport(g), cmdSettings(g), cmdKey(g), cmdVersion(),
	)
	// Wrong arguments are a usage error, whatever cobra calls them.
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error { return usageError{err} })
	// Shell completion still works; it just does not crowd the list of commands.
	root.CompletionOptions.HiddenDefaultCmd = true
	fitHelp(root)
	return root
}

// isTerminal reports whether f is a terminal.
func isTerminal(f *os.File) bool { return f != nil && term.IsTerminal(int(f.Fd())) }

// addJSON adds --json to a command that prints results.
func addJSON(c *cobra.Command, g *globals) {
	c.Flags().BoolVar(&g.jsonOut, "json", false, "print the result as JSON")
}

// printJSON writes v as indented JSON.
func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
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
func cmdVersion() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), "arm32on64", version.String())
			return nil
		},
	}
}
