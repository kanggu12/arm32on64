package bootstrap

import (
	"bytes"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/sdktest"
)

// TestDexHasProvider checks the embedded dex is a dex with the provider class.
func TestDexHasProvider(t *testing.T) {
	if !bytes.HasPrefix(Dex, []byte("dex\n037\x00")) {
		t.Fatalf("not a version 037 dex: % x", Dex[:8])
	}
	// The class name as a dex type descriptor.
	if !bytes.Contains(Dex, []byte("L"+strings.ReplaceAll(Class, ".", "/")+";")) {
		t.Fatal("the provider class is not in the dex")
	}
}

// TestDexdump has Android's own tool read it, when the build tools are installed.
func TestDexdump(t *testing.T) {
	dexdump := sdktest.Tool(t, "dexdump")
	f := t.TempDir() + "/b.dex"
	if err := os.WriteFile(f, Dex, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(dexdump, "-f", f).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Larm32on64/Bootstrap;") {
		t.Fatalf("dexdump: %v\n%s", err, out)
	}
}

// javaSource is one of the bootstrap's Java sources, by class.
func javaSource(t *testing.T, class string) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "bootstrap", "src", "arm32on64", class+".java"))
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// providerSource is the provider's Java source.
func providerSource(t *testing.T) string {
	t.Helper()
	return javaSource(t, "Bootstrap")
}

// TestExpansionFileNamesMatchTheProvider checks that the provider and the command line take the same names for expansion
// files, and that the embedded dex was built from that source: a name only one of them takes would be found out when the
// app is installed already.
func TestExpansionFileNamesMatchTheProvider(t *testing.T) {
	src := providerSource(t)
	pattern := regexp.MustCompile(`OBB_NAME = "([^"]+)"`).FindStringSubmatch(src)
	longest := regexp.MustCompile(`OBB_NAME_BYTES = ([0-9]+);`).FindStringSubmatch(src)
	if pattern == nil || longest == nil {
		t.Fatal("the provider's source names no pattern and no length")
	}
	// As Java reads the text: each backslash is written twice in the source.
	if java := strings.ReplaceAll(pattern[1], `\\`, `\`); java != obbName {
		t.Errorf("the provider takes %s, the command line %s", java, obbName)
	}
	if longest[1] != strconv.Itoa(obbNameBytes) {
		t.Errorf("the provider takes %s bytes, the command line %d", longest[1], obbNameBytes)
	}
	// The dex carries the pattern as a string: one built before a change misses it.
	if !bytes.Contains(Dex, []byte(obbName)) {
		t.Error("the dex has another pattern: run bootstrap/build.sh")
	}
	// 250 bytes: 246 letters and the ending.
	long := strings.Repeat("a", 246) + ".obb"
	for name, ok := range map[string]bool{
		"main.7.org.example.sample.obb": true,
		"data.obb":                      true,
		"DATA.OBB":                      true,
		"main 7 - final_2.obb":          true,
		"게임 데이터.obb":                    true,
		"café.obb":                     true, // an accent of its own, as macOS writes it
		long:                            true,
		"a" + long:                      false,
		".hidden.obb":                   false,
		"-rf.obb":                       false,
		" main.obb":                     false,
		".obb":                          false,
		"main.obb.part":                 false,
		"main.7.zip":                    false,
		"sub/main.obb":                  false,
		`sub\main.obb`:                  false,
		"main.$(id).obb":                false,
		"main;id.obb":                   false,
		"main%2f.obb":                   false,
		"it's.obb":                      false,
		"main\n.obb":                    false,
		"main.obb\n":                    false,
	} {
		if TakesOBB(name) != ok {
			t.Errorf("%q: %v", name, !ok)
		}
	}
}

// TestNoteMatchesTheBootstrap checks that report looks for the note the bootstrap writes where the runtime did not
// start, under its name, and reads its process line as the bootstrap writes it; and that the dex was built from that
// source.
func TestNoteMatchesTheBootstrap(t *testing.T) {
	src := javaSource(t, "Libraries")
	for name, want := range map[string]string{"NOTE": NoRuntimeNote, "PROCESS": NoteProcess} {
		got := regexp.MustCompile(name + ` = "([^"]*)";`).FindStringSubmatch(src)
		if got == nil || got[1] != want {
			t.Errorf("Libraries.java's %s is %v, report's %q", name, got, want)
		}
		// The dex carries it as a string: one built before a change misses it.
		if !bytes.Contains(Dex, []byte(want)) {
			t.Errorf("the dex has no %q: run bootstrap/build.sh", want)
		}
	}
}

// javaSettings are the rows of the SETTINGS table where the provider and the settings screen store settings (Store):
// key and the pattern of the values it takes.
var javaSettings = regexp.MustCompile(`\{"([a-z]+)", "([^"]+)"\}`)

// TestSettingsMatchCore checks that the provider and the settings screen take the settings and values the command line
// takes, no more and no fewer, and that the embedded dex was built from that source.
func TestSettingsMatchCore(t *testing.T) {
	// Only the table: other string pairs in the source are column names.
	_, table, _ := strings.Cut(javaSource(t, "Store"), "SETTINGS = {")
	table, _, _ = strings.Cut(table, "};")
	rows := javaSettings.FindAllStringSubmatch(table, -1)
	var keys []string
	for _, r := range rows {
		keys = append(keys, r[1])
		// The dex carries each pattern as a string: a dex built before a change misses it.
		if !bytes.Contains(Dex, []byte(r[2])) {
			t.Errorf("the dex has no pattern %q for %s: run bootstrap/build.sh", r[2], r[1])
		}
		info, ok := core.Setting(r[1])
		if !ok || info.Packing {
			t.Errorf("%s is not a setting a device can change", r[1])
			continue
		}
		// Java's matches() takes the whole value, as an anchored Go pattern does.
		re := regexp.MustCompile("^(?:" + r[2] + ")$")
		for _, v := range []string{"", "on", "off", "auto", "0", "1", "60", "999", "1000", "1001", "01", "fast", "exact", "yes", "60.5", "-1", "9", "49", "50", "99", "100", "101",
			"199", "200", "201", "300", "fsr", "nis", "linear", "fxaa", "smaa"} {
			// The command line sends a value it takes in its plain form ("01" as "1").
			out, err := core.Settings{r[1]: v}.Validate()
			switch {
			case err == nil && v != "" && !re.MatchString(out[r[1]]):
				t.Errorf("%s=%q: the command line sends %q, the provider refuses it", r[1], v, out[r[1]])
			case (err != nil || v == "") && re.MatchString(v):
				t.Errorf("%s=%q: the provider takes what the command line refuses", r[1], v)
			}
		}
	}
	var want []string
	for _, k := range core.SettingKeys {
		if info, _ := core.Setting(k); !info.Packing {
			want = append(want, k)
		}
	}
	if !slices.Equal(keys, want) {
		t.Fatalf("provider settings %v, command line %v", keys, want)
	}
}

// javaRanges are the rows of Store's RANGES: a percentage setting and its ends.
var javaRanges = regexp.MustCompile(`\{"([a-z]+)", "([0-9]+)", "([0-9]+)"\}`)

// TestPanelRunsAsTheTool checks that the settings panel on the phone and the tool on the computer (list, report and the
// interface) say the same of what the runtime runs with, for values anyone may have set: Store.runs, read here from its
// source, against core.RunsWith. The code cache's check, which the runtime has for a test, the panel takes for its default.
func TestPanelRunsAsTheTool(t *testing.T) {
	src := javaSource(t, "Store")
	_, table, _ := strings.Cut(src, "SETTINGS = {")
	table, _, _ = strings.Cut(table, "};")
	_, ranges, _ := strings.Cut(src, "RANGES = {")
	ranges, _, _ = strings.Cut(ranges, "};")
	ends := map[string][2]*big.Int{}
	for _, r := range javaRanges.FindAllStringSubmatch(ranges, -1) {
		least, _ := new(big.Int).SetString(r[2], 10)
		most, _ := new(big.Int).SetString(r[3], 10)
		ends[r[1]] = [2]*big.Int{least, most}
	}
	if len(ends) != 5 {
		t.Fatalf("Store's RANGES: %v", ends)
	}
	signed := regexp.MustCompile(`^[+-]?[0-9]+$`)
	for _, row := range javaSettings.FindAllStringSubmatch(table, -1) {
		key, pattern := row[1], regexp.MustCompile("^(?:"+row[2]+")$")
		info, _ := core.Setting(key)
		for _, value := range []string{"", " ", "on", "OFF", "yes", "0", "1", "maybe", "auto", "Auto", "1e3", "0x3c", "59.94", "060", "+60", "-5", "60", "1000",
			"1001", "49", "50", "200", "201", "500", "99999999999999999999", "-99999999999999999999", "fast", "Exact", "nis", "SMAA", "low", "check", " 75 "} {
			// Store.taken, then Store.runs, as the Java writes them; "" there is the default.
			v := core.TakenValue(key, value)
			java := ""
			switch {
			case strings.TrimSpace(value) == "":
				java = ""
			case pattern.MatchString(v):
				java = v
			case ends[key][0] != nil && signed.MatchString(v):
				n, _ := new(big.Int).SetString(strings.TrimPrefix(v, "+"), 10)
				if n.Cmp(ends[key][0]) < 0 {
					n = ends[key][0]
				}
				if n.Cmp(ends[key][1]) > 0 {
					n = ends[key][1]
				}
				java = n.String()
			default:
				java = info.Default
			}
			if key == core.KeyCodeCache && v == "check" {
				java = "check"
			}
			if got := core.RunsWith(key, value); got != java {
				t.Errorf("%s=%q: the panel shows %q, the tool %q", key, value, java, got)
			}
		}
	}
}

// TestPanelIsTheShortcutsScreen checks that the settings screen the packer declares is the class the shortcut opens and
// the dex carries, and that it is the screen's theme and orientation as Android numbers them.
func TestPanelIsTheShortcutsScreen(t *testing.T) {
	m := regexp.MustCompile(`PANEL = "([^"]+)"`).FindStringSubmatch(javaSource(t, "Shortcut"))
	if m == nil || m[1] != PanelClass {
		t.Fatalf("the shortcut opens %v, the packer declares %s", m, PanelClass)
	}
	if !bytes.Contains(Dex, []byte("L"+strings.ReplaceAll(PanelClass, ".", "/")+";")) {
		t.Fatal("the settings screen is not in the dex: run bootstrap/build.sh")
	}
	// Theme.Translucent.NoTitleBar, "behind", and the changes it takes itself, as android.R and the manifest's docs give them.
	if PanelTheme != 0x01030010 || PanelOrientation != 3 {
		t.Fatalf("theme %#x, orientation %d", PanelTheme, PanelOrientation)
	}
	for name, bit := range map[string]uint32{"locale": 0x4, "keyboard": 0x10, "keyboardHidden": 0x20, "orientation": 0x80,
		"screenLayout": 0x100, "uiMode": 0x200, "screenSize": 0x400, "smallestScreenSize": 0x800, "density": 0x1000,
		"layoutDirection": 0x2000, "fontScale": 0x40000000} {
		if PanelChanges&bit == 0 {
			t.Errorf("a change of %s starts the screen again", name)
		}
	}
}
