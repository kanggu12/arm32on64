package pack

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/sign"
)

// certOf is the certificate a packed file is signed with.
func certOf(t *testing.T, path string) []byte {
	t.Helper()
	in, err := apk.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	cert, err := in.Base().Certificate()
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// TestCertificateOfItsOwn signs a packed app with a certificate of the app's own, the same every time, unless it updates a
// packed file that has the certificate every app packed before 0.4.1 shares: the file packed again, or the one it replaces.
func TestCertificateOfItsOwn(t *testing.T) {
	dir := t.TempDir()
	input := sampleAPK(t, dir)
	o := options(t, input)
	own, err := o.Key.ForPackage("org.example.sample")
	if err != nil {
		t.Fatal(err)
	}
	pack := func(o Options, output string) Result {
		t.Helper()
		o.Output = output
		res, err := Pack(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// A new app: its own, twice the same.
	res := pack(o, filepath.Join(dir, "one.apk"))
	pack(o, filepath.Join(dir, "two.apk"))
	if !bytes.Equal(certOf(t, res.Output), own.Cert.Raw) || !bytes.Equal(certOf(t, filepath.Join(dir, "two.apk")), own.Cert.Raw) {
		t.Fatal("not the app's own certificate")
	}
	if last := res.Changes[len(res.Changes)-1]; !strings.HasSuffix(last, ", in a certificate for this app alone") {
		t.Errorf("says %q", last)
	}
	// As an arm32on64 before 0.4.1 packed it: with the key's own.
	old := o
	old.Cert = CertShared
	old.CertWhy = "it says"
	before := pack(old, filepath.Join(dir, "before.apk"))
	if !o.Key.Shared(certOf(t, before.Output)) {
		t.Fatal("not the key's own certificate")
	}
	// Packed again, it updates itself.
	again := options(t, before.Output)
	again.Key = o.Key
	res = pack(again, filepath.Join(dir, "again.apk"))
	if !o.Key.Shared(certOf(t, res.Output)) ||
		!strings.HasSuffix(res.Changes[len(res.Changes)-1], ", in the certificate of the apps packed before 0.4.1, as the packed file has it") {
		t.Errorf("packed again: %q", res.Changes)
	}
	// A newer version packed in its place updates it.
	res = pack(o, before.Output)
	if !o.Key.Shared(certOf(t, res.Output)) || !res.Replaced ||
		!strings.HasSuffix(res.Changes[len(res.Changes)-1], ", as the packed file it replaces has it") {
		t.Errorf("in its place: %q", res.Changes)
	}
	// What Preview says, in the same words.
	o.Output = before.Output
	plan, err := Preview(context.Background(), o)
	if err != nil || !strings.HasSuffix(plan.Changes[len(plan.Changes)-1], ", as the packed file it replaces has it") {
		t.Errorf("preview: %q, %v", plan.Changes, err)
	}
	// Anywhere else, it is a new app: its own.
	res = pack(o, filepath.Join(dir, "elsewhere.apk"))
	if !bytes.Equal(certOf(t, res.Output), own.Cert.Raw) {
		t.Error("elsewhere: not its own")
	}
	// The packed file of another key, or another app's, gives no reason for the key's own.
	other, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	o.Key = other
	res = pack(o, filepath.Join(dir, "again.apk"))
	if mine, _ := other.ForPackage("org.example.sample"); !bytes.Equal(certOf(t, res.Output), mine.Cert.Raw) {
		t.Error("another key: not the app's own")
	}
	// What the device says goes over what the files say.
	o.Key, o.Cert = old.Key, CertOwn
	res = pack(o, filepath.Join(dir, "again.apk"))
	if !bytes.Equal(certOf(t, res.Output), own.Cert.Raw) {
		t.Error("told its own: not its own")
	}
	if _, err := os.Stat(filepath.Join(dir, "again.apk")); err != nil {
		t.Fatal(err)
	}
}
