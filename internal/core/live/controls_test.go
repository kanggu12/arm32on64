package live

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
)

// mappingText is a mapping as the app keeps it, and what the content tool prints of the app's answer with it.
const mappingText = "# arm32on64 controller\nlandscape\na 0.850 0.780\nlstick 0.150 0.750 0.120\n"

var mappingAnswer = "Result: Bundle[{places=2, text=" + url.QueryEscape(mappingText) + "}]\n"

// callRule answers the app's controller calls: method, and what it prints.
func callRule(method, out string) adbtest.Rule {
	return adbtest.Rule{Match: `shell content call --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64 --method ` + method + `( |$)`, Out: out}
}

// TestControls reads an app's mapping from what its provider answers, its text escaped as in a URI.
func TestControls(t *testing.T) {
	// Android's Uri.encode writes a space as %20, which QueryEscape writes as +: the provider's own form.
	answer := strings.ReplaceAll(mappingAnswer, "+", "%20")
	adbtest.New(t, append(deviceRules(appSettingsOut), callRule("controller", answer))...)
	res, err := New(Options{}).Controls(context.Background(), "emulator-5554", "org.example.app")
	if err != nil {
		t.Fatal(err)
	}
	if res.Controls.Text() != mappingText || res.Package != "org.example.app" || res.Serial != "emulator-5554" {
		t.Errorf("got %+v", res)
	}
}

// TestControlsNone reads an app without a mapping as one with no places.
func TestControlsNone(t *testing.T) {
	adbtest.New(t, append(deviceRules(appSettingsOut), callRule("controller", "Result: Bundle[{places=0, text=}]\n"))...)
	res, err := New(Options{}).Controls(context.Background(), "emulator-5554", "org.example.app")
	if err != nil || res.Controls.Count() != 0 {
		t.Errorf("got %+v, %v", res, err)
	}
}

// TestControlsOlder tells of an app packed before the mapping, whose provider answers the call with nothing: refresh
// gives it this version's bootstrap.
func TestControlsOlder(t *testing.T) {
	adbtest.New(t, append(deviceRules(appSettingsOut), callRule("controller", "Result: null\n"))...)
	_, err := New(Options{}).Controls(context.Background(), "emulator-5554", "org.example.app")
	var refresh *core.RefreshError
	if !errors.As(err, &refresh) || err.Error() != "org.example.app was packed by an older arm32on64, which has no controller mapping: "+
		"run `arm32on64 refresh org.example.app` first, which keeps its data" {
		t.Errorf("got %v", err)
	}
}

// TestControlsNative refuses an app whose 32-bit code the device runs itself, where nothing reads a mapping, and an app
// that is not packed, before anything is asked of them.
func TestControlsNative(t *testing.T) {
	fake := adbtest.New(t, append(deviceRules(appSettingsOut), adbtest.Rule{Match: `pm list packages org\.example\.plain`, Out: "package:org.example.plain\n"})...)
	svc := New(Options{})
	_, err := svc.Controls(context.Background(), "emulator-5554", "org.example.native")
	if err == nil || err.Error() != "emulator-5554 runs org.example.native's 32-bit code itself, without the runtime: a controller's mapping changes nothing there" {
		t.Errorf("native: %v", err)
	}
	_, err = svc.SetControls(context.Background(), "emulator-5554", "org.example.plain", core.Controls{})
	if err == nil || err.Error() != "org.example.plain on emulator-5554 was not packed by arm32on64: pack it and install it again" {
		t.Errorf("not packed: %v", err)
	}
	if fake.Called(`content call`) {
		t.Error("an app was asked")
	}
}

// TestSetControls sends a mapping as one word the shell leaves alone, and reads back what the app kept.
func TestSetControls(t *testing.T) {
	m, err := core.ParseControls(mappingText)
	if err != nil {
		t.Fatal(err)
	}
	answer := strings.ReplaceAll(mappingAnswer, "+", "%20")
	fake := adbtest.New(t, append(deviceRules(appSettingsOut), callRule("controller-set", answer))...)
	res, err := New(Options{}).SetControls(context.Background(), "emulator-5554", "org.example.app", m)
	if err != nil || res.Controls.Text() != mappingText {
		t.Fatalf("got %+v, %v", res, err)
	}
	// Letters, digits and ._- as they are, every other byte escaped: nothing the device's shell reads into.
	want := `--method controller-set --arg %23%20arm32on64%20controller%0Alandscape%0Aa%200.850%200.780%0Alstick%200.150%200.750%200.120%0A$`
	if !fake.Called(want) {
		t.Errorf("the call was not %s: %q", want, fake.Calls())
	}
}

// TestSetControlsEmpty removes a mapping with a call that has none, and TestSetControlsRefused passes on what the app
// says is wrong.
func TestSetControlsEmpty(t *testing.T) {
	fake := adbtest.New(t, append(deviceRules(appSettingsOut), callRule("controller-set", "Result: Bundle[{places=0, text=}]\n"))...)
	if _, err := New(Options{}).SetControls(context.Background(), "emulator-5554", "org.example.app", core.Controls{}); err != nil {
		t.Fatal(err)
	}
	if !fake.Called(`--method controller-set$`) {
		t.Errorf("the call was not without an argument: %q", fake.Calls())
	}
}

func TestSetControlsRefused(t *testing.T) {
	m, _ := core.ParseControls(mappingText)
	refused := "Error while accessing provider:org.example.app.arm32on64\njava.lang.IllegalArgumentException: line 3: zz is not a control of a controller\n"
	adbtest.New(t, append(deviceRules(appSettingsOut), adbtest.Rule{Match: `--method controller-set`, Err: refused})...)
	_, err := New(Options{}).SetControls(context.Background(), "emulator-5554", "org.example.app", m)
	if err == nil || !strings.HasSuffix(err.Error(), "line 3: zz is not a control of a controller") {
		t.Errorf("got %v", err)
	}
	// A mapping the app keeps otherwise than it was sent is no success.
	other := "Result: Bundle[{places=1, text=" + url.PathEscape("landscape\nb 0.1 0.1\n") + "}]\n"
	adbtest.New(t, append(deviceRules(appSettingsOut), callRule("controller-set", other))...)
	if _, err := New(Options{}).SetControls(context.Background(), "emulator-5554", "org.example.app", m); err == nil ||
		err.Error() != "org.example.app did not keep the mapping as it was sent" {
		t.Errorf("kept otherwise: %v", err)
	}
}

// TestListControls says how many places an app's mapping has, from its settings rows.
func TestListControls(t *testing.T) {
	adbtest.New(t, deviceRules(appSettingsOut+"Row: 7 name=controller, value=5, source=about\n")...)
	apps, err := New(Options{}).List(context.Background(), "emulator-5554")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range apps {
		if a.Package == "org.example.app" && a.Controls != 5 {
			t.Errorf("%s has %d places", a.Package, a.Controls)
		}
	}
}
