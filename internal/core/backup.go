package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// An app's way from one phone to another: what is on the old one (Scan), the app with its data in one file (Backup),
// and the app with that data on the new one (Restore). Move is both in one go.

// Mover takes apps and their data from one phone to another.
type Mover interface {
	// Scan finds the apps on a device that have 32-bit ARM code only, and the packed ones.
	Scan(ctx context.Context, serial string, progress func(Step)) ([]PhoneApp, error)
	// Backup writes an app on a device and its data into one file, and changes nothing there. The person at the device
	// may have to allow it: a Step with Asks says so.
	Backup(ctx context.Context, serial, pkg string, opts BackupOptions, progress func(Step)) (BackupResult, error)
	// Restore installs an app from a backup, packed for the device, and puts its data in place. It replaces no data
	// unless RestoreOptions.Replace says so: the error is a *HasDataError then. All of the data is copied beside the old
	// first: where that fails, or ctx ends, the app has the data it had. From then on it goes on to its end.
	Restore(ctx context.Context, serial, file string, opts RestoreOptions, progress func(Step)) (RestoreResult, error)
	// Move is a Backup on one device and its Restore on another. The app stays on the first as it is. Where the second
	// half fails the backup is kept: MoveResult.Kept says where.
	Move(ctx context.Context, from, to, pkg string, opts MoveOptions, progress func(Step)) (MoveResult, error)
	// Refresh gives a packed app on a device this version's runtime, without its app file. Its data, its settings and its
	// expansion files stay; settings go over the ones it was packed with.
	Refresh(ctx context.Context, serial, pkg string, settings Settings, progress func(Step)) (InstallResult, error)
}

// PhoneApp is an app on a device that a phone without 32-bit support runs only once it is packed, or a packed app.
type PhoneApp struct {
	// App is the app as Inspect would read it from its file. The path is empty.
	App ApkInfo `json:"app"`
	// Data is how much of its data a backup of the app gets.
	Data DataAccess `json:"data"`
	// Folders are the folders of the app's own outside of Android/data and Android/obb in the shared storage, which a
	// backup takes along: an app of the first years kept its files there, under its package name.
	Folders []string `json:"folders,omitempty"`
}

// RestoreSDK is Android 9, the first that an app's data goes into: its content tool is the first that writes files.
const RestoreSDK = 28

// DataAccess is how much of an app's data a backup can get.
type DataAccess string

// The kinds there are.
const (
	DataAll    DataAccess = "all"    // all of it
	DataShared DataAccess = "shared" // its files in the shared storage alone: the app keeps the rest out of Android's backups
	DataPart   DataAccess = "part"   // some of it: the app keeps some files and folders out of Android's backups
	// DataRefresh is none of it for now: the app was packed by a version that had no way to take data out. Refresh gives it
	// one, and all of the data comes along.
	DataRefresh DataAccess = "refresh"
)

// Word is a DataAccess in a list.
func (d DataAccess) Word() string {
	switch d {
	case DataShared:
		return "shared files"
	case DataPart:
		return "part of it"
	case DataRefresh:
		return "refresh first"
	}
	return "all"
}

// Note says what DataAccess means for the person, and "" for all of it.
func (d DataAccess) Note() string {
	switch d {
	case DataShared:
		return "Android keeps the data inside this app out of backups: only its files in the shared storage come along"
	case DataPart:
		return "This app keeps part of its data out of Android's backups: the backup says which part"
	case DataRefresh:
		return "The version that packed this app had no way to take data out: refresh the app first, which keeps its data"
	}
	return ""
}

// Saved is what a backup file says of itself.
type Saved struct {
	Package     string    `json:"package"`           // the app's package name
	Label       string    `json:"label"`             // the app's name
	VersionName string    `json:"version_name"`      // the app's version, for people
	VersionCode int64     `json:"version_code"`      // the app's version, for Android
	Created     time.Time `json:"created"`           // when the backup was made
	MadeWith    string    `json:"made_with"`         // the version of arm32on64 that made it
	App         bool      `json:"app"`               // whether the app is in it, with its expansion files, or its data alone
	Settings    Settings  `json:"settings"`          // the settings set on the phone, which a restore sets again
	Files       int64     `json:"files"`             // how many files of data for inside the app are in it
	Bytes       int64     `json:"bytes"`             // their size together
	FolderFiles int64     `json:"folder_files"`      // how many files of its folders of the shared storage are in it, apart
	FolderBytes int64     `json:"folder_bytes"`      // their size together
	Folders     []string  `json:"folders,omitempty"` // the folders of the shared storage that came along
	Missing     []string  `json:"missing,omitempty"` // what is not in it, and why, a sentence each
}

// BackupOptions says what a backup takes.
type BackupOptions struct {
	// Output is the file to write; "" names it after the package and the day, in the current folder.
	Output string `json:"output,omitempty"`
	// NoApp leaves the app and its expansion files out: the data alone.
	NoApp bool `json:"no_app,omitempty"`
	// Folders are more folders of the shared storage to take along, by their names there.
	Folders []string `json:"folders,omitempty"`
}

// BackupResult is what Backup wrote.
type BackupResult struct {
	Path   string `json:"path"`       // the file
	Size   int64  `json:"size_bytes"` // its size
	Serial string `json:"serial"`     // the device the app is on
	Saved  Saved  `json:"saved"`      // what is in it
}

// RestoreOptions says how a backup goes on a device.
type RestoreOptions struct {
	// NoApp puts the data into the app that is on the device, and installs nothing.
	NoApp bool `json:"no_app,omitempty"`
	// Settings go over the ones in the backup.
	Settings Settings `json:"settings,omitempty"`
	// Replace lets the backup replace data the app has on the device, and files of the same names in the folders of the
	// shared storage that it has. Without it, Restore stops with a HasDataError before anything is changed.
	Replace bool `json:"replace,omitempty"`
	// OtherPublisher installs the backup's app over the packed app on the device also when the two were made from apps of
	// different publishers (PublisherError), as PackOptions.OtherPublisher.
	OtherPublisher bool `json:"other_publisher,omitempty"`
	// Folders are the backup's folders of the shared storage that are not the app's own by their names, such as one that a
	// backup took with --folder, to put on the device too. The others stay in the backup: a backup that someone else made
	// may have any folder there, the camera's too.
	Folders []string `json:"folders,omitempty"`
}

// RestoreResult is what Restore did.
type RestoreResult struct {
	Serial string `json:"serial"` // the device
	Saved  Saved  `json:"saved"`  // what the backup says of itself
	// Install is the install of the app, nil when the app on the device was left as it is.
	Install *InstallResult `json:"install,omitempty"`
	// Data says whether data was put in place: a backup may have none.
	Data bool `json:"data"`
	// Files and Bytes are how many files of data were put in place, and their size, as in the backup and as the app counted
	// them; FolderFiles and FolderBytes the same of the folders put in place, apart, as Saved counts them.
	Files       int64 `json:"files"`
	Bytes       int64 `json:"bytes"`
	FolderFiles int64 `json:"folder_files"`
	FolderBytes int64 `json:"folder_bytes"`
	// Folders are the folders of the shared storage that were copied.
	Folders []string `json:"folders,omitempty"`
	// Storage says that an app which was there already got the shared storage now, for its folders.
	Storage bool `json:"storage,omitempty"`
	// Notes are what else there is to know, a sentence each.
	Notes []string `json:"notes,omitempty"`
}

// MoveOptions says how an app goes from one device to another.
type MoveOptions struct {
	// Keep is a file to keep the backup in; "" keeps none once the app has moved.
	Keep     string   `json:"keep,omitempty"`
	Folders  []string `json:"folders,omitempty"`  // as in BackupOptions
	Settings Settings `json:"settings,omitempty"` // as in RestoreOptions
	Replace  bool     `json:"replace,omitempty"`  // as in RestoreOptions
	// OtherPublisher is as in RestoreOptions.
	OtherPublisher bool `json:"other_publisher,omitempty"`
}

// MoveResult is what Move did.
type MoveResult struct {
	From string `json:"from"` // the device the app came from, where it stays as it was
	RestoreResult
	// Kept is the backup's file, when it was kept: as asked, or as the second half failed.
	Kept string `json:"kept,omitempty"`
}

// HasDataError stops a restore that would replace data the app has on the device.
type HasDataError struct {
	Package string // the app
	Serial  string // the device
	Files   int64  // how many files of data it has there
	Bytes   int64  // their size together
	// Folders are the backup's folders of the shared storage that are the app's own by their names and have files on the
	// device, and Others those that are not, which were named to be put there too.
	Folders, Others []string
	// Unknown says that the app there cannot tell whether it has data: an older version packed it, or it does not answer.
	Unknown bool
}

func (e *HasDataError) Error() string {
	var has []string
	if e.Files == 1 {
		has = append(has, "1 file")
	} else if e.Files > 0 {
		has = append(has, fmt.Sprintf("%d files", e.Files))
	}
	for _, f := range e.Folders {
		has = append(has, "the folder "+f)
	}
	// Folders that are not the app's have files of others, of which the backup replaces those of the same names.
	others := ""
	switch n := len(e.Others); {
	case n == 1:
		others = fmt.Sprintf("the folder %s of the shared storage on %s has files, and the backup's files would replace those of the same names", e.Others[0], e.Serial)
	case n > 1:
		others = fmt.Sprintf("the folders %s of the shared storage on %s have files, and the backup's files would replace those of the same names", strings.Join(e.Others, ", "), e.Serial)
	}
	switch {
	case e.Unknown:
		also := ""
		if len(has) > 0 {
			also = ", with " + strings.Join(has, " and ")
		}
		mine := fmt.Sprintf("%s is on %s already%s, and cannot say whether it has data there, which the backup would replace", e.Package, e.Serial, also)
		if others != "" {
			return mine + "; " + others
		}
		return mine
	case len(has) == 0:
		return others
	case others != "":
		return fmt.Sprintf("%s has data of its own on %s (%s), which the backup would replace; %s", e.Package, e.Serial, strings.Join(has, ", "), others)
	}
	return fmt.Sprintf("%s has data of its own on %s (%s), which the backup would replace", e.Package, e.Serial, strings.Join(has, ", "))
}

// RefreshError stops what the runtime in a packed app has no way to do, as an older version packed it: Refresh gives the
// app one that has.
type RefreshError struct {
	Package string // the app
	Why     string // what its runtime lacks, as a sentence about it
}

func (e *RefreshError) Error() string {
	return e.Why + ": run `arm32on64 refresh " + e.Package + "` first, which keeps its data"
}

// UnfinishedError is a restore that ended with some of the new data in place and the rest not, or without a word of which.
// That is news also for a person who stopped it.
type UnfinishedError struct{ Err error }

func (e *UnfinishedError) Error() string { return e.Err.Error() }

func (e *UnfinishedError) Unwrap() error { return e.Err }

// KeptError is a move that ended after its first half: the backup is there, and a restore of it goes on.
type KeptError struct {
	Err  error  // what ended it
	Path string // the backup
}

func (e *KeptError) Error() string { return e.Err.Error() + ". " + e.Where() }

func (e *KeptError) Unwrap() error { return e.Err }

// Where says where the backup is, and what goes on from there.
func (e *KeptError) Where() string {
	// What is in place by now is data that a restore would replace.
	replace := ""
	if errors.As(e.Err, new(*UnfinishedError)) {
		replace = "--replace "
	}
	return fmt.Sprintf("The backup is in %s: `arm32on64 restore %s%s` goes on from there", e.Path, replace, strconv.Quote(e.Path))
}

// PublisherError is an app file that would go over a packed app made from another publisher's app: someone else's copy of
// it, changed or not signed at all, which would get all of the app's data. Android refuses such an update of an app that
// was not packed, by its signature; packing gives both apps the same key, so arm32on64 compares the publishers itself.
// Install, Restore and Move stop with it before anything is changed, unless told OtherPublisher.
type PublisherError struct {
	Package string // the app
	Serial  string // the device
	// There is what the app there is, in words that follow its name and the device's: "was packed from an app signed by
	// certificate 3f2a19c0d1e2f3a4".
	There string
	File  string // the app file or backup, by its name
	Says  string // what that file is, in words that follow its name: "is not signed"
	// Unsure is that nothing tells the two publishers apart, nor says they are one: a file packed by an arm32on64 that kept
	// no word of whose app it was packed from may be the same publisher's.
	Unsure bool
}

func (e *PublisherError) Error() string {
	what := "someone else's app would get its data"
	if e.Unsure {
		what = "it may be another publisher's app, which would get its data"
	}
	return fmt.Sprintf("%s on %s %s, and %s %s: %s, and --other-publisher lets it", e.Package, e.Serial, e.There, e.File, e.Says, what)
}
