package sign

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/sdktest"
)

// TestCertificateOfThePackage makes each package a certificate of its own from one key: the same bytes every time and
// after the key is read again, another for another package and for another key, naming the package, with the key's
// dates, and none of them the key's own.
func TestCertificateOfThePackage(t *testing.T) {
	k := testKey(t)
	a, err := k.ForPackage("org.example.game")
	if err != nil {
		t.Fatal(err)
	}
	again, err := k.ForPackage("org.example.game")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Cert.Raw, again.Cert.Raw) {
		t.Fatal("two certificates for one package")
	}
	// The key as a file on another computer, read back.
	data, err := k.pemBytes()
	if err != nil {
		t.Fatal(err)
	}
	read, err := parsePEM(data)
	if err != nil {
		t.Fatal(err)
	}
	if moved, err := read.ForPackage("org.example.game"); err != nil || !bytes.Equal(moved.Cert.Raw, a.Cert.Raw) {
		t.Fatalf("another certificate from the same key read again: %v", err)
	}
	other, err := k.ForPackage("org.example.other")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(other.Cert.Raw, a.Cert.Raw) || a.Cert.SerialNumber.Cmp(other.Cert.SerialNumber) == 0 {
		t.Fatal("two packages, one certificate")
	}
	if bytes.Equal(a.Cert.Raw, k.Cert.Raw) || k.Shared(a.Cert.Raw) || !k.Shared(k.Cert.Raw) {
		t.Fatal("the package's certificate is the key's own")
	}
	if a.Cert.Subject.CommonName != "org.example.game" || a.Cert.Subject.String() != "CN=org.example.game,OU=arm32on64" ||
		a.Cert.Issuer.String() != a.Cert.Subject.String() {
		t.Errorf("subject %s, issuer %s", a.Cert.Subject, a.Cert.Issuer)
	}
	if !a.Cert.NotBefore.Equal(k.Cert.NotBefore) || !a.Cert.NotAfter.Equal(k.Cert.NotAfter) || a.Cert.SerialNumber.Sign() <= 0 ||
		a.Cert.SerialNumber.BitLen() > 127 {
		t.Errorf("dates %v to %v, serial %v", a.Cert.NotBefore, a.Cert.NotAfter, a.Cert.SerialNumber)
	}
	// It is the key's: the same private key, and a certificate that it signed.
	if a.Private != k.Private || a.Cert.CheckSignature(a.Cert.SignatureAlgorithm, a.Cert.RawTBSCertificate, a.Cert.Signature) != nil {
		t.Error("not the key's own certificate")
	}
	// Another key gives another.
	k2, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := k2.ForPackage("org.example.game"); err != nil || bytes.Equal(b.Cert.Raw, a.Cert.Raw) {
		t.Fatalf("another key, the same certificate: %v", err)
	}
}

// TestPackageCertificateOnAnAPK signs an APK twice with a package's certificate, byte for byte alike, and has apksigner
// name that certificate.
func TestPackageCertificateOnAnAPK(t *testing.T) {
	dir := t.TempDir()
	in := unsigned(t, dir)
	k, err := testKey(t).ForPackage("org.example.sample")
	if err != nil {
		t.Fatal(err)
	}
	var signed [][]byte
	for _, name := range []string{"one.apk", "two.apk"} {
		out := filepath.Join(dir, name)
		if err := signFile(context.Background(), in, out, k, 24); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		signed = append(signed, data)
	}
	if !bytes.Equal(signed[0], signed[1]) {
		t.Error("two packs of one app differ")
	}
	apksigner := sdktest.Tool(t, "apksigner")
	got, err := exec.Command(apksigner, "verify", "--print-certs", "--min-sdk-version", "24", filepath.Join(dir, "one.apk")).CombinedOutput()
	if err != nil {
		t.Fatalf("apksigner: %v\n%s", err, got)
	}
	sum := sha256.Sum256(k.Cert.Raw)
	if !strings.Contains(string(got), "certificate DN: CN=org.example.sample, OU=arm32on64") ||
		!strings.Contains(string(got), "certificate SHA-256 digest: "+hex.EncodeToString(sum[:])) {
		t.Errorf("apksigner says:\n%s", got)
	}
}
