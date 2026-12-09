package pack

import (
	"bytes"
	"debug/elf"
	"fmt"
	"slices"

	"github.com/kanggu12/arm32on64/internal/axml"
)

// nativeStart is an activity that Android starts in native code: android.app.NativeActivity
// opens the library and calls a function in it by name, without System.loadLibrary.
type nativeStart struct {
	Lib  string // the library's file name: lib<android.app.lib_name>.so
	Func string // the function: android.app.func_name, ANativeActivity_onCreate by default
}

// nativeStarts lists the activities of a manifest that start in native code. One names its
// library in the android.app.lib_name meta-data, or is android.app.NativeActivity itself
// and opens libmain.so.
func nativeStarts(d *axml.Document) []nativeStart {
	// No application element: an app with nothing to start.
	app := d.First("application")
	if app == nil {
		return nil
	}
	var out []nativeStart
	// An alias starts the activity it points at with its own meta-data, so both count.
	for _, kind := range []string{"activity", "activity-alias"} {
		for _, a := range d.Children(app, kind) {
			// NativeActivity's own default, when the meta-data names no function.
			s := nativeStart{Func: "ANativeActivity_onCreate"}
			for _, m := range d.Children(a, "meta-data") {
				name, _ := d.String(m, axml.AttrName)
				value, _ := d.String(m, axml.AttrValue)
				switch name {
				case "android.app.lib_name":
					s.Lib = "lib" + value + ".so"
				case "android.app.func_name":
					s.Func = value
				}
			}
			// NativeActivity with no lib_name opens libmain.so, as Android does.
			if class, _ := d.String(a, axml.AttrName); s.Lib == "" && class == "android.app.NativeActivity" {
				s.Lib = "libmain.so"
			}
			// Each library and function once, however many activities share them.
			if s.Lib != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// checkNativeStarts refuses an app whose activity starts in a 32-bit library's function
// that the runtime's proxy does not have: Android would open the proxy under that
// library's name and find nothing to call. A runtime whose proxy has
// ANativeActivity_onCreate starts NativeActivity apps; one that names a function of its own
// in android.app.func_name stays refused. A proxy that is not an ELF file (a test's
// placeholder) cannot be asked and passes.
func checkNativeStarts(d *axml.Document, label string, libs []string, proxy []byte, runtimeVersion string) error {
	f, err := elf.NewFile(bytes.NewReader(proxy))
	if err != nil {
		return nil
	}
	defer f.Close()
	// The dynamic table: what Android's dlsym can find, which is what matters here.
	syms, err := f.DynamicSymbols()
	if err != nil {
		return nil
	}
	has := map[string]bool{}
	for _, s := range syms {
		// Defined in the proxy, not merely used by it.
		if s.Section != elf.SHN_UNDEF {
			has[s.Name] = true
		}
	}
	for _, s := range nativeStarts(d) {
		// Only a library the app ships as 32-bit code is opened through the proxy.
		if !slices.Contains(libs, s.Lib) || has[s.Func] {
			continue
		}
		// A start function of the app's own naming: the proxy cannot stand in for one.
		if s.Func != "ANativeActivity_onCreate" {
			return fmt.Errorf("%s starts in a native function of its own (%s in %s, named in android.app.func_name), "+
				"and the runtime %s starts native activities only through ANativeActivity_onCreate", label, s.Func, s.Lib, runtimeVersion)
		}
		return fmt.Errorf("%s starts in native code (%s in %s, through android.app.NativeActivity), "+
			"and the runtime %s cannot start an app that way: pack it with a newer runtime", label, s.Func, s.Lib, runtimeVersion)
	}
	return nil
}
