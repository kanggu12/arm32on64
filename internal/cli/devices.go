package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/kanggu12/arm32on64/internal/core"
)

// cmdDevices lists the devices.
func cmdDevices(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "devices",
		Short: "List the devices adb sees and what code they run",
		Long: `devices lists the devices adb sees, with their model, Android version, the
native code they run and what install packs apps for there: arm64-v8a for a
phone, x86_64 for an x86_64 emulator (a test build). A phone without 32-bit
support is what packed apps are for; one with it runs them natively.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			devices, err := newService(g).Devices(cmd.Context(), nil)
			if err != nil {
				return err
			}
			if g.jsonOut {
				// [] rather than null: a program can loop over it either way.
				if devices == nil {
					devices = []core.Device{}
				}
				// The same for a device that told adb nothing of its code.
				for i := range devices {
					if devices[i].ABIs == nil {
						devices[i].ABIs = []string{}
					}
				}
				return printJSON(cmd.OutOrStdout(), devices)
			}
			// No devices is an answer, not a failure: say how to get one.
			if len(devices) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "no devices: connect one with USB debugging on, or start an emulator")
				return nil
			}
			// Columns, as adb devices and the other list commands print.
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "SERIAL\tSTATE\tMODEL\tANDROID\t32-BIT\tPACKS FOR\tABIS")
			for _, d := range devices {
				// A device that is not ready told adb nothing about itself: dashes, not guesses.
				android, bits, packs := "-", "-", "-"
				if d.State == "device" {
					// The service's own answer, so the table and the interface say the same.
					switch d.PackABI {
					case "x86_64":
						packs = "x86_64 (test build)"
					case "":
						packs = "nothing (32-bit)"
					default:
						packs = d.PackABI
					}
					android = fmt.Sprintf("%s (SDK %d)", d.Android, d.SDK)
					bits = "no"
					if d.Supports32 {
						bits = "yes"
					}
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", d.Serial, d.State, orDash(d.Model), android, bits, packs, orDash(strings.Join(d.ABIs, ",")))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			// What gets each device ready that is not, under the table: a state alone
			// ("unauthorized") says nothing to someone who sees it for the first time.
			lead := "\n"
			for _, d := range devices {
				if why := core.NotReady(d); why != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "%s%s\n", lead, why)
					lead = ""
				}
			}
			return nil
		},
	}
	addJSON(c, g)
	return c
}

// addSerial adds -s to a command that works on a device.
func addSerial(c *cobra.Command, serial *string) {
	c.Flags().StringVarP(serial, "serial", "s", "", "the device, as devices lists it; default: $ANDROID_SERIAL, or the only device")
}

// addOldSerial is addSerial for a command that takes apps from a phone, where pickOld finds it.
func addOldSerial(c *cobra.Command, serial *string) {
	c.Flags().StringVarP(serial, "serial", "s", "", "the device; default: $ANDROID_SERIAL, the only one, or the only one that runs 32-bit code")
}

// pickDevice returns the serial to use: the one given, $ANDROID_SERIAL, or the only
// device that is ready.
func pickDevice(ctx context.Context, s core.Service, serial string) (string, error) {
	// -s, as adb takes it.
	if serial != "" {
		return serial, nil
	}
	// The variable adb itself reads, so one setting serves both.
	if env := os.Getenv("ANDROID_SERIAL"); env != "" {
		return env, nil
	}
	devices, err := s.Devices(ctx, nil)
	if err != nil {
		return "", err
	}
	// Only a ready device can be used; one waiting for USB debugging to be allowed cannot.
	var ready, why []string
	for _, d := range devices {
		if d.State == "device" {
			ready = append(ready, d.Serial)
		} else {
			why = append(why, core.NotReady(d))
		}
	}
	// Sorted, so the message lists them the same way every time.
	sort.Strings(ready)
	switch {
	case len(ready) == 1:
		return ready[0], nil
	case len(devices) == 0:
		return "", errors.New("no device is connected: plug in a phone with USB debugging on, or start an emulator")
	case len(why) == 1 && len(ready) == 0:
		// The one device there is, and what it needs.
		return "", errors.New(why[0])
	case len(ready) == 0:
		return "", fmt.Errorf("none of the %d devices is ready (%s): `arm32on64 devices` shows their states", len(devices), stateList(devices))
	}
	// More than one: guessing could install on the wrong phone.
	return "", usageError{fmt.Errorf("%d devices are connected (%s): pick one with -s", len(ready), strings.Join(ready, ", "))}
}

// stateList names each device with its state, sorted: "a offline, b unauthorized".
func stateList(devices []core.Device) string {
	var out []string
	for _, d := range devices {
		out = append(out, d.Serial+" "+d.State)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// cmdInstall packs and installs.
func cmdInstall(g *globals) *cobra.Command {
	var pf packFlags
	var serial string
	var asIs, other bool
	c := &cobra.Command{
		Use:   "install FILE",
		Short: "Pack an app file and install it on a device",
		Long: `install packs an app file for the device and installs it, with its expansion
files. An app installed before from the same key is updated and keeps its data.
The packed file is not kept unless -o names where to keep it. --as-is installs
the file unchanged, for an app that needs no packing.`,
		Example: `  arm32on64 install game.apk
  arm32on64 install game.xapk -s R5CX10ABCDE --set hud=on
  arm32on64 install app-with-64-bit-code.apk --as-is`,
		Args: exactArgs(1, "one app file"),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The flags first: a wrong one fails before any device is asked.
			opts, err := pf.options(args[0])
			if err != nil {
				return err
			}
			// Unchanged means nothing to set, pack for or keep.
			if asIs && (len(pf.set) > 0 || pf.hostABI != "" || pf.output != "") {
				return usageError{errors.New("--as-is installs the file unchanged: leave out --set, --host-abi and -o")}
			}
			opts.AsIs, opts.OtherPublisher = asIs, other
			svc := newService(g)
			dev, err := pickDevice(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			// Steps on stderr as they happen: packing a large app takes a while.
			res, err := svc.Install(cmd.Context(), dev, opts, progress(cmd, g))
			if err != nil {
				newKey(cmd, res.Pack)
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), res)
			}
			w := cmd.OutOrStdout()
			// An update keeps the app's data: worth saying, since a new install would not.
			how := "installed"
			if res.Updated {
				how = "updated (its data kept)"
			}
			fmt.Fprintf(w, "%s %s %s on %s\n", how, res.Pack.Info.Label, orDash(res.Pack.Info.VersionName), res.Serial)
			// Every change packing made to the app, so nothing about it is a surprise later.
			for _, ch := range res.Pack.Changes {
				fmt.Fprintf(w, "  %s\n", ch)
			}
			if res.Storage {
				fmt.Fprintf(w, "  %s\n", core.StorageGiven)
			}
			for _, o := range res.OBBs {
				fmt.Fprintf(w, "  copied %s\n", o)
			}
			for _, o := range res.OBBsKept {
				fmt.Fprintf(w, "  %s is on the device already\n", o)
			}
			printShadowed(w, res)
			// Only when -o asked for it; otherwise the packed file went with the work folder.
			if res.Pack.Output != "" {
				fmt.Fprintf(w, "  kept the packed app at %s%s\n", res.Pack.Output, replacedWords(res.Pack))
			}
			newKey(cmd, res.Pack)
			return nil
		},
	}
	pf.add(c, "also keep the packed file here")
	c.Flags().BoolVar(&asIs, "as-is", false, "install the file unchanged, without packing: for an app that needs none")
	addOtherPublisher(c, &other)
	addSerial(c, &serial)
	addJSON(c, g)
	addSteps(c, g)
	return c
}

// cmdList lists the packed apps on a device.
func cmdList(g *globals) *cobra.Command {
	var serial string
	c := &cobra.Command{
		Use:   "list",
		Short: "List the packed apps on a device and their settings",
		Long: `list finds the apps packed by arm32on64 on a device, with the settings each runs
with that are not the default: the packed ones, those changed on the device with
set over them, and over both the debug.arm32on64.* properties a developer may set
with adb shell setprop.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			svc := newService(g)
			dev, err := pickDevice(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			apps, err := svc.List(cmd.Context(), dev)
			if err != nil {
				return err
			}
			if g.jsonOut {
				// [] rather than null, as devices prints.
				if apps == nil {
					apps = []core.InstalledApp{}
				}
				return printJSON(cmd.OutOrStdout(), apps)
			}
			// Naming the device: with several, the person sees which one was asked.
			if len(apps) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "no packed apps on %s\n", dev)
				return nil
			}
			// One line per app; the settings last, as they are the widest column.
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "PACKAGE\tNAME\tVERSION\tPACKED BY\tSETTINGS")
			trouble, older := "", ""
			for _, a := range apps {
				set := settingsWords(a.Settings)
				// A value its runtime does not read, which waits for a refresh.
				if w := waitingWords(a.Waiting); w != "" {
					if set == "defaults" {
						set = ""
					}
					set, older = strings.TrimSpace(set+" "+w), a.Package
				}
				// The device runs the app's own code: settings are the runtime's.
				if a.Native {
					set = "none apply: the device runs its 32-bit code itself"
				}
				// Nothing is known of them: "defaults" would be a guess.
				if a.Problem != "" {
					set, trouble = "not read: "+a.Problem, a.Package
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", a.Package, a.Label, orDash(a.VersionName), orDash(a.RuntimeVersion), set)
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			// What to do about it, once and for a package there is.
			if trouble != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "\n`arm32on64 report %s` collects what the app's log says\n", trouble)
			}
			if older != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "\n`arm32on64 refresh %s` gives it a runtime that reads what waits for it\n", older)
			}
			return nil
		},
	}
	addSerial(c, &serial)
	addJSON(c, g)
	return c
}

// settingsWords writes the settings that are not the default as "key=value key=value", or "defaults": an app has all of
// them written in or only those changed, by how it was packed, and runs the same.
func settingsWords(s core.Settings) string {
	var parts []string
	// In the order settings lists them, not the map's random order.
	for _, k := range core.SettingKeys {
		if info, _ := core.Setting(k); s[k] != "" && s[k] != info.Default {
			parts = append(parts, k+"="+s[k])
		}
	}
	if len(parts) == 0 {
		return "defaults"
	}
	return strings.Join(parts, " ")
}

// waitingWords writes the values given to settings the app's runtime does not read as "key=value after a refresh", in the
// order settings lists them; "" for none.
func waitingWords(w core.Settings) string {
	var parts []string
	for _, k := range core.SettingKeys {
		if w[k] != "" {
			parts = append(parts, k+"="+w[k])
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " ") + " after a refresh"
}

// cmdSet changes settings on a device.
func cmdSet(g *globals) *cobra.Command {
	var serial string
	c := &cobra.Command{
		Use:   "set PACKAGE KEY=VALUE...",
		Short: "Change a packed app's settings on a device, without a new install",
		Long: `set changes settings of a packed app on a device; they apply from the app's next
start and are kept in the app's own data, so they last across restarts and updates
until the app is uninstalled. KEY= with no value goes back to the packed setting.`,
		Example: `  arm32on64 set com.example.game framerate=60 hud=on
  arm32on64 set com.example.game hud=`,
		// A package alone would change nothing: say what is missing.
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) < 2 {
				return usageError{fmt.Errorf("set takes a package and at least one key=value")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// A wrong key or value is a wrong command line, found before any device is asked.
			s, err := core.ParseSettings(args[1:])
			if err != nil {
				return usageError{err}
			}
			if err := checkPackage(args[0]); err != nil {
				return err
			}
			if err := checkDeviceSettings(s); err != nil {
				return err
			}
			svc := newService(g)
			dev, err := pickDevice(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			res, err := svc.Set(cmd.Context(), dev, args[0], s)
			if err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), res)
			}
			// The runtime reads settings when the app starts: a running app keeps its old ones.
			fmt.Fprintf(cmd.OutOrStdout(), "set %s for %s on %s: it applies from the app's next start\n",
				strings.Join(args[1:], " "), args[0], dev)
			for _, note := range res.Notes() {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", note)
			}
			return nil
		},
	}
	addSerial(c, &serial)
	addJSON(c, g)
	return c
}

// cmdStart starts an app.
func cmdStart(g *globals) *cobra.Command {
	var serial string
	c := &cobra.Command{
		Use:   "start PACKAGE",
		Short: "Start an installed app on a device",
		Long: `start opens an app's launcher screen on a device, as tapping its icon does:
a quick way to see a packed app run after install or set.`,
		Example: `  arm32on64 start com.example.game`,
		Args:    exactArgs(1, "one package name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			// A wrong name is a wrong command line, found before any device is asked.
			if err := checkPackage(args[0]); err != nil {
				return err
			}
			svc := newService(g)
			dev, err := pickDevice(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			if err := svc.Start(cmd.Context(), dev, args[0]); err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), startResult{Package: args[0], Serial: dev})
			}
			// Said, since the app opens on the device and not here.
			fmt.Fprintf(cmd.OutOrStdout(), "started %s on %s\n", args[0], dev)
			return nil
		},
	}
	addSerial(c, &serial)
	addJSON(c, g)
	return c
}

// cmdReport collects a report.
func cmdReport(g *globals) *cobra.Command {
	var serial, out string
	c := &cobra.Command{
		Use:   "report PACKAGE",
		Short: "Collect a packed app's logs and performance into a zip",
		Long: `report collects what the runtime wrote for a packed app on a device (its logs,
performance numbers and hang dumps), its log lines and a summary of the app,
device and settings into a zip, with e-mail addresses and the device's serial
left out. Attach it to a bug report.`,
		Args: exactArgs(1, "one package name"),
		RunE: func(cmd *cobra.Command, args []string) error {
			// A wrong name is a wrong command line, found before any device is asked.
			if err := checkPackage(args[0]); err != nil {
				return err
			}
			svc := newService(g)
			dev, err := pickDevice(cmd.Context(), svc, serial)
			if err != nil {
				return err
			}
			path, err := svc.Report(cmd.Context(), dev, args[0], out)
			if err != nil {
				return err
			}
			if g.jsonOut {
				return printJSON(cmd.OutOrStdout(), pathResult{Path: path})
			}
			// The path, for the person to attach the file.
			fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", path)
			return nil
		},
	}
	addSerial(c, &serial)
	// The current folder by default: where a person running the command looks first.
	c.Flags().StringVarP(&out, "output", "o", ".", "the folder to write the zip to, or the zip file itself (NAME.zip)")
	addJSON(c, g)
	return c
}

// printShadowed says which settings given for the packed file a value on the device goes over, and how to let them through.
func printShadowed(w io.Writer, res core.InstallResult) {
	for _, sh := range res.Shadowed {
		// set with an empty value takes the device's own value and the properties for that key away.
		fmt.Fprintf(w, "  %s: `arm32on64 set %s %s=` lets it through\n", sh.Words(), res.Pack.Info.Package, sh.Key)
	}
}
