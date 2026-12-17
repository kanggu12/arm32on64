package apk

import (
	"path"
	"slices"
	"strings"

	"github.com/kanggu12/arm32on64/internal/axml"
)

// BackupRules are what an app says of Android's backups of its data, besides allowing them (android:fullBackupContent).
// None of the three: all of it is backed up.
type BackupRules struct {
	// None says that the app lets Android back up nothing at all.
	None bool
	// Only are the files and folders that are backed up, and nothing else is. "." is what the app has in its own folder beside
	// its files, databases and preferences, here as in Not.
	Only []string
	// Not are the files and folders that are left out.
	Not []string
}

// Whole reports whether Android backs up all of one of the app's folders: files, databases, shared_prefs, its folder in the
// shared storage, or with "" what the app has beside the first three. Of any other folder nobody can say from a backup that
// it is empty on the phone.
func (r BackupRules) Whole(folder string) bool {
	// A rule counts for the folder it is in, and for no other: the whole of "" does not have the files in it.
	within := func(rule string) bool {
		for _, place := range backupPlaces {
			if place != "" && (rule == place || strings.HasPrefix(rule, place+"/")) {
				return place == folder
			}
		}
		if strings.HasPrefix(rule, "Android/data/") {
			return rule == folder || strings.HasPrefix(rule, folder+"/")
		}
		return folder == ""
	}
	if r.None || slices.ContainsFunc(r.Not, within) {
		return false
	}
	return len(r.Only) == 0 || slices.ContainsFunc(r.Only, func(rule string) bool { return rule == folder || rule == "." && folder == "" })
}

// backupPlaces are the folders the rules name, as they are called on a phone: what is inside the app is under its own
// folder there, and "external" is its folder in the shared storage.
var backupPlaces = map[string]string{"root": "", "file": "files", "database": "databases", "sharedpref": "shared_prefs"}

// besideRoot are the folders that Android passes over in an app's own folder: three have a domain of their own, and the
// others are in no backup. A rule for what is inside of one counts all the same.
var besideRoot = []string{"files", "databases", "shared_prefs", "cache", "code_cache", "no_backup", "lib"}

// BackupRules reads the rules a device with Android's API level sdk goes by.
func (in *Input) BackupRules(sdk int) BackupRules {
	// Android 6 is the first that knows them.
	if sdk < 23 {
		return BackupRules{}
	}
	manifest := in.Base().Manifest
	app := manifest.First("application")
	if app == nil {
		return BackupRules{}
	}
	// An app with code of its own for backups, which picks what goes to Google's, is in none over adb from Android 7 on: not
	// unless it says that the code is for backups of all its data.
	if manifest.Get(app, axml.AttrBackupAgent) != nil && sdk >= 24 {
		if all, _ := manifest.Int(app, axml.AttrFullBackupOnly); all == 0 {
			return BackupRules{None: true}
		}
	}
	ref, named := manifest.Ref(app, axml.AttrFullBackupContent)
	if !named {
		// Written as a truth value: false keeps all of the data out.
		on, written := manifest.Int(app, axml.AttrFullBackupContent)
		return BackupRules{None: written && on == 0}
	}
	// Of the files for several versions of Android, the one for the newest that the device is not older than.
	file, best := "", -1
	for _, t := range in.tables() {
		for _, v := range t.Files(ref) {
			if since := int(v.Config.SDK); since <= sdk && since > best {
				file, best = v.String, since
			}
		}
	}
	if file == "" {
		return BackupRules{}
	}
	// Rules are a few lines. Ones that cannot be read count as none: what Android leaves out shows in its backup.
	data, err := in.ReadFile(file, 1<<20)
	if err != nil {
		return BackupRules{}
	}
	doc, err := axml.Parse(data)
	if err != nil {
		return BackupRules{}
	}
	return readBackupRules(doc, in.Base().Info.Package, sdk)
}

// readBackupRules reads the rules from their file as Android does (FullBackup.BackupScheme): a rule that makes no sense to
// it counts for nothing, and a file that does not have the form it wants keeps everything out.
func readBackupRules(doc *axml.Document, pkg string, sdk int) BackupRules {
	var out BackupRules
	includes := false
	for i, e := range doc.Elements("") {
		tag := doc.Str(e.Name)
		if i == 0 {
			if tag != "full-backup-content" {
				return BackupRules{None: true}
			}
			continue
		}
		// What to include may name the kinds of backup it is for, from Android 9 on.
		most := 2
		if tag == "include" && sdk >= 28 {
			most = 3
		}
		if tag != "include" && tag != "exclude" || len(e.Attrs) > most {
			return BackupRules{None: true}
		}
		place, known := rulePath(doc, e, pkg, sdk)
		if !known {
			continue
		}
		if tag == "exclude" {
			if place != "" {
				out.Not = append(out.Not, place)
			}
			continue
		}
		// With an include, nothing comes along but what the includes name.
		includes = true
		// One that asks for an encrypted backup, or for a phone as its target, gives nothing to a backup over adb.
		if flags, _ := doc.Plain(e, "requireFlags"); sdk >= 28 && asksForMore(flags) {
			continue
		}
		if domain, _ := doc.Plain(e, "domain"); place != "" && !(domain == "root" && slices.Contains(besideRoot, place)) {
			out.Only = append(out.Only, place)
		}
	}
	out.None = includes && len(out.Only) == 0
	return out
}

// asksForMore reports whether an include's flags ask for a kind of backup. Android passes over a flag it does not know.
func asksForMore(flags string) bool {
	return slices.ContainsFunc(strings.Split(flags, "|"), func(f string) bool {
		return f == "clientSideEncryption" || f == "deviceToDeviceTransfer" || f == "fakeClientSideEncryption"
	})
}

// rulePath is the file or folder a rule names: "." for the app's own folder, and "" for one in the storage of the time
// before the phone is unlocked, which a restore has no place for. known is false for a rule that Android passes over.
func rulePath(doc *axml.Document, e *axml.Node, pkg string, sdk int) (place string, known bool) {
	domain, _ := doc.Plain(e, "domain")
	name, _ := doc.Plain(e, "path")
	folder, known := backupPlaces[domain]
	inner, early := strings.CutPrefix(domain, "device_")
	switch _, there := backupPlaces[inner]; {
	case domain == "external":
		folder, known = "Android/data/"+pkg+"/files", true
	case early && there && sdk >= 24:
		known = true
	default:
		early = false
	}
	// Android refuses a path out of its folder, and one with two slashes in a row.
	if !known || strings.Contains(name, "..") || strings.Contains(name, "//") {
		return "", false
	}
	if early {
		return "", true
	}
	return path.Join(".", folder, name), true
}
