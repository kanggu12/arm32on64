package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/shown"
)

// cmdInspect reads an app file.
func cmdInspect(g *globals) *cobra.Command {
	var icon string
	c := &cobra.Command{
		Use:   "inspect FILE",
		Short: "Say what an app file is and whether it needs packing",
		Long: `inspect reads an app file, a plain .apk or a bundle of split APKs (.apks, .xapk,
.apkm), without changing it: its name and version, the Android versions it asks
for, its native code and the engine it was made with, whether its 32-bit code
needs Vulkan, and whether it was packed already.`,
		Args: exactArgs(1, "one app file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Reading only: inspect never changes the file it is given.
			info, err := newService(g).Inspect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			// What the app is comes first: an icon that cannot be written hides none of it.
			if g.jsonOut {
				if err := printJSON(cmd.OutOrStdout(), info); err != nil {
					return err
				}
			} else {
				printInfo(cmd.OutOrStdout(), info)
			}
			if icon == "" {
				return nil
			}
			// An app with only a vector icon has no picture to write.
			if len(info.IconPNG) == 0 {
				return fmt.Errorf("%s has no bitmap icon to write", args[0])
			}
			return writeIcon(cmd, icon, info.IconPNG)
		},
	}
	c.Flags().StringVar(&icon, "icon", "", "also write the app's icon to this PNG file")
	addJSON(c, g)
	return c
}

// pngMagic is how every PNG file starts.
const pngMagic = "\x89PNG\r\n\x1a\n"

// writeIcon writes the app's icon to path. An earlier PNG there is replaced, and said so
// on stderr beside the result; any other file is someone's, and is refused.
func writeIcon(cmd *cobra.Command, path string, png []byte) error {
	replaced := false
	if _, err := os.Lstat(path); err == nil {
		head := make([]byte, len(pngMagic))
		f, err := os.Open(path)
		if err == nil {
			_, err = io.ReadFull(f, head)
			f.Close()
		}
		if err != nil || string(head) != pngMagic {
			return fmt.Errorf("%s exists and is not a PNG: remove it or choose another name", path)
		}
		replaced = true
	}
	// Readable by all, as any picture a person saves.
	if err := os.WriteFile(path, png, 0o644); err != nil {
		return err
	}
	if replaced {
		fmt.Fprintf(cmd.ErrOrStderr(), "arm32on64: replaced %s\n", path)
	}
	return nil
}

// printInfo writes what Inspect read, one fact a line.
func printInfo(w io.Writer, info core.ApkInfo) {
	// The app as a person names it first, then what Android knows it by.
	fmt.Fprintf(w, "%s  %s  %s (%d)\n", info.Label, info.Package, orDash(info.VersionName), info.VersionCode)
	// Labels in one column, values in the next.
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "  file\t%s (%s)\n", info.Path, size(info.SizeBytes))
	fmt.Fprintf(tw, "  android\tminimum SDK %d, target SDK %d\n", info.MinSDK, info.TargetSDK)
	fmt.Fprintf(tw, "  native code\t%s\n", orDash(strings.Join(info.ABIs, ", ")))
	fmt.Fprintf(tw, "  engine\t%s\n", orDash(info.Engine))
	// For 32-bit ARM code alone, which the runtime runs: whether it gets Vulkan with the setting at its default.
	if slices.ContainsFunc(info.ABIs, func(abi string) bool { return abi == "armeabi-v7a" || abi == "armeabi" }) {
		vulkan := "not needed: it gets Vulkan with vulkan=on"
		if info.Vulkan != "" {
			vulkan = "needed, as " + info.Vulkan + ": it gets Vulkan with vulkan at auto"
		}
		fmt.Fprintf(tw, "  vulkan\t%s\n", vulkan)
	}
	// The service's own verdict, so that the command and the interface say the same.
	needs := "no: "
	verdict, why := info.Verdict()
	if verdict == core.NeedsPacking {
		needs = "yes: "
	}
	fmt.Fprintf(tw, "  needs packing\t%s\n", needs+why)
	// Splits and expansion files only when there are any: most apps have neither.
	if len(info.Splits) > 0 {
		fmt.Fprintf(tw, "  splits\t%s\n", strings.Join(info.Splits, ", "))
	}
	if len(info.OBBs) > 0 {
		fmt.Fprintf(tw, "  expansion files\t%s\n", strings.Join(info.OBBs, ", "))
	}
	if line := info.LeftOut(); line != "" {
		what, files, _ := strings.Cut(line, ": ")
		fmt.Fprintf(tw, "  %s\t%s\n", what, files)
	}
	tw.Flush()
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
	// Binary units, as file managers count; one decimal where it tells something.
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	// One alone, as the file counts beside it say "1 file".
	if n == 1 {
		return "1 byte"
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
	// -o means a different thing for pack (the file) and install (a copy to keep).
	c.Flags().StringVarP(&p.output, "output", "o", "", outputHelp)
	c.Flags().StringVar(&p.hostABI, "host-abi", "", "arm64-v8a for phones; x86_64 makes a test build for an x86_64 emulator")
	// StringArray, not StringSlice: a value with a comma stays one value.
	c.Flags().StringArrayVar(&p.set, "set", nil, "a setting as key=value, written into the app (repeatable; see settings)")
}

// options turns the flags into pack options.
func (p *packFlags) options(input string) (core.PackOptions, error) {
	// Wrong settings are a wrong command line: found before any work starts.
	s, err := core.ParseSettings(p.set)
	if err != nil {
		return core.PackOptions{}, usageError{err}
	}
	// "" lets the service choose: arm64-v8a for pack, the device's own for install.
	if p.hostABI != "" && p.hostABI != "arm64-v8a" && p.hostABI != "x86_64" {
		return core.PackOptions{}, usageError{fmt.Errorf("--host-abi takes arm64-v8a or x86_64, not %q", p.hostABI)}
	}
	return core.PackOptions{Input: input, Output: p.output, HostABI: p.hostABI, Settings: s}, nil
}

// cmdPack packs an app file.
func cmdPack(g *globals) *cobra.Command {
	var pf packFlags
	var dryRun bool
	c := &cobra.Command{
		Use:   "pack FILE",
		Short: "Write a packed copy of an app file",
		Long: `pack writes a copy of an app with only 32-bit ARM code that 64-bit-only phones
run: the runtime goes into its 64-bit library folder beside the app's own 32-bit
libraries, a target SDK too low for new Android is raised, and the app is signed
with this computer's key (made on first use; see key). A bundle of split APKs
gives an .apks file. --dry-run says what packing would change, and writes
nothing.`,
		Example: `  arm32on64 pack game.apk
  arm32on64 pack game.xapk -o game-packed.apks --set framerate=60
  arm32on64 pack game.apk --dry-run --host-abi x86_64`,
		Args: exactArgs(1, "one app file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts, err := pf.options(args[0])
			if err != nil {
				return err
			}
			// The plan, a line for each that pack prints once it has packed: what the interface shows.
			if dryRun {
				plan, err := newService(g).Plan(cmd.Context(), opts)
				if err != nil {
					return err
				}
				if g.jsonOut {
					return printJSON(cmd.OutOrStdout(), plan)
				}
				w := cmd.OutOrStdout()
				fmt.Fprintf(w, "packing %s for %s (a dry run: nothing was written):\n", args[0], plan.HostABI)
				for _, ch := range plan.Changes {
					fmt.Fprintf(w, "  %s\n", ch)
				}
				return nil
			}
			// Steps on stderr as they happen, the result on stdout at the end.
			res, err := newService(g).Pack(cmd.Context(), opts, progress(cmd, g))
			if err != nil {
				newKey(cmd, res)
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), res)
			}
			w := cmd.OutOrStdout()
			// Where the file went, then every change made to the app.
			fmt.Fprintf(w, "packed %s: %s%s\n", res.Info.Label, res.Output, replacedWords(res))
			for _, ch := range res.Changes {
				fmt.Fprintf(w, "  %s\n", ch)
			}
			newKey(cmd, res)
			return nil
		},
	}
	pf.add(c, "the packed file; default: next to FILE, with -arm32on64 in its name")
	c.Flags().BoolVar(&dryRun, "dry-run", false, "say what packing would change, and write nothing")
	addJSON(c, g)
	addSteps(c, g)
	return c
}

// replacedWords says, after the output's name, that it replaced an earlier packed file.
func replacedWords(res core.PackResult) string {
	if res.Replaced {
		return " (replaced the packed app that was there)"
	}
	return ""
}

// newKey says, the one time packing made the signing key, where it is and why to keep a
// copy, even when packing or the install failed after it, on stderr beside the steps: the result on stdout stays the result.
func newKey(cmd *cobra.Command, res core.PackResult) {
	if res.NewKey == "" {
		return
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "arm32on64: made this computer's signing key at %s; updates of the apps it signs must be "+
		"signed with it too, so keep a copy with `arm32on64 key export FILE`\n", res.NewKey)
}

// stopTime is how long a command may take to stop before it says what it waits for. A variable, for the test.
var stopTime = time.Second

// progress prints each step on stderr as it begins, once, unless the output is JSON for a
// program: a bundle goes through the same steps for each of its APKs.
func progress(cmd *cobra.Command, g *globals) func(core.Step) {
	said := map[string]bool{}
	w := cmd.ErrOrStderr()
	if !g.jsonOut {
		// Data that is going in place goes on after ctrl+c, with a big folder for a minute. Without a word about it
		// the person presses again, and that ends it in the middle (Execute).
		wait := stopTime
		context.AfterFunc(cmd.Context(), func() {
			if !g.stopping.ending() {
				time.Sleep(wait)
			}
			g.stopping.late(w)
		})
	}
	return func(s core.Step) {
		// A program that asked for the steps gets each of them, every time, in a form it reads: the step a bundle is at
		// again, and how far along it is.
		if g.steps {
			g.stopping.step(w, s)
			printStep(w, s)
			return
		}
		// A program reading JSON wants stdout and stderr quiet but for the result.
		if g.jsonOut {
			return
		}
		g.stopping.step(w, s)
		if !said[s.Name] {
			said[s.Name] = true
			fmt.Fprintf(w, "%s...\n", s.Name)
		}
		// What the device asks while a step waits, under that step, once.
		if s.Asks != "" && !said["asks "+s.Asks] {
			said["asks "+s.Asks] = true
			fmt.Fprintf(w, "  %s\n", s.Asks)
		}
	}
}

// printStep writes a step as one line of JSON, with whatever a terminal would act on escaped, as printJSON does. A step
// that cannot be written is left out: the work goes on, and its result says how it ended.
func printStep(w io.Writer, s core.Step) {
	b, err := json.Marshal(s)
	if err != nil {
		return
	}
	// Past the filter for people's text, which would change the values; the line ends it.
	shown.Raw(w).Write(append(shown.JSON(b), '\n'))
}

// stopping is what a command that was told to stop, and goes on, says of that: each of its two sentences once.
type stopping struct {
	mu                   sync.Mutex
	waited, ends, done   bool // stopTime has gone by since ctrl+c; the work is in the part that goes on to its end; it has ended
	clears               bool // that part clears away what the work copied to the device
	saidLate, saidEnding bool
}

// ending reports whether the work is in the part that goes on to its end.
func (s *stopping) ending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ends
}

// late takes it that the work goes on after it was told to stop.
func (s *stopping) late(w io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waited = true
	s.say(w)
}

// step takes the step that the work is in now.
func (s *stopping) step(w io.Writer, now core.Step) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ends, s.clears = now.Ends, now.Name == core.ClearStep
	s.say(w)
}

// over takes it that the work has ended: the context that ends with the command is no word to stop.
func (s *stopping) over() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
}

// say says what follows from all that; the lock is held.
func (s *stopping) say(w io.Writer) {
	switch {
	case !s.waited || s.done || s.saidEnding:
	case s.ends && s.clears:
		s.saidEnding = true
		fmt.Fprintln(w, "Stopping: what was copied to the device is cleared away first. ctrl+c once more ends it at once.")
	case s.ends:
		s.saidEnding = true
		fmt.Fprintln(w, "Stopping: what must not end halfway goes on to its end. ctrl+c once more ends it at once.")
	case !s.saidLate:
		s.saidLate = true
		fmt.Fprintln(w, "Stopping. ctrl+c once more ends it at once.")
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
			// In the order people read them, which a map would not keep.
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
				// The words a setting takes, and where a number is allowed too, <rate> for one of frames a second and
				// the least and the most for a percentage.
				values := s.Values
				if s.Rate {
					values = append(values, "<rate>")
				}
				if s.Max > 0 {
					values = append(values, fmt.Sprintf("%d-%d", s.Min, s.Max))
				}
				what := s.Help
				// set refuses these: say so before someone tries.
				if s.Packing {
					what += " (packing only)"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Key, s.Default, strings.Join(values, "|"), what)
			}
			return tw.Flush()
		},
	}
	addJSON(c, g)
	return c
}

// absPath is a path made absolute for messages, or as it was.
func absPath(p string) string {
	// Abs fails only without a working folder; the path as given still says something.
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}
