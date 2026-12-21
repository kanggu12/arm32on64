package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
)

// TestControllerImportExportClear holds that the controller's box puts a file's mapping on the device, writes the
// device's to a file as the command line writes it, and clears it, each in the words of the page after.
func TestControllerImportExportClear(t *testing.T) {
	s := newTestService()
	// Field Notes, which has none, gets the file's.
	m := press(start(s, 120, 40), strings.Fields("tab enter c i type:~/marble-run-controls.txt enter")...)
	res, err := s.Controls(context.Background(), "R5CX10ABCDE", "com.example.fieldnotes")
	if err != nil || res.Controls.Text() != "# arm32on64 controller\nlandscape\na 0.900 0.800\nlstick 0.150 0.750 0.120\n" {
		t.Errorf("on the device: %q, %v", res.Controls.Text(), err)
	}
	if m.ap.app.Controls != 2 || m.dlg != nil {
		t.Errorf("the page has %d places, box %+v", m.ap.app.Controls, m.dlg)
	}
	// Exported to where the box says: the file the command line writes.
	m = press(m, strings.Fields("c e enter")...)
	fs := m.fs.(*memFS)
	if got := fs.texts["/home/user/com.example.fieldnotes-controls.txt"]; got != res.Controls.Text() {
		t.Errorf("exported %q", got)
	}
	if m.toast == nil || m.toast.text != "Exported the controller of Field Notes to ~/com.example.fieldnotes-controls.txt" {
		t.Errorf("toast %+v", m.toast)
	}
	// Cleared, after the question.
	m = press(m, strings.Fields("c x enter")...)
	if res, _ := s.Controls(context.Background(), "R5CX10ABCDE", "com.example.fieldnotes"); res.Controls.Count() != 0 || m.ap.app.Controls != 0 {
		t.Errorf("not cleared: %q, page %d", res.Controls.Text(), m.ap.app.Controls)
	}
}

// TestControllerFileMistakes keeps the import box open with what is wrong: no file, a folder, a wrong line, and a
// file without places; nothing reaches the device.
func TestControllerFileMistakes(t *testing.T) {
	s := newTestService()
	m := press(start(s, 120, 40), strings.Fields("tab enter c i")...)
	m.fs.(*memFS).texts["/home/user/empty.txt"] = "# nothing yet\n"
	m.fs.(*memFS).entries["/home/user/empty.txt"] = fileEntry{name: "empty.txt"}
	for _, tc := range []struct{ typed, want string }{
		{"", "Type where the file is."},
		{"-", "Type a file's name."},
		{"~/none.txt", "No file is at ~/none.txt."},
		{"~/Saves", "No file is at ~/Saves."},
		{"~/wrong-controls.txt", "wrong-controls.txt, line 2: turbo is not a control of a controller."},
		{"~/empty.txt", "It has no places."},
	} {
		keys := []string{"ctrl+u"}
		if tc.typed != "" {
			keys = append(keys, "type:"+tc.typed)
		}
		m = press(m, append(keys, "enter")...)
		if m.dlg == nil || m.dlg.err != tc.want {
			t.Errorf("%q: %+v", tc.typed, m.dlg)
		}
	}
	if res, _ := s.Controls(context.Background(), "R5CX10ABCDE", "com.example.fieldnotes"); res.Controls.Count() != 0 {
		t.Errorf("the device got %q", res.Controls.Text())
	}
}

// TestControllerExportToADash refuses "-", the command line's standard output, as a file to save to: the box stays.
func TestControllerExportToADash(t *testing.T) {
	m := press(start(newTestService(), 120, 40), strings.Fields("tab enter c i type:~/marble-run-controls.txt enter c e ctrl+u type:- enter")...)
	if m.dlg == nil || m.dlg.err != "Type a file's name." {
		t.Errorf("box %+v", m.dlg)
	}
}

// TestControlsFileNamedDash holds that a mapping file of the interface's own named "-" is a file in the current folder,
// never standard input or output.
func TestControlsFileNamedDash(t *testing.T) {
	t.Chdir(t.TempDir())
	c := core.Controls{Landscape: []core.Place{{Control: "a", X: .5, Y: .5}}}
	if err := (osFS{}).writeControls("-", c); err != nil {
		t.Fatal(err)
	}
	got, err := osFS{}.readControls("-")
	if err != nil || got.Text() != c.Text() {
		t.Errorf("read back %q, %v", got.Text(), err)
	}
}

// TestControllerOfAnOlderApp asks to refresh an app whose runtime is from before the mapping, as a setting it lacks
// does, and an app whose 32-bit code the phone runs itself has no controller key.
func TestControllerOfAnOlderApp(t *testing.T) {
	s := &olderControls{testService: newTestService()}
	m := press(start(s, 120, 40), strings.Fields("tab enter c")...)
	if m.dlg == nil || m.dlg.title != "Refresh Field Notes?" || !strings.Contains(strings.Join(m.dlg.text, " "), "has no controller mapping") {
		t.Errorf("box %+v", m.dlg)
	}
	native := newTestService()
	packedOnOldPhone(native)
	m = press(start(native, 120, 40), strings.Fields("down tab enter")...)
	if !m.ap.app.Native {
		t.Fatalf("the page is of %+v", m.ap.app)
	}
	if m = press(m, "c"); m.dlg != nil || m.ap.working {
		t.Errorf("a native app's page took c: %+v", m.dlg)
	}
}

// olderControls is the made-up service with apps packed before the mapping.
type olderControls struct{ *testService }

func (s *olderControls) Controls(ctx context.Context, serial, pkg string) (core.ControlsResult, error) {
	return core.ControlsResult{}, &core.RefreshError{Package: pkg, Why: pkg + " was packed by an older arm32on64, which has no controller mapping"}
}
