package pack

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestOutputReplacesOnlyAPackedApp replaces an earlier packed file of that name, and says
// so, but refuses to write over any other file.
func TestOutputReplacesOnlyAPackedApp(t *testing.T) {
	dir := t.TempDir()
	o := options(t, sampleAPK(t, dir))
	o.Output = filepath.Join(dir, "out.apk")
	res, err := Pack(context.Background(), o)
	if err != nil || res.Replaced {
		t.Fatalf("first: replaced %v, %v", res.Replaced, err)
	}
	res, err = Pack(context.Background(), o)
	if err != nil || !res.Replaced {
		t.Fatalf("again: replaced %v, %v", res.Replaced, err)
	}
	// The original app under that name, and a file that is no app at all.
	other := filepath.Join(dir, "other.apk")
	for name, data := range map[string][]byte{"an app": read(t, o.Input), "a text": []byte("notes\n")} {
		if err := os.WriteFile(other, data, 0o644); err != nil {
			t.Fatal(err)
		}
		o.Output = other
		_, err := Pack(context.Background(), o)
		if err == nil || err.Error() != other+" exists and is not a packed app: remove it or choose another name" {
			t.Errorf("%s: %v", name, err)
		}
		if got := read(t, other); string(got) != string(data) {
			t.Errorf("%s was changed", name)
		}
	}
}
