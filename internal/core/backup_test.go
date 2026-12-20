package core

import "testing"

// TestHasDataErrorSaysWhose holds that the question before a restore calls only the app's own data its own: a folder of the
// shared storage that is not the app's by its name has others' files, of which the backup replaces those of the same names.
func TestHasDataErrorSaysWhose(t *testing.T) {
	for want, e := range map[string]HasDataError{
		"org.example.game has data of its own on S (12 files, the folder org.example.game), which the backup would replace": {
			Package: "org.example.game", Serial: "S", Files: 12, Folders: []string{"org.example.game"}},
		"the folder DCIM of the shared storage on S has files, and the backup's files would replace those of the same names": {
			Package: "org.example.game", Serial: "S", Others: []string{"DCIM"}},
		"org.example.game has data of its own on S (1 file), which the backup would replace; the folders DCIM, Download of the shared storage " +
			"on S have files, and the backup's files would replace those of the same names": {
			Package: "org.example.game", Serial: "S", Files: 1, Others: []string{"DCIM", "Download"}},
		"org.example.game is on S already, and cannot say whether it has data there, which the backup would replace; the folder DCIM of the " +
			"shared storage on S has files, and the backup's files would replace those of the same names": {
			Package: "org.example.game", Serial: "S", Unknown: true, Others: []string{"DCIM"}},
	} {
		if got := e.Error(); got != want {
			t.Errorf("%+v:\n%s\nwant\n%s", e, got, want)
		}
	}
}
