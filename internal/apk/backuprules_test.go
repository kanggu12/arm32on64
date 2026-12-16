package apk

import (
	"reflect"
	"slices"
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
}
