package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kanggu12/arm32on64/internal/core"
)

// deviceName is what a device is called: its model, or its serial where
// adb does not know the model yet.
func deviceName(d core.Device) string {
	if d.Model != "" {
		return clean(d.Model)
	}
	return clean(d.Serial)
}

// nameOf is how the screens name a device: its name and, where another
// device in the list has the same one, what tells them apart.
func (m model) nameOf(d core.Device) string { return m.nameIn(d, 1<<10) }

// nameIn is nameOf in at most w cells. Two names that only differ in what
// is cut off read the same too, and what tells them apart is never cut.
func (m model) nameIn(d core.Device, w int) string {
	name := deviceName(d)
	cut := func(d core.Device) string { return ansi.Truncate(deviceName(d), w, "…") }
	// The others that read as this one does. A device that is gone from the
	// list is told from those still in it, too.
	var same []core.Device
	for _, o := range m.devices {
		if o.Serial != d.Serial && cut(o) == cut(d) {
			same = append(same, o)
		}
	}
	if len(same) == 0 || name == clean(d.Serial) {
		return cut(d)
	}
	tag := " " + sep() + " " + apart(d, same)
	return ansi.Truncate(name, max(1, w-lipgloss.Width(tag)), "…") + tag
}

// apart is what tells a device from the others of its name: how it is
// connected, when it is the only one connected that way, as one phone is
// that is there over its cable and over Wi-Fi; else its serial, short when
// that is enough.
func apart(d core.Device, others []core.Device) string {
	way, only := connection(d.Serial), true
	short := shortSerial(d.Serial)
	for _, o := range others {
		only = only && connection(o.Serial) != way
		if shortSerial(o.Serial) == short {
			short = clean(d.Serial)
		}
	}
	if way != "" && only {
		return way
	}
	return short
}

// connection is how a device is connected, by its serial: a phone's own
// over its cable, an address or the name that wireless debugging pairs
// under over Wi-Fi. An emulator is in this computer, and so is what answers
// at its own address.
func connection(serial string) string {
	switch {
	case strings.HasPrefix(serial, "emulator-"), strings.HasPrefix(serial, "127."), strings.HasPrefix(serial, "localhost:"):
		return ""
	case strings.Contains(serial, ":"), strings.Contains(serial, "._adb-tls-connect."):
		return "Wi-Fi"
	}
	return "USB"
}

// shortSerial is a serial in few letters: the phone's own out of the name
// wireless debugging gives it, an address without its port, and of what is
// still long its two ends.
func shortSerial(serial string) string {
	serial = clean(serial)
	if name, ok := strings.CutPrefix(serial, "adb-"); ok && strings.Contains(name, "._adb-tls-connect.") {
		// adb-SERIAL-RANDOM._adb-tls-connect._tcp
		name, _, _ = strings.Cut(name, ".")
		if i := strings.LastIndex(name, "-"); i > 0 {
			name = name[:i]
		}
		serial = name
	} else if connection(serial) == "Wi-Fi" {
		if i := strings.LastIndex(serial, ":"); i > 0 {
			serial = serial[:i]
		}
	}
	// The end differs where two serials do, more often than the start.
	if n := lipgloss.Width(serial); n > 16 {
		serial = ansi.Truncate(serial, 4, "") + "…" + ansi.TruncateLeft(serial, n-8, "")
	}
	return serial
}
