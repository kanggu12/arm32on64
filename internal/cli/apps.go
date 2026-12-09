package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/kanggu12/arm32on64/internal/core"
)

// cmdInspect reads an app file.
func cmdInspect(g *globals) *cobra.Command {
	var icon string
	c := &cobra.Command{
		Use:   "inspect FILE",
		Short: "Say what an app file is and whether it needs packing",
		Long: `inspect reads an app file, a plain .apk or a bundle of split APKs (.apks, .xapk,
.apkm), without changing it: its name and version, the Android versions it asks
for, its native code and the engine it was made with, and whether it was packed
already.`,
		Args: exactArgs(1, "one app file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			info, err := newService(g).Inspect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if icon != "" {
				if len(info.IconPNG) == 0 {
					return fmt.Errorf("%s has no bitmap icon to write", args[0])
				}
				if err := os.WriteFile(icon, info.IconPNG, 0o644); err != nil {
					return err
				}
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), info)
			}
			printInfo(cmd.OutOrStdout(), info)
			return nil
		},
	}
	c.Flags().StringVar(&icon, "icon", "", "also write the app's icon to this PNG file")
	addJSON(c, g)
	return c
}

// printInfo writes what Inspect read, one fact a line.
func printInfo(w io.Writer, info core.ApkInfo) {
	fmt.Fprintf(w, "%s  %s  %s (%d)\n", info.Label, info.Package, orDash(info.VersionName), info.VersionCode)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "  file\t%s (%s)\n", info.Path, size(info.SizeBytes))
	fmt.Fprintf(tw, "  android\tminimum SDK %d, target SDK %d\n", info.MinSDK, info.TargetSDK)
	fmt.Fprintf(tw, "  native code\t%s\n", orDash(strings.Join(info.ABIs, ", ")))
	fmt.Fprintf(tw, "  engine\t%s\n", orDash(info.Engine))
	fmt.Fprintf(tw, "  needs packing\t%s\n", verdict(info))
	if len(info.Splits) > 0 {
		fmt.Fprintf(tw, "  splits\t%s\n", strings.Join(info.Splits, ", "))
	}
	if len(info.OBBs) > 0 {
		fmt.Fprintf(tw, "  expansion files\t%s\n", strings.Join(info.OBBs, ", "))
	}
	tw.Flush()
}

// verdict says in words whether an app needs packing.
func verdict(info core.ApkInfo) string {
	has32 := false
	for _, abi := range info.ABIs {
		if abi == "armeabi-v7a" || abi == "armeabi" {
			has32 = true
		}
	}
	switch {
	case info.Packed:
		return "no: packed already"
	case info.Has64:
		return "no: it has 64-bit code"
	case has32:
		return "yes: it only has 32-bit ARM code"
	case len(info.ABIs) == 0:
		return "no: it has no native code"
	}
	return "no: it has no 32-bit ARM code"
}

// orDash says "-" for an empty value.
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// size writes a byte count for people.
func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// packFlags are the flags pack and install share.
type packFlags struct {
	output  string   // -o
	hostABI string   // --host-abi
	set     []string // --set key=value
}

// add puts the flags on a command.
func (p *packFlags) add(c *cobra.Command, outputHelp string) {
	c.Flags().StringVarP(&p.output, "output", "o", "", outputHelp)
	c.Flags().StringVar(&p.hostABI, "host-abi", "", "arm64-v8a for phones; x86_64 makes a test build for an x86_64 emulator")
	c.Flags().StringArrayVar(&p.set, "set", nil, "a setting as key=value, written into the app (repeatable; see settings)")
}

// options turns the flags into pack options.
func (p *packFlags) options(input string) (core.PackOptions, error) {
	s, err := core.ParseSettings(p.set)
	if err != nil {
		return core.PackOptions{}, usageError{err}
	}
	if p.hostABI != "" && p.hostABI != "arm64-v8a" && p.hostABI != "x86_64" {
		return core.PackOptions{}, usageError{fmt.Errorf("--host-abi takes arm64-v8a or x86_64, not %q", p.hostABI)}
	}
	return core.PackOptions{Input: input, Output: p.output, HostABI: p.hostABI, Settings: s}, nil
}

// cmdPack packs an app file.
func cmdPack(g *globals) *cobra.Command {
	var pf packFlags
	c := &cobra.Command{
		Use:   "pack FILE",
		Short: "Write a packed copy of an app file",
		Long: `pack writes a copy of an app with only 32-bit ARM code that 64-bit-only phones
run: the runtime goes into its 64-bit library folder beside the app's own 32-bit
libraries, a target SDK too low for new Android is raised, and the app is signed
with this computer's key (made on first use; see key). A bundle of split APKs
gives an .apks file.`,
		Example: `  arm32on64 pack game.apk
  arm32on64 pack game.xapk -o game-packed.apks --set framerate=60`,
		Args: exactArgs(1, "one app file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts, err := pf.options(args[0])
			if err != nil {
				return err
			}
			res, err := newService(g).Pack(cmd.Context(), opts, progress(cmd, g))
			if err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), res)
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "packed %s: %s\n", res.Info.Label, res.Output)
			for _, ch := range res.Changes {
				fmt.Fprintf(w, "  %s\n", ch)
			}
			return nil
		},
	}
	pf.add(c, "the packed file; default: next to FILE, with -arm32on64 in its name")
	addJSON(c, g)
	return c
}

// progress prints each new step on stderr, unless the output is JSON for a program.
func progress(cmd *cobra.Command, g *globals) func(core.Step) {
	last := ""
	w := cmd.ErrOrStderr()
	return func(s core.Step) {
		if g.jsonOut || s.Name == last {
			return
		}
		last = s.Name
		fmt.Fprintf(w, "%s...\n", s.Name)
	}
}

// cmdSettings lists the settings.
func cmdSettings(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "settings",
		Short: "List the runtime's settings and their defaults",
		Long: `settings lists every setting: pack and install write them into an app with
--set key=value, and set changes them on a device without a new install.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var all []core.SettingInfo
			for _, k := range core.SettingKeys {
				info, _ := core.Setting(k)
				all = append(all, info)
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), all)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "KEY\tDEFAULT\tVALUES\tWHAT IT DOES")
			for _, s := range all {
				values := strings.Join(s.Values, "|")
				if s.Rate {
					values += "|<rate>"
				}
				what := s.Help
				if s.Packing {
					what += " (packing only)"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Key, s.Default, values, what)
			}
			return tw.Flush()
		},
	}
	addJSON(c, g)
	return c
}

// absPath is a path made absolute for messages, or as it was.
func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}
