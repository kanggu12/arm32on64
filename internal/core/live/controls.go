package live

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
)

// bundleText is a mapping's text in what the content tool prints for the app's answer: "Result: Bundle[{places=3,
// text=%23%20arm32on64...}]". The text is escaped as in a URI, which leaves no comma or brace in it.
var bundleText = regexp.MustCompile(`\btext=([^,}\s]*)`)

// controllerApp is the client for an app whose mapping is read or changed: a ready device, a packed app on it, and one
// that the runtime runs, as only that reads a mapping.
func (s *Service) controllerApp(ctx context.Context, serial, pkg string) (*adb.Client, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	// A device that is not ready says why, before anything is asked of it.
	if _, err := s.device(ctx, c, serial); err != nil {
		return nil, err
	}
	// The name goes into shell commands: only a package name is let through.
	if err := adb.CheckPackage(pkg); err != nil {
		return nil, err
	}
	pkgs, err := packedPackages(ctx, c, serial)
	if err != nil {
		return nil, err
	}
	if !contains(pkgs, pkg) {
		// Two different fixes: pack the installed app, or check the name.
		if ok, _ := c.Installed(ctx, serial, pkg); ok {
			return nil, fmt.Errorf("%s on %s was not packed by arm32on64: pack it and install it again", pkg, serial)
		}
		return nil, fmt.Errorf("%s is not installed on %s", pkg, serial)
	}
	var app appState
	if err := app.readPackage(ctx, c, serial, pkg); err != nil {
		return nil, err
	}
	// Where the runtime is not loaded nothing reads the mapping: one set would never press anything.
	if app.native() {
		return nil, fmt.Errorf("%s runs %s's 32-bit code itself, without the runtime: a controller's mapping changes nothing there", serial, pkg)
	}
	return c, nil
}

// controllerCall asks the app's provider for its mapping, or to keep one (arg, escaped), and reads the mapping it answers
// with. An app packed before the mapping answers with nothing.
func controllerCall(ctx context.Context, c *adb.Client, serial, pkg, method, arg string) (core.Controls, error) {
	args := "call --uri content://" + pkg + bootstrap.AuthoritySuffix + " --method " + method
	if arg != "" {
		args += " --arg " + arg
	}
	out, err := c.Content(ctx, serial, args)
	if err != nil {
		return core.Controls{}, providerFailed(pkg, err)
	}
	m := bundleText.FindStringSubmatch(out)
	if !strings.Contains(out, "Result: Bundle") || m == nil {
		return core.Controls{}, &core.RefreshError{Package: pkg, Why: pkg + " was packed by an older arm32on64, which has no controller mapping"}
	}
	text, err := url.PathUnescape(m[1])
	if err != nil {
		return core.Controls{}, fmt.Errorf("%s answered with a mapping that cannot be read: %w", pkg, err)
	}
	return core.ParseControls(text)
}

// escape is a mapping's text as one word for the device's shell and the app's provider: every byte but a letter, a digit
// and ._- as %XX, which the provider reads back (Uri.decode).
func escape(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// Controls reads a packed app's game controller mapping through its provider.
func (s *Service) Controls(ctx context.Context, serial, pkg string) (core.ControlsResult, error) {
	c, err := s.controllerApp(ctx, serial, pkg)
	if err != nil {
		return core.ControlsResult{}, err
	}
	m, err := controllerCall(ctx, c, serial, pkg, "controller", "")
	if err != nil {
		return core.ControlsResult{}, err
	}
	return core.ControlsResult{Package: pkg, Serial: serial, Controls: m}, nil
}

// SetControls puts a mapping in the place of a packed app's own, through its provider, which checks it whole before it
// keeps it; an empty one removes it. An app that runs takes it at its controller's next press.
func (s *Service) SetControls(ctx context.Context, serial, pkg string, m core.Controls) (core.ControlsResult, error) {
	// Checked here too: a program calling the service has no command line to check it.
	m, err := core.ParseControls(m.Text())
	if err != nil {
		return core.ControlsResult{}, err
	}
	c, err := s.controllerApp(ctx, serial, pkg)
	if err != nil {
		return core.ControlsResult{}, err
	}
	arg := ""
	if m.Count() > 0 {
		arg = escape(m.Text())
	}
	kept, err := controllerCall(ctx, c, serial, pkg, "controller-set", arg)
	if err != nil {
		return core.ControlsResult{}, err
	}
	// The app's own word on what it keeps.
	if kept.Text() != m.Text() {
		return core.ControlsResult{}, fmt.Errorf("%s did not keep the mapping as it was sent", pkg)
	}
	return core.ControlsResult{Package: pkg, Serial: serial, Controls: kept}, nil
}
