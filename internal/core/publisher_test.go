package core

import "testing"

// TestPublisherErrorSaysWhatIsKnown says that another publisher's app would get the app's data where the two are known
// to differ, and that it may be another publisher's where nothing says.
func TestPublisherErrorSaysWhatIsKnown(t *testing.T) {
	e := &PublisherError{Package: "org.example.game", Serial: "R5CX10ABCDE", There: "was packed from an app signed by certificate 3f2a19c0d1e2f3a4",
		File: "game.apk", Says: "is not signed"}
	if got, want := e.Error(), "org.example.game on R5CX10ABCDE was packed from an app signed by certificate 3f2a19c0d1e2f3a4, and "+
		"game.apk is not signed: someone else's app would get its data, and --other-publisher lets it"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	e.Says, e.Unsure = "was packed with your key by arm32on64 0.4.0 or earlier, which kept no word of whose app it was packed from", true
	if got, want := e.Error(), "org.example.game on R5CX10ABCDE was packed from an app signed by certificate 3f2a19c0d1e2f3a4, and "+
		"game.apk was packed with your key by arm32on64 0.4.0 or earlier, which kept no word of whose app it was packed from: it may be "+
		"another publisher's app, which would get its data, and --other-publisher lets it"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
