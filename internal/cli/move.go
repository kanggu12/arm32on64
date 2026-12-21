package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/kanggu12/arm32on64/internal/core"
)

// cmdScan lists the apps on a phone that need packing for a newer one.
func cmdScan(g *globals) *cobra.Command {
	var serial string
	c := &cobra.Command{
		Use:   "scan",
		Short: "Find the apps on a phone that a 64-bit-only phone runs only packed",
		Long: `scan looks through the apps on a phone for the ones that only have 32-bit ARM
code, and the packed ones: what move and backup take. DATA says how much of an
app's data comes along: all of it; part of it, for an app that names files to
leave out; its shared files alone, for one that keeps the rest out of Android's
backups; or all of it once refresh has been there, for one packed by 0.1 or 0.2.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			svc := newService(g)
			// The old phone, when the new one is connected too: the new one has none of them.
			dev, err := pickOld(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			apps, err := svc.Scan(cmd.Context(), dev, progress(cmd, g))
			if err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), apps)
			}
			if len(apps) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "no app on %s needs packing\n", dev)
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "PACKAGE\tNAME\tVERSION\tSIZE\tDATA\tPACKED BY")
			for _, a := range apps {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", a.App.Package, a.App.Label, orDash(a.App.VersionName), appSize(a.App.SizeBytes), a.Data.Word(), orDash(a.App.PackedBy))
			}
			return tw.Flush()
		},
	}
	addOldSerial(c, &serial)
	addJSON(c, g)
	addSteps(c, g)
	return c
}

// appSize is size, and a dash for an app whose files could not be read.
func appSize(n int64) string {
	if n == 0 {
		return "-"
	}
	return size(n)
}

// pickOld is pickDevice for a command that takes apps from a phone: of several, the only one that runs 32-bit code.
func pickOld(ctx context.Context, s core.Service, serial string) (string, error) {
	dev, err := pickDevice(ctx, s, serial)
	var several usageError
	if !errors.As(err, &several) {
		return dev, err
	}
	old, _, perr := pickPair(ctx, s, "", "")
	if perr != nil {
		return "", err
	}
	return old, nil
}

// pickPair returns the device to move an app from and the one to move it to: the ones given, and otherwise the one that
// runs 32-bit code and the one that does not.
func pickPair(ctx context.Context, s core.Service, from, to string) (string, string, error) {
	if from != "" && to != "" {
		return from, to, nil
	}
	devices, err := s.Devices(ctx, nil)
	if err != nil {
		return "", "", err
	}
	// The one named is none of the candidates for the other.
	var olds, news, why []string
	for _, d := range devices {
		switch {
		case d.Serial == from || d.Serial == to:
		case d.State != "device":
			why = append(why, core.NotReady(d))
		case d.Supports32:
			olds = append(olds, d.Serial)
		default:
			news = append(news, d.Serial)
		}
	}
	// With one of the two given, any other device is the other one, unless one that is not ready yet may be meant.
	pick := func(given string, likely, others []string) string {
		switch {
		case given != "":
			return given
		case len(likely) == 1:
			return likely[0]
		case len(likely) == 0 && len(others) == 1 && len(why) == 0 && (from != "" || to != ""):
			return others[0]
		}
		return ""
	}
	old, next := pick(from, olds, news), pick(to, news, olds)
	if old != "" && next != "" {
		return old, next, nil
	}
	if n := len(devices); n < 2 {
		words := "move needs both phones connected, and adb sees one: connect the other, or take the app over in two steps with `arm32on64 backup` and `arm32on64 restore`"
		if n == 0 {
			words = "no device is connected: plug in both phones with USB debugging on"
		}
		return "", "", errors.New(words)
	}
	if len(why) > 0 {
		return "", "", errors.New(why[0])
	}
	return "", "", usageError{fmt.Errorf("%d devices are connected (%s): say which is which with --from and --to", len(devices), stateList(devices))}
}

// askReplace asks the person at the terminal whether data on the device may be replaced; false where nobody can answer.
// Tests replace it.
var askReplace = func(cmd *cobra.Command, e *core.HasDataError) bool {
	if !isTerminal(os.Stdin) || !isTerminal(os.Stderr) {
		return false
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "%s. Replace it? [y/N] ", e.Error())
	// Beside it: ctrl+c ends the context, and the read itself knows nothing of that.
	said := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		said <- line
	}()
	select {
	case line := <-said:
		answer := strings.ToLower(strings.TrimSpace(line))
		return answer == "y" || answer == "yes"
	case <-cmd.Context().Done():
		// The line that enter did not end.
		fmt.Fprintln(cmd.ErrOrStderr())
		return false
	}
}

// replacing runs a restore, and once more with leave to replace data when the person gives it.
func replacing(cmd *cobra.Command, g *globals, replace *bool, run func() error) error {
	err := run()
	var half *core.UnfinishedError
	if errors.As(err, &half) && !errors.As(err, new(*core.KeptError)) && !*replace {
		// Run again as it was, it would be refused for the half that is there.
		return &core.UnfinishedError{Err: fmt.Errorf("%w (add --replace: some of the data is there by now)", err)}
	}
	var has *core.HasDataError
	if !errors.As(err, &has) || *replace {
		return err
	}
	if !g.jsonOut && askReplace(cmd, has) {
		*replace = true
		return run()
	}
	return fmt.Errorf("%w: --replace lets it", err)
}

// cmdBackup writes an app and its data into a file.
func cmdBackup(g *globals) *cobra.Command {
	var serial string
	var opts core.BackupOptions
	c := &cobra.Command{
		Use:   "backup PACKAGE",
		Short: "Save an app on a phone and its data into one file",
		Long: `backup copies an app with its data, its expansion files and, for a packed app, its
settings into one file, which restore puts on any phone. It changes nothing on
the phone. An app that is not packed yet is backed up by Android, which asks on
the phone first. Folders in the shared storage that have the app's package name
come along; --folder adds others.`,
		Example: `  arm32on64 backup com.example.game
  arm32on64 backup com.example.game -o game.backup.zip --folder ExampleGame
  arm32on64 backup com.example.game --no-app`,
		Args: exactArgs(1, "one package name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkPackage(args[0]); err != nil {
				return err
			}
			svc := newService(g)
			dev, err := pickOld(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			res, err := svc.Backup(cmd.Context(), dev, args[0], opts, progress(cmd, g))
			if err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), res)
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "backed up %s %s: %s (%s)\n", res.Saved.Label, orDash(res.Saved.VersionName), res.Path, size(res.Size))
			printSaved(w, res.Saved)
			return nil
		},
	}
	c.Flags().StringVarP(&opts.Output, "output", "o", "", "the file to write, or a folder for it; default: named after the app and the day")
	c.Flags().BoolVar(&opts.NoApp, "no-app", false, "leave the app out, and save its data alone")
	addFolders(c, &opts.Folders)
	addOldSerial(c, &serial)
	addJSON(c, g)
	addSteps(c, g)
	return c
}

// addFolders adds --folder to a command that takes an app's data.
func addFolders(c *cobra.Command, folders *[]string) {
	c.Flags().StringArrayVar(folders, "folder", nil, "also take this folder of the phone's shared storage (repeatable)")
}

// printSaved says what is in a backup, and what is not.
func printSaved(w io.Writer, s core.Saved) {
	printCounts(w, s.Files, s.Bytes, s.Folders, s.FolderFiles, s.FolderBytes)
	for _, m := range s.Missing {
		fmt.Fprintf(w, "  not in it: %s\n", m)
	}
}

// printCounts says how much data there is for inside the app, and in which folders of the shared storage how much, apart:
// backup and restore count the same of the same file.
func printCounts(w io.Writer, files, bytes int64, folders []string, folderFiles, folderBytes int64) {
	count := func(n int64) string {
		if n == 1 {
			return "1 file"
		}
		return fmt.Sprintf("%d files", n)
	}
	if files > 0 {
		fmt.Fprintf(w, "  %s of data in %s\n", size(bytes), count(files))
	}
	if len(folders) == 0 {
		return
	}
	word := "the folder "
	if len(folders) > 1 {
		word = "the folders "
	}
	line := "  with " + word + strings.Join(folders, ", ")
	if folderFiles > 0 {
		line += fmt.Sprintf(": %s in %s", size(folderBytes), count(folderFiles))
	}
	fmt.Fprintln(w, line)
}

// cmdRestore puts a backup on a device.
func cmdRestore(g *globals) *cobra.Command {
	var serial string
	var set []string
	var opts core.RestoreOptions
	c := &cobra.Command{
		Use:   "restore FILE",
		Short: "Put an app and its data from a backup on a device",
		Long: `restore packs the app in a backup for the device, installs it and puts its data in
place, so that it goes on where it was. Data the app has on the device already is
replaced only when you say so. Where anything fails on the way, the app has the
data it had.`,
		Example: `  arm32on64 restore com.example.game-2026-12-17.backup.zip
  arm32on64 restore game.backup.zip --set framerate=60 --replace`,
		Args: exactArgs(1, "one backup file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := core.ParseSettings(set)
			if err != nil {
				return usageError{err}
			}
			opts.Settings = s
			svc := newService(g)
			dev, err := pickDevice(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			var res core.RestoreResult
			err = replacing(cmd, g, &opts.Replace, func() (err error) {
				res, err = svc.Restore(cmd.Context(), dev, args[0], opts, progress(cmd, g))
				return err
			})
			if err != nil {
				madeKey(cmd, res)
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), res)
			}
			printRestored(cmd, "restored", "on", res)
			return nil
		},
	}
	c.Flags().BoolVar(&opts.NoApp, "no-app", false, "put the data into the app that is on the device, and install nothing")
	c.Flags().StringArrayVar(&opts.Folders, "folder", nil, "also put this folder of the backup in the shared storage, one not named after the app (repeatable)")
	addRestoreFlags(c, &opts.Replace, &opts.OtherPublisher, &set)
	addSerial(c, &serial)
	addJSON(c, g)
	addSteps(c, g)
	return c
}

// addRestoreFlags adds what restore and move share.
func addRestoreFlags(c *cobra.Command, replace, other *bool, set *[]string) {
	c.Flags().BoolVar(replace, "replace", false, "replace the data the app has on the device")
	addOtherPublisher(c, other)
	c.Flags().StringArrayVar(set, "set", nil, "a setting as key=value for the app there (repeatable; see settings)")
}

// addOtherPublisher adds --other-publisher to a command that installs an app over one that may be there.
func addOtherPublisher(c *cobra.Command, other *bool) {
	c.Flags().BoolVar(other, "other-publisher", false, "install over a packed app made from another publisher's app, which then gets its data")
}

// madeKey says that the install made the signing key, after whatever came of it.
func madeKey(cmd *cobra.Command, res core.RestoreResult) {
	if res.Install != nil {
		newKey(cmd, res.Install.Pack)
	}
}

// printRestored says what a restore did.
func printRestored(cmd *cobra.Command, how, where string, res core.RestoreResult) {
	w := cmd.OutOrStdout()
	fmt.Fprintf(w, "%s %s %s %s %s\n", how, res.Saved.Label, orDash(res.Saved.VersionName), where, res.Serial)
	if res.Install != nil {
		for _, ch := range res.Install.Pack.Changes {
			fmt.Fprintf(w, "  %s\n", ch)
		}
		if res.Install.Storage {
			fmt.Fprintf(w, "  %s\n", core.StorageGiven)
		}
		for _, o := range res.Install.OBBs {
			fmt.Fprintf(w, "  copied %s\n", o)
		}
	}
	// What was put in place, counted as backup counts it.
	printCounts(w, res.Files, res.Bytes, res.Folders, res.FolderFiles, res.FolderBytes)
	for _, m := range res.Saved.Missing {
		fmt.Fprintf(w, "  not in it: %s\n", m)
	}
	if res.Storage {
		fmt.Fprintf(w, "  %s\n", core.StorageForFolders)
	}
	for _, n := range res.Notes {
		fmt.Fprintf(w, "  %s\n", n)
	}
	madeKey(cmd, res)
}

// cmdMove takes an app from one phone to another.
func cmdMove(g *globals) *cobra.Command {
	var from, to string
	var set []string
	var opts core.MoveOptions
	c := &cobra.Command{
		Use:   "move PACKAGE",
		Short: "Take an app and its data from the old phone to the new one",
		Long: `move takes an app with its data from a phone to another, where it goes on where it
was: backup on the one and restore on the other, in one go. The app on the old
phone stays as it is. With both phones connected, the old one is the one that runs
32-bit code; --from and --to name them otherwise.`,
		Example: `  arm32on64 move com.example.game
  arm32on64 move com.example.game --from 0123456789 --keep game.backup.zip`,
		Args: exactArgs(1, "one package name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkPackage(args[0]); err != nil {
				return err
			}
			s, err := core.ParseSettings(set)
			if err != nil {
				return usageError{err}
			}
			opts.Settings = s
			svc := newService(g)
			old, next, err := pickPair(cmd.Context(), svc, from, to)
			if err != nil {
				return err
			}
			var res core.MoveResult
			err = replacing(cmd, g, &opts.Replace, func() (err error) {
				res, err = svc.Move(cmd.Context(), old, next, args[0], opts, progress(cmd, g))
				return err
			})
			if err != nil {
				madeKey(cmd, res.RestoreResult)
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), res)
			}
			printRestored(cmd, "moved", "to", res.RestoreResult)
			if res.Kept != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "  kept the backup at %s\n", res.Kept)
			}
			return nil
		},
	}
	c.Flags().StringVar(&from, "from", "", "the phone the app is on, as devices lists it")
	c.Flags().StringVar(&to, "to", "", "the phone it goes to")
	c.Flags().StringVar(&opts.Keep, "keep", "", "also keep the backup in this file")
	addFolders(c, &opts.Folders)
	addRestoreFlags(c, &opts.Replace, &opts.OtherPublisher, &set)
	addJSON(c, g)
	addSteps(c, g)
	return c
}

// cmdRefresh gives packed apps the current runtime.
func cmdRefresh(g *globals) *cobra.Command {
	var serial string
	var set []string
	c := &cobra.Command{
		Use:   "refresh [PACKAGE]...",
		Short: "Give packed apps on a device the runtime of this version",
		Long: `refresh packs an app that is on a device again with the runtime of this version
and updates it there. It needs no app file, and the app keeps its data and its
settings. Without a package it takes every app that an older version packed, or
that does not get as far as saying which version did.`,
		Example: `  arm32on64 refresh
  arm32on64 refresh com.example.game --set hud=on`,
		Args: func(cmd *cobra.Command, args []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := core.ParseSettings(set)
			if err != nil {
				return usageError{err}
			}
			for _, pkg := range args {
				if err := checkPackage(pkg); err != nil {
					return err
				}
			}
			svc := newService(g)
			dev, err := pickDevice(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				apps, err := svc.List(cmd.Context(), dev)
				if err != nil {
					return err
				}
				for _, a := range apps {
					if a.Refreshable() {
						args = append(args, a.Package)
					}
				}
				if len(args) == 0 && !g.jsonOut {
					fmt.Fprintf(cmd.OutOrStdout(), "every packed app on %s has the runtime of this version\n", dev)
				}
			}
			out := []core.InstallResult{}
			// One app that fails keeps no other from its update.
			var failed []error
			for i, pkg := range args {
				if err := cmd.Context().Err(); err != nil {
					// Stopped as the one before ended well.
					return err
				}
				if len(args) > 1 && !g.jsonOut {
					// The steps under it are the same for each.
					fmt.Fprintf(cmd.ErrOrStderr(), "%s (%d of %d)\n", pkg, i+1, len(args))
				}
				res, err := svc.Refresh(cmd.Context(), dev, pkg, s, progress(cmd, g))
				if err != nil && cmd.Context().Err() != nil {
					return err
				}
				if err != nil {
					newKey(cmd, res.Pack)
					// With several, which one it was.
					if len(args) > 1 && !strings.Contains(err.Error(), pkg) {
						err = fmt.Errorf("%s: %w", pkg, err)
					}
					failed = append(failed, err)
					continue
				}
				out = append(out, res)
				if g.jsonOut {
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "refreshed %s %s on %s (its data kept)\n", res.Pack.Info.Label, orDash(res.Pack.Info.VersionName), dev)
				for _, ch := range res.Pack.Changes {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", ch)
				}
				printShadowed(cmd.OutOrStdout(), res)
				newKey(cmd, res.Pack)
			}
			if len(failed) > 0 {
				return errors.Join(failed...)
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), out)
			}
			return nil
		},
	}
	c.Flags().StringArrayVar(&set, "set", nil, "a setting as key=value, written into the app (repeatable; see settings)")
	addSerial(c, &serial)
	addJSON(c, g)
	addSteps(c, g)
	return c
}
