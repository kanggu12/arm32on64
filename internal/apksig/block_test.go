package apksig

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanggu12/arm32on64/internal/sign"
)

// signed writes a small APK, signed with k when it is given, and returns its bytes.
func signed(t *testing.T, k *sign.Key) []byte {
	t.Helper()
	var plain bytes.Buffer
	zw := zip.NewWriter(&plain)
	for _, name := range []string{"AndroidManifest.xml", "classes.dex", "res/raw/a.txt"} {
		w, _ := zw.Create(name)
		w.Write(bytes.Repeat([]byte(name), 100))
	}
	zw.Close()
	if k == nil {
		return plain.Bytes()
	}
	r, err := zip.NewReader(bytes.NewReader(plain.Bytes()), int64(plain.Len()))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "signed.apk")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := sign.NewWriter(context.Background(), f, k, 24)
	for _, e := range r.File {
		if err := w.Copy(e, e.Name); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestCertificateOfAnAPK reads the certificate an APK is signed with, and says when it has no signing block.
func TestCertificateOfAnAPK(t *testing.T) {
	k, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	own, err := k.ForPackage("org.example.app")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []*sign.Key{k, own} {
		data := signed(t, key)
		cert, err := Certificate(bytes.NewReader(data), int64(len(data)))
		if err != nil || !bytes.Equal(cert, key.Cert.Raw) {
			t.Errorf("%s: %v", key.Cert.Subject, err)
		}
	}
	data := signed(t, nil)
	if _, err := Certificate(bytes.NewReader(data), int64(len(data))); !errors.Is(err, ErrNoBlock) {
		t.Errorf("unsigned: %v", err)
	}
	if _, err := Certificate(bytes.NewReader([]byte("not a zip")), 9); err == nil {
		t.Error("not a zip: read")
	}
}
