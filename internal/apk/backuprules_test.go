package apk

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/axml"
)

// TestWhole tells the folders that a backup has all of, which are empty on the phone when they are in it.
func TestWhole(t *testing.T) {
	const shared = "Android/data/org.example.sample/files"
	all := []string{"files", "databases", "shared_prefs", "", shared}
	for _, c := range []struct {
		rules BackupRules
		want  []string
	}{
		{BackupRules{}, all},
		{BackupRules{None: true}, nil},
		{BackupRules{Not: []string{"shared_prefs/account.xml", "app_textures"}}, []string{"files", "databases", shared}},
		{BackupRules{Not: []string{shared + "/big"}}, all[:4]},
		{BackupRules{Only: []string{shared, "files/saves", "."}}, []string{"", shared}},
		{BackupRules{Only: []string{"files", "databases"}, Not: []string{"files/tmp"}}, []string{"databases"}},
	} {
		var got []string
		for _, folder := range all {
			if c.rules.Whole(folder) {
				got = append(got, folder)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.rules, got, c.want)
		}
	}
}

// TestBackupRules reads what an app keeps out of Android's backups, as the device it is on goes by it.
func TestBackupRules(t *testing.T) {
	in, err := Open("testdata/backup-rules.apk")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	for _, c := range []struct {
		about string
		sdk   int
		want  BackupRules
	}{
		{"Android 5 knows no rules", 22, BackupRules{}},
		// What is kept for the time before the unlock is in no backup anyway, and a path out of the folder is none.
		{"the files for every version", 27, BackupRules{Not: []string{"shared_prefs/account.xml", "databases/cache.db"}}},
		// The include that asks for an encrypted backup gives nothing over adb.
		{"the ones from Android 9 on", 30, BackupRules{Only: []string{"Android/data/org.example.sample/files", "files/saves"}, Not: []string{"files/saves/tmp"}}},
	} {
		if got := in.BackupRules(c.sdk); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.about, got, c.want)
		}
	}
	// The truth values: false keeps everything out, true nothing.
	manifest := in.Base().Manifest
	app := manifest.First("application")
	manifest.SetBool(app, axml.AttrFullBackupContent, false)
	if got := in.BackupRules(30); !reflect.DeepEqual(got, BackupRules{None: true}) {
		t.Errorf("false: %+v", got)
	}
	manifest.SetBool(app, axml.AttrFullBackupContent, true)
	if got := in.BackupRules(30); !reflect.DeepEqual(got, BackupRules{}) {
		t.Errorf("true: %+v", got)
	}
	// Code of its own for backups keeps all of it out from Android 7 on, unless it is for all of it.
	manifest.SetString(app, axml.AttrBackupAgent, ".Agent")
	for sdk, none := range map[int]bool{23: false, 24: true} {
		if got := in.BackupRules(sdk); got.None != none {
			t.Errorf("an agent on %d: %+v", sdk, got)
		}
	}
	manifest.SetBool(app, axml.AttrFullBackupOnly, true)
	if got := in.BackupRules(30); !reflect.DeepEqual(got, BackupRules{}) {
		t.Errorf("an agent for all of it: %+v", got)
	}
}

// rulesFile is a file with rules: each is its tag and its attributes, "include domain=file path=saves".
func rulesFile(rules ...string) *axml.Document {
	d := &axml.Document{}
	text := func(s string) uint32 {
		d.Strings = append(d.Strings, s)
		return uint32(len(d.Strings) - 1)
	}
	for _, r := range rules {
		f := strings.Fields(r)
		e := d.NewElement(f[0])
		for _, a := range f[1:] {
			name, value, _ := strings.Cut(a, "=")
			e.Attrs = append(e.Attrs, axml.Attr{NS: axml.NoIndex, Name: text(name), Raw: text(value), Type: axml.TypeString})
		}
		d.Nodes = append(d.Nodes, e)
	}
	return d
}

// TestRulesAsAndroidReadsThem holds the rules against what Android 11 gave for the same ones.
func TestRulesAsAndroidReadsThem(t *testing.T) {
	const top, ef = "full-backup-content", "Android/data/org.a/files"
	none := BackupRules{None: true}
	for _, c := range []struct {
		about string
		sdk   int
		rules []string
		want  BackupRules
	}{
		{"no rule", 30, []string{top}, BackupRules{}},
		{"another file", 30, []string{"rules", "include domain=file path=."}, none},
		{"a tag there is not", 30, []string{top, "include domain=file path=.", "included domain=file path=x"}, none},
		{"a domain there is not", 30, []string{top, "include domain=sharedprefs path=."}, BackupRules{}},
		{"paths Android refuses", 30, []string{top, "include domain=file path=no//such", "include domain=file path=../files"}, BackupRules{}},
		{"no path is all of the domain", 30, []string{top, "include domain=external", "include domain=root"}, BackupRules{Only: []string{ef, "."}}},
		{"a file from the top", 30, []string{top, "include domain=root path=files/saves"}, BackupRules{Only: []string{"files/saves"}}},
		{"a folder with a domain of its own gives nothing from the top", 30, []string{top, "include domain=root path=files"}, none},
		{"but is left out from there", 30, []string{top, "exclude domain=root path=files/"}, BackupRules{Not: []string{"files"}}},
		{"the storage before the unlock", 30, []string{top, "include domain=device_file path=."}, none},
		{"which Android 6 does not know", 23, []string{top, "include domain=device_file path=."}, BackupRules{}},
		{"another kind of backup", 30, []string{top, "include domain=file path=. requireFlags=clientSideEncryption|deviceToDeviceTransfer"}, none},
		{"a kind there is not", 30, []string{top, "include domain=file path=. requireFlags=other"}, BackupRules{Only: []string{"files"}}},
		{"a kind is one attribute too many before Android 9", 27, []string{top, "include domain=file path=. requireFlags=clientSideEncryption"}, none},
		{"and always for what to leave out", 30, []string{top, "exclude domain=file path=x requireFlags=clientSideEncryption"}, none},
	} {
		if got := readBackupRules(rulesFile(c.rules...), "org.a", c.sdk); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.about, got, c.want)
		}
	}
}
