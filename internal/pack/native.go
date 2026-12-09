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
	app := d.First("application")
	if app == nil {
		return nil
	}
	var out []nativeStart
	for _, kind := range []string{"activity", "activity-alias"} {
		for _, a := range d.Children(app, kind) {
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
			if class, _ := d.String(a, axml.AttrName); s.Lib == "" && class == "android.app.NativeActivity" {
				s.Lib = "libmain.so"
			}
			if s.Lib != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// checkNativeStarts refuses an app whose activity starts in a 32-bit library's function
// that the runtime's proxy does not have: Android would open the proxy under that
// library's name and find nothing to call. A proxy that is not an ELF file (a test's
// placeholder) cannot be asked and passes.
func checkNativeStarts(d *axml.Document, label string, libs []string, proxy []byte, runtimeVersion string) error {
	f, err := elf.NewFile(bytes.NewReader(proxy))
	if err != nil {
		return nil
	}
	defer f.Close()
	syms, err := f.DynamicSymbols()
	if err != nil {
		return nil
	}
	has := map[string]bool{}
	for _, s := range syms {
		if s.Section != elf.SHN_UNDEF {
			has[s.Name] = true
		}
	}
	for _, s := range nativeStarts(d) {
		if slices.Contains(libs, s.Lib) && !has[s.Func] {
			return fmt.Errorf("%s starts in native code (%s in %s, through android.app.NativeActivity), "+
				"and the runtime %s cannot start an app that way yet", label, s.Func, s.Lib, runtimeVersion)
		}
	}
	return nil
}
