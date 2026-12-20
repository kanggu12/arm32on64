package core

import (
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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

// The runtime's ways of reading a setting's value, as its source writes them.
var (
	comparedTo = regexp.MustCompile(`(?:setting\("([a-z]+)"\)|\b(upscale|antialias)) [!=]= "([a-z]+)"`)
	onWith     = regexp.MustCompile(`setting_on\("([a-z]+)", (true|false)\)`)
	onWords    = regexp.MustCompile(`if \((v == "[a-z0-9]+"(?: \|\| v == "[a-z0-9]+")*)\) return (true|false);`)
	rateWith   = regexp.MustCompile(`number_setting\("([a-z]+)", (-?[0-9]+), (-?[0-9]+), (-?[0-9]+)\)`)
	percentOf  = regexp.MustCompile(`percent_setting\("([a-z]+)", [^,]+, ([A-Za-z0-9]+), ([A-Za-z0-9]+)\)`)
	constant   = regexp.MustCompile(`\b(k[A-Za-z]+) = ([0-9]+)`)
)

// TestRunsWithReadsAsTheRuntime holds RunsWith, which list, report and the interface show the settings by, to the
// runtime's own source: the words it compares a setting's value with, the words setting_on takes for on and off and the
// side it falls back to, what a rate setting runs with when it is not set or not taken, the most a rate may be, and the
// ends of each percentage.
func TestRunsWithReadsAsTheRuntime(t *testing.T) {
	src := map[string]string{}
	files, _ := filepath.Glob(filepath.Join("..", "..", "runtime", "src", "*"))
	for _, f := range files {
		if ext := filepath.Ext(f); ext == ".cpp" || ext == ".h" {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			src[filepath.Base(f)] = string(data)
		}
	}
	all := strings.Join(slices.Collect(maps.Values(src)), "\n")
	// The constants the source names its numbers by.
	number := map[string]int{}
	for _, m := range constant.FindAllStringSubmatch(all, -1) {
		number[m[1]], _ = strconv.Atoi(m[2])
	}
	if number["kMostRate"] != MostRate {
		t.Errorf("the runtime takes a rate up to %d, the tool %d", number["kMostRate"], MostRate)
	}
	ours := func(k string) bool { info, ok := Setting(k); return ok && !info.Packing }
	found := 0
	for _, m := range comparedTo.FindAllStringSubmatch(all, -1) {
		key, word := cmp.Or(m[1], m[2]), m[3]
		if ours(key) {
			found++
			if got := RunsWith(key, strings.ToUpper(word)); got != word {
				t.Errorf("the runtime compares %s with %q, which runs as %q here", key, word, got)
			}
		}
	}
	// The words of on and off, and that nothing else is either.
	words := map[string]string{}
	for _, m := range onWords.FindAllStringSubmatch(src["settings.cpp"], -1) {
		for _, w := range quoted.FindAllStringSubmatch(m[1], -1) {
			words[w[1]] = map[string]string{"true": "on", "false": "off"}[m[2]]
		}
	}
	if len(words) != 8 {
		t.Fatalf("setting_on's words: %v", words)
	}
	for _, m := range onWith.FindAllStringSubmatch(all, -1) {
		key := m[1]
		if !ours(key) {
			continue
		}
		found++
		info, _ := Setting(key)
		if fallback := map[string]string{"true": "on", "false": "off"}[m[2]]; info.Default != fallback || RunsWith(key, "maybe") != fallback {
			t.Errorf("the runtime falls back to %s for %s, the tool's default is %s", fallback, key, info.Default)
		}
		for w, on := range words {
			if got := RunsWith(key, w); got != on {
				t.Errorf("%s=%s runs as %q here, as %q in the runtime", key, w, got, on)
			}
		}
	}
	// A rate: auto, off, or a plain number; the default is what it runs with unset, which a value it does not take is too.
	for _, m := range rateWith.FindAllStringSubmatch(all, -1) {
		key, unset, auto, off := m[1], m[2], m[3], m[4]
		found++
		info, _ := Setting(key)
		want := map[string]string{auto: "auto", off: "off"}[unset]
		if info.Default != want || RunsWith(key, "1e3") != want || RunsWith(key, strconv.Itoa(MostRate)) != strconv.Itoa(MostRate) ||
			RunsWith(key, strconv.Itoa(MostRate+1)) != want {
			t.Errorf("%s: unset it runs as %s in the runtime (auto %s, off %s), and the tool's default is %s", key, unset, auto, off, info.Default)
		}
	}
	// A percentage: within its ends, as strtol reads it.
	for _, m := range percentOf.FindAllStringSubmatch(all, -1) {
		key := m[1]
		found++
		least, err1 := strconv.Atoi(m[2])
		most, err2 := strconv.Atoi(m[3])
		if err1 != nil {
			least = number[m[2]]
		}
		if err2 != nil {
			most = number[m[3]]
		}
		info, _ := Setting(key)
		if info.Min != least || info.Max != most || RunsWith(key, "99999") != strconv.Itoa(most) || RunsWith(key, "-99999") != strconv.Itoa(least) {
			t.Errorf("%s runs from %d to %d in the runtime, from %d to %d here", key, least, most, info.Min, info.Max)
		}
	}
	// Each way above was found: the source still writes them so.
	if found < 15 {
		t.Errorf("only %d readings of settings found in the runtime's source", found)
	}
}
