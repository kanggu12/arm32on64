package apk

import (
	"path/filepath"
	"reflect"
	"testing"
)

// TestOnlyLibrariesDecideTheABI goes by the files Android's installer takes for native code: a text file in a library
// folder neither picks the 32-bit code an app runs nor makes an app one with 64-bit code.
func TestOnlyLibrariesDecideTheABI(t *testing.T) {
	for _, c := range []struct {
		files []string
		guest string   // the 32-bit folder the app runs from
		abis  []string // the folders with native code
		has64 bool
	}{
		// The newer folder holds no library: the code is in the older one.
		{[]string{"lib/armeabi/libgame.so", "lib/armeabi-v7a/readme.txt"}, "armeabi", []string{"armeabi"}, false},
		{[]string{"lib/armeabi-v7a/libgame.so", "lib/arm64-v8a/readme.txt"}, "armeabi-v7a", []string{"armeabi-v7a"}, false},
		{[]string{"lib/armeabi-v7a/libgame.so", "lib/arm64-v8a/libgame.so"}, "armeabi-v7a", []string{"arm64-v8a", "armeabi-v7a"}, true},
		// A debugger's program, a library in a folder below and one outside the folders are none the installer takes.
		{[]string{"lib/armeabi-v7a/gdbserver", "lib/armeabi-v7a/more/libgame.so", "lib/libgame.so", "assets/lib/armeabi/libgame.so"}, "", []string{}, false},
	} {
		p := filepath.Join(t.TempDir(), "sample.apk")
		writeZip(t, p, baseEntries(t, c.files...))
		in, err := Open(p)
		if err != nil {
			t.Fatal(err)
		}
		if info := in.Info(); in.GuestABI() != c.guest || info.Has64 != c.has64 || !reflect.DeepEqual(info.ABIs, c.abis) {
			t.Errorf("%v: runs %q, folders %v, 64-bit %v", c.files, in.GuestABI(), info.ABIs, info.Has64)
		}
		in.Close()
	}
}
