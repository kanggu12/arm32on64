package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
)

// javaRows reads a table of strings from the settings screen's words (bootstrap/src/arm32on64/Words.java): the rows of
// the array name, each its strings in order.
func javaRows(t *testing.T, name string) [][]string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "bootstrap", "src", "arm32on64", "Words.java"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, ok := strings.Cut(string(src), name+" = {")
	if !ok {
		t.Fatalf("Words.java has no %s", name)
	}
	table, _, _ = strings.Cut(table, "\n    };")
	str := regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
	var out [][]string
	for _, row := range regexp.MustCompile(`(?s)\{(.*?)\}`).FindAllStringSubmatch(table, -1) {
		var cells []string
		for _, s := range str.FindAllStringSubmatch(row[1], -1) {
			cells = append(cells, strings.ReplaceAll(s[1], `\"`, `"`))
		}
		out = append(out, cells)
	}
	return out
}

// TestPhoneSaysWhatTheInterfaceSays holds the settings screen on the phone to this interface: the settings an app's page
// offers, in its order and groups, with its names, words, choices, defaults and kinds, in English as here. The Korean
// beside them is the screen's own (SettingsTest checks that each has its words).
func TestPhoneSaysWhatTheInterfaceSays(t *testing.T) {
	items := javaRows(t, "ITEMS")
	groups := map[string][]string{}
	for _, g := range javaRows(t, "GROUPS") {
		groups[g[0]] = g
	}
	// An installed app's page, as a Unity game has it: every setting a device can change.
	var want []setting
	for _, c := range catalogue {
		if !c.packOnly() {
			want = append(want, c)
		}
	}
	if len(items) != len(want) {
		t.Fatalf("the phone offers %d settings, the interface %d", len(items), len(want))
	}
	for i, c := range want {
		row := items[i]
		// key, group, kind, default, name, about, more (English, Korean each), then value, English, Korean.
		if len(row) < 10 || (len(row)-10)%3 != 0 {
			t.Fatalf("row %d: %d strings", i, len(row))
		}
		if row[0] != c.key {
			t.Fatalf("setting %d is %s on the phone, %s here", i, row[0], c.key)
		}
		group := ""
		if row[1] != "" {
			g, ok := groups[row[1]]
			if !ok {
				t.Fatalf("%s: no group %s", c.key, row[1])
			}
			group = g[1]
		}
		info, _ := core.Setting(c.key)
		kinds := strings.Fields(row[2])
		for what, got := range map[string][2]any{
			"group":   {group, c.group},
			"default": {row[3], c.def()},
			"name":    {row[4], c.name},
			"about":   {row[6], c.about},
			"more":    {row[8], c.more},
			"unity":   {slices.Contains(kinds, "unity"), c.unity},
			"rate":    {slices.Contains(kinds, "rate"), info.Rate},
			"percent": {slices.Contains(kinds, "percent"), info.Max > 0 && !info.Rate},
		} {
			if got[0] != got[1] {
				t.Errorf("%s: %s is %v on the phone, %v here", c.key, what, got[0], got[1])
			}
		}
		var choices []choice
		for j := 10; j+2 < len(row); j += 3 {
			choices = append(choices, choice{row[j], row[j+1]})
		}
		if !slices.Equal(choices, c.choices) {
			t.Errorf("%s: the phone offers %v, the interface %v", c.key, choices, c.choices)
		}
	}
	// The values that mean what an offered one does.
	same := map[string]map[string]string{}
	for _, s := range javaRows(t, "SAME") {
		if same[s[0]] == nil {
			same[s[0]] = map[string]string{}
		}
		same[s[0]][s[1]] = s[2]
	}
	for _, c := range want {
		if len(c.same)+len(same[c.key]) > 0 && !mapsEqual(c.same, same[c.key]) {
			t.Errorf("%s: the same values are %v on the phone, %v here", c.key, same[c.key], c.same)
		}
	}
	// The tiles of several: their names, what they do and what they say at the defaults.
	if len(groups) != len(tileGroups) {
		t.Errorf("%d groups on the phone, %d here", len(groups), len(tileGroups))
	}
	for _, g := range groups {
		here, ok := tileGroups[g[1]]
		if !ok || g[3] != here.about || g[5] != here.plain {
			t.Errorf("group %s: %q %q on the phone, %+v here", g[1], g[3], g[5], here)
		}
	}
	// The words for where a value comes from, and for a phone that runs the 32-bit code itself.
	text := map[string]string{}
	for _, r := range javaRows(t, "TEXT") {
		text[r[0]] = r[1]
	}
	for key, source := range map[string]string{"packed": core.SourcePacked, "device": core.SourceDevice} {
		if text[key] != sourceWords[source] {
			t.Errorf("%s: %q on the phone, %q here", key, text[key], sourceWords[source])
		}
	}
	// The phone cannot change a property: it holds until the device restarts, and nothing here takes it away.
	if p := sourceWords[core.SourceProperty] + ", until the device restarts"; text["property"] != p {
		t.Errorf("property: %q on the phone, %q here", text["property"], p)
	}
	if text["native"] != nativeWords {
		t.Errorf("native: %q on the phone, %q here", text["native"], nativeWords)
	}
	if text["nopacing"] != brief(want[1], "off") {
		t.Errorf("no pacing: %q on the phone, %q here", text["nopacing"], brief(want[1], "off"))
	}
	if text["lowlatency"] != brief(want[2], "low") {
		t.Errorf("low latency: %q on the phone, %q here", text["lowlatency"], brief(want[2], "low"))
	}
	// The code cache turned off, as the CPU tile says it.
	for _, c := range catalogue {
		if c.key == core.KeyCodeCache && text["nocache"] != brief(c, "off") {
			t.Errorf("no cache: %q on the phone, %q here", text["nocache"], brief(c, "off"))
		}
	}
}

// mapsEqual reports whether two maps of strings hold the same, nil and empty alike.
func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// TestPhoneNamesTheControlsAsTheTool holds the controller's page on the phone to the tool: the controls in the order of
// the mapping file, each named in English as the command line and this interface name it, and with Korean beside it.
// The bootstrap's own list of names (Controls.NAMES) is checked against the same cases as the tool's.
func TestPhoneNamesTheControlsAsTheTool(t *testing.T) {
	rows := javaRows(t, "CONTROLS")
	if len(rows) != len(core.ControlNames) {
		t.Fatalf("the phone names %d controls, the tool %d", len(rows), len(core.ControlNames))
	}
	for i, name := range core.ControlNames {
		row := rows[i]
		if len(row) != 3 || row[0] == "" || row[2] == "" {
			t.Errorf("%s: the phone has %q", name, row)
			continue
		}
		if row[1] != core.ControlWords[name] {
			t.Errorf("%s is %q on the phone, %q here", name, row[1], core.ControlWords[name])
		}
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "bootstrap", "src", "arm32on64", "Controls.java"))
	if err != nil {
		t.Fatal(err)
	}
	_, list, _ := strings.Cut(string(src), "NAMES = {")
	list, _, _ = strings.Cut(list, "};")
	var names []string
	for _, m := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(list, -1) {
		names = append(names, m[1])
	}
	if !slices.Equal(names, core.ControlNames) {
		t.Errorf("the bootstrap's controls are %q, the tool's %q", names, core.ControlNames)
	}
}
