package pack

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/sign"
)

// signingBlock finds the APK Signing Block of a packed APK, which has no comment: where it starts, and where the central
// directory after it starts.
func signingBlock(t *testing.T, apk []byte) (start, cd int) {
	t.Helper()
	eocd := apk[len(apk)-22:]
	if binary.LittleEndian.Uint32(eocd) != 0x06054b50 {
		t.Fatal("no end record")
	}
	cd = int(binary.LittleEndian.Uint32(eocd[16:]))
	size := int(binary.LittleEndian.Uint64(apk[cd-24:]))
	return cd - size - 8, cd
}

// graft puts the signing block of donor into target, as someone does who copies one APK's signature onto another: the
// certificate and the signatures are the donor's, and sign nothing of the target.
func graft(t *testing.T, donor, target []byte) []byte {
	t.Helper()
	ds, dcd := signingBlock(t, donor)
	ts, tcd := signingBlock(t, target)
	var out bytes.Buffer
	out.Write(target[:ts])
	out.Write(donor[ds:dcd])
	out.Write(target[tcd : len(target)-22])
	eocd := bytes.Clone(target[len(target)-22:])
	binary.LittleEndian.PutUint32(eocd[16:], uint32(ts+dcd-ds))
	out.Write(eocd)
	return out.Bytes()
}

// TestCertificateCopiedOntoAnApp holds that an APK that carries the key's own, shared certificate in a signing block that
// signs nothing of it gets the app's own certificate: packed again, and as the packed file a pack replaces. The key's
// certificate is in every app packed before 0.4.1, and anybody can copy it.
func TestCertificateCopiedOntoAnApp(t *testing.T) {
	dir := t.TempDir()
	input := sampleAPK(t, dir)
	o := options(t, input)
	own, err := o.Key.ForPackage("org.example.sample")
	if err != nil {
		t.Fatal(err)
	}
	// One of the person's apps packed before 0.4.1: the donor of the block.
	old := o
	old.Cert, old.CertWhy, old.Output = CertShared, "it says", filepath.Join(dir, "legacy.apk")
	if _, err := Pack(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	// The same app packed by someone else, with a key of theirs, and the block put in.
	someone, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	theirs := options(t, input)
	theirs.Key, theirs.Output = someone, filepath.Join(dir, "theirs.apk")
	// Something of theirs in it: packing is the same bytes for the same app and settings.
	theirs.Settings = core.Settings{core.KeyHUD: "on"}
	if _, err := Pack(context.Background(), theirs); err != nil {
		t.Fatal(err)
	}
	crafted := graft(t, read(t, old.Output), read(t, theirs.Output))
	if cert := certOf(t, writeFile(t, filepath.Join(dir, "probe.apk"), crafted)); !o.Key.Shared(cert) {
		t.Fatal("the crafted file does not carry the key's certificate")
	}
	// Packed again, as a file packed before.
	again := options(t, writeFile(t, filepath.Join(dir, "crafted.apk"), crafted))
	again.Key, again.Output = o.Key, filepath.Join(dir, "again.apk")
	res, err := Pack(context.Background(), again)
	if err == nil && !bytes.Equal(certOf(t, res.Output), own.Cert.Raw) {
		t.Errorf("packed again: %q", res.Changes)
	}
	// Beside the original, under the name a pack of it is written to.
	beside := filepath.Join(dir, "sample-arm32on64.apk")
	writeFile(t, beside, crafted)
	o.Output = ""
	res, err = Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Replaced || !bytes.Equal(certOf(t, res.Output), own.Cert.Raw) {
		t.Errorf("in place of it: replaced %v, %q", res.Replaced, res.Changes)
	}
	// The real one, packed again, still keeps the key's own certificate.
	real := options(t, old.Output)
	real.Key, real.Output = o.Key, filepath.Join(dir, "real-again.apk")
	if res, err = Pack(context.Background(), real); err != nil || !o.Key.Shared(certOf(t, res.Output)) {
		t.Errorf("the person's own file packed again: %v, %q", err, res.Changes)
	}
}

// writeFile writes data to path and returns the path.
func writeFile(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
