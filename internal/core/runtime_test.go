package core

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The runtime is C++ and has the names of the settings written in it once more. A name that differs there is read as one
// that nobody set, and nothing says so on the phone. What the bootstrap has of them, in Java, is compared with this
// package's in internal/bootstrap.

// keyTable is the runtime's list of the settings it reads, and keyRead each place in its source that reads one by name.
var (
	keyTable = regexp.MustCompile(`(?s)kKeys\[\] = \{(.*?)\};`)
	keyRead  = regexp.MustCompile(`\b(?:setting|setting_on|number_setting|percent_setting)\(\s*"([^"]*)"`)
	quoted   = regexp.MustCompile(`"([^"]*)"`)
)

// TestRuntimeReadsTheSameSettings compares the settings a device takes with the runtime's list of them and with every name
// that its source asks for.
func TestRuntimeReadsTheSameSettings(t *testing.T) {
	// The whole source of the runtime, without the tests it has.
	files, err := filepath.Glob(filepath.Join("..", "..", "runtime", "src", "*.cpp"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no source of the runtime: %v", err)
	}
	var table []string
	read := map[string]string{}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == "settings.cpp" {
			m := keyTable.FindSubmatch(src)
			if m == nil {
				t.Fatal("no list kKeys in settings.cpp")
			}
			for _, k := range quoted.FindAllStringSubmatch(string(m[1]), -1) {
				table = append(table, k[1])
			}
		}
		for _, m := range keyRead.FindAllStringSubmatch(string(src), -1) {
			read[m[1]] = filepath.Base(f)
		}
	}
	// The settings a device takes are the ones the runtime reads. The list has them first, in the same order, and the
	// runtime's own test aids after them.
	var want []string
	for _, k := range SettingKeys {
		if info, _ := Setting(k); !info.Packing {
			want = append(want, k)
		}
	}
	if len(table) < len(want) || !slices.Equal(table[:len(want)], want) {
		t.Fatalf("the runtime's settings.cpp lists %v, want these first: %v", table, want)
	}
	// Listed and not read is a setting that does nothing.
	for _, k := range want {
		if read[k] == "" {
			t.Errorf("no source file of the runtime reads the setting %s", k)
		}
	}
	// Read and not listed is missing from the log's line of the settings in effect, or misspelled.
	for k, f := range read {
		if !slices.Contains(table, k) {
			t.Errorf("%s reads %q, which is not in settings.cpp's list: %s", f, k, strings.Join(table, ", "))
		}
	}
}
