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
	// Only are the files and folders that are backed up, and nothing else is.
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
	return readBackupRules(doc, in.Base().Info.Package)
}

// readBackupRules reads the rules from their file.
func readBackupRules(doc *axml.Document, pkg string) BackupRules {
	var out BackupRules
	includes := doc.Elements("include")
	for _, e := range includes {
		// One that asks for an encrypted backup, or for a phone as its target, does not count for a backup over adb.
		if flags, ok := doc.Plain(e, "requireFlags"); ok && flags != "" {
			continue
		}
		if p, ok := rulePath(doc, e, pkg); ok {
			out.Only = append(out.Only, p)
		}
	}
	// With an include, nothing comes along but what the includes name.
	out.None = len(includes) > 0 && len(out.Only) == 0
	for _, e := range doc.Elements("exclude") {
		if p, ok := rulePath(doc, e, pkg); ok {
			out.Not = append(out.Not, p)
		}
	}
	return out
}

// rulePath is the file or folder a rule names. It is none for one Android does not take, and for the storage of the time
// before the phone is unlocked, which a backup over adb never has.
func rulePath(doc *axml.Document, e *axml.Node, pkg string) (string, bool) {
	domain, _ := doc.Plain(e, "domain")
	name, _ := doc.Plain(e, "path")
	folder, known := backupPlaces[domain]
	if domain == "external" {
		folder, known = "Android/data/"+pkg+"/files", true
	}
	// Android refuses a path out of its folder.
	if !known || strings.Contains(name, "..") {
		return "", false
	}
	return path.Join(folder, name), true
}
