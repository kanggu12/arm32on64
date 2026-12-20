package sign

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"testing"
	"time"
)

// pinnedKey is the private key kept in testdata, as a Key with no certificate of its own: what a package's certificate
// is made from is the private key alone.
func pinnedKey(t *testing.T) *Key {
	t.Helper()
	data, err := os.ReadFile("testdata/package-key.pem")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		t.Fatal("no PEM in testdata/package-key.pem")
	}
	priv, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return &Key{Private: priv.(*rsa.PrivateKey)}
}

// TestPackageCertificateIsPinned makes a package's certificate from a key kept in testdata and compares it with the bytes
// it had when 0.4.1 was made: a change in the template, in Go's encoder or in what it depends on would make every app
// packed since then refuse its update. Neither the key file's own certificate nor the clock goes into it.
func TestPackageCertificateIsPinned(t *testing.T) {
	k := pinnedKey(t)
	for pkg, want := range map[string]string{
		"org.example.game": "8004d2be988edafeba6f910dd17c85131e958f33ed0e5101f3a0708863f6461c",
		"com.example.App2": "f8eab94107c582a467c5604e0aced2dad69097f052aa58d29d252f99d405ba96",
	} {
		own, err := k.ForPackage(pkg)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(own.Cert.Raw)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s: certificate %s, want %s", pkg, got, want)
		}
		if !own.Cert.NotBefore.Equal(time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)) ||
			!own.Cert.NotAfter.Equal(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)) {
			t.Errorf("%s: dates %v to %v", pkg, own.Cert.NotBefore, own.Cert.NotAfter)
		}
	}
	// The same private key in a key file whose own certificate was made again: the same certificate for a package.
	a, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	b := &Key{Private: a.Private, Cert: k.Cert}
	ca, err := a.ForPackage("org.example.game")
	if err != nil {
		t.Fatal(err)
	}
	cb, err := b.ForPackage("org.example.game")
	if err != nil {
		t.Fatal(err)
	}
	if string(ca.Cert.Raw) != string(cb.Cert.Raw) {
		t.Error("the key file's own certificate changed a package's")
	}
}
