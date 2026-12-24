package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// run runs the command line against the made-up service and returns its exit status,
// stdout and stderr.
func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return runWith(t, fake.New(), args...)
}

// runWith runs the command line against a given service.
func runWith(t *testing.T, s core.Service, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("ANDROID_SERIAL", "")
	old := newService
	newService = func(*globals) core.Service { return s }
	defer func() { newService = old }()
	g := &globals{}
	root := newRoot(g)
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	ctx := context.Background()
	code := report(root.ExecuteContext(ctx), ctx, &errOut)
	if g.after != nil {
		g.after()
	}
	return code, out.String(), errOut.String()
}

// TestExitStatus gives 0 for done and 2 for a wrong command line.
func TestExitStatus(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"devices"}, 0, ""},
		{[]string{"settings"}, 0, ""},
		{[]string{"no-such-command"}, 2, "unknown command"},
		{[]string{"list"}, 2, "pick one with -s"},
		{[]string{"set", "-s", "R5CX10ABCDE"}, 2, "key=value"},
		{[]string{"set", "-s", "R5CX10ABCDE", "org.example.marblerun", "framerate"}, 2, "key=value"},
		// A value the setting does not take is a wrong command line too.
		{[]string{"set", "-s", "R5CX10ABCDE", "org.example.marblerun", "framerate=fast"}, 2, "auto, 0, off"},
		{[]string{"key", "export"}, 2, ""},
	} {
		code, _, errOut := run(t, c.args...)
		if code != c.code || !strings.Contains(errOut, c.says) {
			t.Errorf("%v: exit %d, said %q", c.args, code, errOut)
		}
	}
}

// TestJSON prints what read commands find as JSON with lower-case names.
func TestJSON(t *testing.T) {
	code, out, _ := run(t, "devices", "--json")
	var devices []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &devices) != nil || len(devices) != 3 {
		t.Fatalf("devices --json: %d %s", code, out)
	}
	if devices[0]["serial"] != "R5CX10ABCDE" || devices[2]["state"] != "unauthorized" {
		t.Fatalf("devices %v", devices)
	}
	code, out, _ = run(t, "list", "-s", "R5CX10ABCDE", "--json")
	var apps []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &apps) != nil || len(apps) != 3 || apps[0]["package"] == nil {
		t.Fatalf("list --json: %d %s", code, out)
	}
	code, out, _ = run(t, "key", "show", "--json")
	var key map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &key) != nil || key["algorithm"] != "RSA 3072" {
		t.Fatalf("key show --json: %d %s", code, out)
	}
	code, out, _ = run(t, "settings", "--json")
	var settings []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &settings) != nil || len(settings) != len(core.SettingKeys) {
		t.Fatalf("settings --json: %d %s", code, out)
	}
	// Every field in the same lower-case style as the other commands' JSON.
	for _, name := range []string{"key", "default", "values", "rate", "packing_only", "help"} {
		if _, ok := settings[0][name]; !ok {
			t.Fatalf("settings --json has no %q: %v", name, settings[0])
		}
	}
}

// TestFailed gives 1 when the service fails.
func TestFailed(t *testing.T) {
	s := fake.New()
	s.Fail["Devices"] = "adb was not found"
	if code, _, errOut := runWith(t, s, "devices"); code != 1 || !strings.Contains(errOut, "adb was not found") {
		t.Fatalf("exit %d, said %q", code, errOut)
	}
}

// TestList prints a table of the packed apps and their settings.
func TestList(t *testing.T) {
	code, out, _ := run(t, "list", "-s", "R5CX10ABCDE")
	if code != 0 || !strings.HasPrefix(out, "PACKAGE") || !strings.Contains(out, "Pixel Farm") || !strings.Contains(out, "framerate=60") {
		t.Fatalf("list: %d\n%s", code, out)
	}
}

// TestListLeavesDefaultsOut lists an app that was packed with every setting written down, as the interface packs, like
// one packed without any: by what is not the default.
func TestListLeavesDefaultsOut(t *testing.T) {
	all := core.Defaults()
	if out := settingsWords(all); out != "defaults" {
		t.Errorf("every default: %q", out)
	}
	all[core.KeyHUD] = "on"
	if out := settingsWords(all); out != "hud=on" {
		t.Errorf("the HUD on, the rest defaults: %q", out)
	}
}

// silentAppService is the made-up service with one app that stops when it starts.
type silentAppService struct{ *fake.Service }

// List lists that app alone.
func (silentAppService) List(context.Context, string) ([]core.InstalledApp, error) {
	return []core.InstalledApp{{Package: "org.example.app", Label: "Example", VersionName: "2.1", Problem: "it stops when it starts"}}, nil
}

// TestListSilentApp says of an app that stops when it starts what is wrong, not settings
// that were never read, and what collects its log.
func TestListSilentApp(t *testing.T) {
	code, out, _ := runWith(t, silentAppService{fake.New()}, "list", "-s", "R5CX10ABCDE")
	if code != 0 || !strings.Contains(out, "-          not read: it stops when it starts\n") ||
		!strings.HasSuffix(out, "\n`arm32on64 report org.example.app` collects what the app's log says\n") {
		t.Fatalf("list: %d\n%s", code, out)
	}
}

// olderAppService is the made-up service with one app packed before its runtime read vulkan, which was set all the same.
type olderAppService struct{ *fake.Service }

// List lists that app alone.
func (olderAppService) List(context.Context, string) ([]core.InstalledApp, error) {
	return []core.InstalledApp{{Package: "org.example.app", Label: "Example", VersionName: "2.1", RuntimeVersion: "0.6.0", Outdated: true,
		Settings: core.Settings{core.KeyHUD: "on"}, Unread: []string{core.KeyVulkan}, Waiting: core.Settings{core.KeyVulkan: "on"}}}, nil
}

// TestListAsksForARefresh lists a value its app's runtime does not read as one that waits for a refresh, and says what
// gives it one.
func TestListAsksForARefresh(t *testing.T) {
	code, out, _ := runWith(t, olderAppService{fake.New()}, "list", "-s", "R5CX10ABCDE")
	if code != 0 || !strings.Contains(out, "hud=on vulkan=on after a refresh\n") ||
		!strings.HasSuffix(out, "\n`arm32on64 refresh org.example.app` gives it a runtime that reads what waits for it\n") {
		t.Fatalf("list: %d\n%s", code, out)
	}
	code, out, _ = runWith(t, olderAppService{fake.New()}, "list", "-s", "R5CX10ABCDE", "--json")
	if code != 0 || !strings.Contains(out, `"unread": [`) || !strings.Contains(out, `"waiting": {`) {
		t.Fatalf("list --json: %d\n%s", code, out)
	}
}

// TestInspectSaysWhetherItNeedsVulkan prints whether an app of 32-bit ARM code needs Vulkan, and why, and nothing of it
// for an app of no such code.
func TestInspectSaysWhetherItNeedsVulkan(t *testing.T) {
	for _, c := range []struct {
		info core.ApkInfo
		want string
	}{
		{core.ApkInfo{ABIs: []string{"armeabi-v7a"}, Vulkan: "libgame.so links libvulkan.so"},
			"  vulkan         needed, as libgame.so links libvulkan.so: it gets Vulkan with vulkan at auto\n"},
		{core.ApkInfo{ABIs: []string{"armeabi"}}, "  vulkan         not needed: it gets Vulkan with vulkan=on\n"},
		{core.ApkInfo{ABIs: []string{"arm64-v8a"}}, ""},
	} {
		var b strings.Builder
		printInfo(&b, c.info)
		if out := b.String(); (c.want == "") == strings.Contains(out, "vulkan") || !strings.Contains(out, c.want) {
			t.Errorf("%v:\n%s", c.info.ABIs, out)
		}
	}
}

// TestPackDryRun prints the plan in the packer's words, and refuses what pack refuses.
func TestPackDryRun(t *testing.T) {
	code, out, errOut := run(t, "pack", "marble-run.apk", "--dry-run", "--host-abi", "x86_64")
	if code != 0 || !strings.Contains(out, "packing marble-run.apk for x86_64 (a dry run: nothing was written)") ||
		!strings.Contains(out, "  raises the target SDK from 22 to 24, so that new Android installs it") ||
		!strings.Contains(out, "  leaves the 32-bit library folders out (a test build for x86_64)") {
		t.Errorf("dry run: %d %q %q", code, out, errOut)
	}
	if code, _, errOut := run(t, "pack", "game64.apk", "--dry-run"); code != 1 || !strings.Contains(errOut, "already has arm64-v8a code") {
		t.Errorf("an app with 64-bit code: %d %q", code, errOut)
	}
}

// devicesOnly is the made-up service with other devices connected.
type devicesOnly struct {
	*fake.Service
	devices []core.Device
}

// Devices returns the devices the test chose.
func (s devicesOnly) Devices(ctx context.Context, _ func([]core.Device)) ([]core.Device, error) {
	return s.devices, nil
}

// TestDevicesSaysWhatToDo follows the table with the step that gets each device ready that
// is not.
func TestDevicesSaysWhatToDo(t *testing.T) {
	ready := core.Device{Serial: "R5CX10ABCDE", State: "device", ABIs: []string{"arm64-v8a"}, PackABI: "arm64-v8a"}
	svc := devicesOnly{fake.New(), []core.Device{ready, {Serial: "0B3F2C7A19DE", State: "unauthorized"}, {Serial: "192.0.2.7:5555", State: "offline"}}}
	code, out, _ := runWith(t, svc, "devices")
	if code != 0 || !strings.HasSuffix(out, "\n\n0B3F2C7A19DE waits for USB debugging to be allowed: unlock it and confirm the prompt on its screen\n"+
		"192.0.2.7:5555 is offline: run `adb connect 192.0.2.7:5555` again, or pair it again in its wireless debugging settings\n") {
		t.Errorf("exit %d, said %q", code, out)
	}
	// Nothing under a table of ready ones.
	if _, out, _ := runWith(t, devicesOnly{fake.New(), []core.Device{ready}}, "devices"); strings.Count(out, "\n") != 2 {
		t.Errorf("one ready device: %q", out)
	}
}

// stepsService is the made-up service packing a bundle, which goes through the same steps
// for each APK.
type stepsService struct{ *fake.Service }

// Pack reports the steps of two APKs.
func (s stepsService) Pack(ctx context.Context, o core.PackOptions, p func(core.Step)) (core.PackResult, error) {
	for range 2 {
		for _, name := range []string{"Adding the runtime", "Signing"} {
			p(core.Step{Name: name})
		}
	}
	return s.Service.Pack(ctx, o, func(core.Step) {})
}

// TestFailuresOneALine holds that the failures of a command that did several things, as a refresh of several apps, come
// one a line, each with nothing in it that a terminal acts on.
func TestFailuresOneALine(t *testing.T) {
	var out bytes.Buffer
	err := errors.Join(errors.New("org.example.one: install failed: no room"), errors.New("org.example.two: \x1b]0;title\x07install failed: \rgone"))
	if status := report(err, context.Background(), &out); status != exitFailed ||
		out.String() != "arm32on64: org.example.one: install failed: no room\norg.example.two: install failed:  gone\n" {
		t.Errorf("%d, %q", status, out.String())
	}
}

// TestStoppedHalfWay holds that ctrl+c hides no news of data that is half in place, and hides what failed because of it.
func TestStoppedHalfWay(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	half := &core.UnfinishedError{Err: errors.New("not all folders are in place")}
	for _, c := range []struct {
		err  error
		want string
	}{
		{errors.New("adb: killed"), "arm32on64: stopped\n"},
		{half, "arm32on64: stopped: not all folders are in place\n"},
		{&core.KeptError{Err: half, Path: "a.zip"}, "arm32on64: stopped: not all folders are in place. The backup is in a.zip: `arm32on64 restore --replace \"a.zip\"` goes on from there\n"},
	} {
		var out bytes.Buffer
		if status := report(c.err, ctx, &out); status != exitInterrupted || out.String() != c.want {
			t.Errorf("%d, %q, want %q", status, out.String(), c.want)
		}
		// A program that reads the JSON is told too.
		out.Reset()
		printFailure(&out, c.err, exitInterrupted)
		if want, _ := json.Marshal(strings.TrimSuffix(strings.TrimPrefix(c.want, "arm32on64: "), "\n")); !strings.Contains(out.String(), string(want)) {
			t.Errorf("as JSON: %s, want %s", out.String(), want)
		}
	}
}

// wordsTo hands on what is written to it.
type wordsTo chan string

func (c wordsTo) Write(p []byte) (int, error) {
	c <- string(p)
	return len(p), nil
}

// TestStoppingSaysWhatItWaitsFor holds that a command that goes on after ctrl+c says so, as pressing it again ends it in
// the middle, and that one whose output a program reads does not.
func TestStoppingSaysWhatItWaitsFor(t *testing.T) {
	was := stopTime
	stopTime = time.Millisecond
	t.Cleanup(func() { stopTime = was })
	for _, asJSON := range []bool{false, true} {
		ctx, stop := context.WithCancel(context.Background())
		said := make(wordsTo, 4)
		cmd := &cobra.Command{}
		cmd.SetContext(ctx)
		cmd.SetErr(said)
		g := &globals{jsonOut: asJSON}
		step := progress(cmd, g)
		// A command that asks something runs its work twice, and says this once all the same.
		progress(cmd, g)
		step(core.Step{Name: "Putting the data in"})
		stop()
		if asJSON {
			select {
			case words := <-said:
				t.Errorf("among the JSON: %q", words)
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		if words := <-said; words != "Putting the data in...\n" {
			t.Errorf("first %q", words)
		}
		select {
		case words := <-said:
			if words != "Stopping. ctrl+c once more ends it at once.\n" {
				t.Errorf("then %q", words)
			}
		case <-time.After(10 * time.Second):
			t.Error("it says nothing")
		}
		go step(core.Step{Name: "Putting it in place", Ends: true})
		for _, want := range []string{"what must not end halfway goes on to its end", "Putting it in place...\n"} {
			select {
			case words := <-said:
				if !strings.Contains(words, want) {
					t.Errorf("then %q, want %q", words, want)
				}
			case <-time.After(10 * time.Second):
				t.Errorf("it does not say %q", want)
			}
		}
		select {
		case words := <-said:
			t.Errorf("once more: %q", words)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// TestStoppingSaysTheCopyIsCleared holds that a command stopped in the middle of a copy to the device says that it clears
// that away before it ends.
func TestStoppingSaysTheCopyIsCleared(t *testing.T) {
	was := stopTime
	stopTime = time.Millisecond
	t.Cleanup(func() { stopTime = was })
	ctx, stop := context.WithCancel(context.Background())
	said := make(wordsTo, 4)
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cmd.SetErr(said)
	step := progress(cmd, &globals{})
	step(core.Step{Name: "Copying folders"})
	<-said
	stop()
	go step(core.Step{Name: core.ClearStep, Ends: true})
	// "Stopping." may come first, as the step may come after the first second.
	var all []string
	for want := []string{"Stopping: what was copied to the device is cleared away first. ctrl+c once more ends it at once.\n", core.ClearStep + "...\n"}; len(want) > 0; {
		select {
		case words := <-said:
			all = append(all, words)
			want = slices.DeleteFunc(want, func(w string) bool { return w == words })
		case <-time.After(10 * time.Second):
			t.Fatalf("it says only %q", all)
		}
	}
}

// TestNoStoppingAtTheEnd holds that a command nobody stopped says nothing of stopping as it ends, also when its last step is
// one that goes on to its end.
func TestNoStoppingAtTheEnd(t *testing.T) {
	was, args, errs, outs := newService, os.Args, os.Stderr, os.Stdout
	newService = func(*globals) core.Service { return fake.New() }
	file, err := os.Create(filepath.Join(t.TempDir(), "said"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		newService, os.Args, os.Stderr, os.Stdout = was, args, errs, outs
		_ = file.Close()
	})
	os.Args = []string{"arm32on64", "restore", "-s", newer, "org.example.marblerun-2026-12-17.backup.zip", "--replace"}
	os.Stderr, os.Stdout = file, file
	status := Execute()
	// What says it does so beside the command.
	time.Sleep(50 * time.Millisecond)
	said, _ := os.ReadFile(file.Name())
	if status != exitOK || !strings.Contains(string(said), "Putting it in place...") || strings.Contains(string(said), "Stopping") {
		t.Errorf("exit %d, said %q", status, said)
	}
}

// TestStepsOnce says each step once, however many APKs go through it.
func TestStepsOnce(t *testing.T) {
	if code, _, errOut := runWith(t, stepsService{fake.New()}, "pack", "marble-run.apk"); code != 0 || errOut != "Adding the runtime...\nSigning...\n" {
		t.Errorf("exit %d, said %q", code, errOut)
	}
}

// noIconService is the made-up service reading an app with only a vector icon.
type noIconService struct{ *fake.Service }

// Inspect reads the app, without a picture.
func (s noIconService) Inspect(ctx context.Context, path string) (core.ApkInfo, error) {
	info, err := s.Service.Inspect(ctx, path)
	info.IconPNG = nil
	return info, err
}

// TestInspectWithoutIcon says what an app is also when it has no icon to write, and fails
// for the icon.
func TestInspectWithoutIcon(t *testing.T) {
	code, out, errOut := runWith(t, noIconService{fake.New()}, "inspect", "marble-run.apk", "--icon", filepath.Join(t.TempDir(), "icon.png"))
	if code != 1 || !strings.Contains(out, "Marble Run") || !strings.Contains(errOut, "no bitmap icon") {
		t.Errorf("exit %d, said %q and %q", code, out, errOut)
	}
}

// TestPickDevice takes the one ready device, and otherwise says what the devices there
// need, with the exit status for it.
func TestPickDevice(t *testing.T) {
	ready := core.Device{Serial: "R5CX10ABCDE", State: "device", ABIs: []string{"arm64-v8a"}, PackABI: "arm64-v8a"}
	for _, tc := range []struct {
		devices []core.Device
		code    int
		says    string
	}{
		{nil, 1, "no device is connected: plug in a phone"},
		{[]core.Device{{Serial: "0B3F2C7A19DE", State: "unauthorized"}}, 1, "0B3F2C7A19DE waits for USB debugging to be allowed"},
		{[]core.Device{{Serial: "0B3F2C7A19DE", State: "no permissions"}}, 1, "add a udev rule"},
		{[]core.Device{{Serial: "0B3F2C7A19DE", State: "unauthorized"}, {Serial: "192.0.2.7:5555", State: "offline"}}, 1,
			"none of the 2 devices is ready (0B3F2C7A19DE unauthorized, 192.0.2.7:5555 offline)"},
		// The one that is ready, whatever else is plugged in.
		{[]core.Device{{Serial: "0B3F2C7A19DE", State: "unauthorized"}, ready}, 0, ""},
		// Two ready ones: the command line has to say which.
		{[]core.Device{ready, {Serial: "192.0.2.7:5555", State: "device"}}, 2, "pick one with -s"},
	} {
		code, _, errOut := runWith(t, devicesOnly{fake.New(), tc.devices}, "list")
		if code != tc.code || !strings.Contains(errOut, tc.says) || strings.Count(strings.TrimSpace(errOut), "\n") > 1 {
			t.Errorf("%v: exit %d, said %q", tc.devices, code, errOut)
		}
	}
}

// newKeyService is the made-up service on a computer that has no signing key yet.
type newKeyService struct{ *fake.Service }

// Pack packs, and reports the key it made.
func (s newKeyService) Pack(ctx context.Context, o core.PackOptions, p func(core.Step)) (core.PackResult, error) {
	res, err := s.Service.Pack(ctx, o, p)
	res.NewKey = "/home/someone/.config/arm32on64/signing-key.pem"
	return res, err
}

// TestNewKeyNotice says where a new key is and how to keep a copy, on stderr, so that
// the result on stdout stays the result.
func TestNewKeyNotice(t *testing.T) {
	code, out, errOut := runWith(t, newKeyService{fake.New()}, "pack", "marble-run.apk")
	if code != 0 || strings.Contains(out, "signing key") ||
		!strings.Contains(errOut, "made this computer's signing key at /home/someone/.config/arm32on64/signing-key.pem") ||
		!strings.Contains(errOut, "arm32on64 key export FILE") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	// Told with a failure after it too: the key was made all the same.
	if code, _, errOut := runWith(t, newKeyService{fake.New()}, "pack", "game64.apk"); code != 1 || !strings.Contains(errOut, "made this computer's signing key") {
		t.Errorf("after a failure: %d %q", code, errOut)
	}
	// Without a new key, nothing about keys.
	if _, _, errOut := run(t, "pack", "marble-run.apk"); strings.Contains(errOut, "signing key") {
		t.Errorf("said %q", errOut)
	}
}

// TestInstallAsIs installs an app that needs no packing unchanged, and refuses the flags
// that would change it.
func TestInstallAsIs(t *testing.T) {
	// Packing it says how to install it instead.
	if code, _, errOut := run(t, "pack", "game64.apk", "--dry-run"); code != 1 ||
		!strings.Contains(errOut, "needs no packing: install it as it is with `arm32on64 install --as-is game64.apk`") {
		t.Errorf("pack of an app with 64-bit code: %d %q", code, errOut)
	}
	code, out, errOut := run(t, "install", "-s", "R5CX10ABCDE", "--as-is", "game64.apk")
	if code != 0 || !strings.Contains(out, "installed as it is, without packing") {
		t.Errorf("--as-is: %d %q %q", code, out, errOut)
	}
	if code, _, errOut := run(t, "install", "-s", "R5CX10ABCDE", "--as-is", "--set", "hud=on", "game64.apk"); code != 2 ||
		!strings.Contains(errOut, "leave out --set, --host-abi and -o") {
		t.Errorf("--as-is with --set: %d %q", code, errOut)
	}
}
