package apksig

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/sign"
)

// testdata reads a file of testdata.
func testdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// verify verifies an APK's bytes.
func verify(data []byte) (Signer, error) {
	return Verify(context.Background(), bytes.NewReader(data), int64(len(data)))
}

// TestEverySignature reads who signed each of the APKs signed by Android's and Java's own tools, in every scheme and with
// every kind of key, as apksigner names them.
func TestEverySignature(t *testing.T) {
	for _, c := range []struct {
		file    string
		certs   []string // the keys, by their certificates' files
		lineage []string
	}{
		{"v1-sha1-rsa.apk", []string{"rsa"}, nil},
		{"v1-ec.apk", []string{"ec"}, nil},
		{"v1-dsa.apk", []string{"dsa"}, nil},
		{"v1-two.apk", []string{"rsa", "two"}, nil},
		{"jarsigner-sha1.apk", []string{"rsa"}, nil},
		{"jarsigner-sha256.apk", []string{"rsa"}, nil},
		{"v123-rsa.apk", []string{"rsa"}, nil},
		{"v23-ec.apk", []string{"ec"}, nil},
		{"v23-dsa.apk", []string{"dsa"}, nil},
		{"rotated-v3.apk", []string{"new"}, []string{"old", "new"}},
		{"rotated-v31.apk", []string{"new"}, []string{"old", "new"}},
	} {
		s, err := verify(testdata(t, c.file))
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		var want [][]byte
		for _, k := range c.certs {
			want = append(want, testdata(t, k+".der"))
		}
		if len(s.Certs) != len(want) {
			t.Errorf("%s: %d signers", c.file, len(s.Certs))
			continue
		}
		for _, w := range want {
			found := false
			for _, got := range s.Certs {
				found = found || bytes.Equal(got, w)
			}
			if !found {
				t.Errorf("%s: a signer is missing", c.file)
			}
		}
		if len(s.Lineage) != len(c.lineage) {
			t.Errorf("%s: a lineage of %d", c.file, len(s.Lineage))
			continue
		}
		for i, k := range c.lineage {
			if !bytes.Equal(s.Lineage[i].Cert, testdata(t, k+".der")) {
				t.Errorf("%s: lineage %d is not %s", c.file, i, k)
			}
		}
		// The old key lets the new one take its data, as apksigner rotate gives it by default.
		if len(s.Lineage) > 0 && s.Lineage[0].Flags&CapInstalledData == 0 {
			t.Errorf("%s: flags %x", c.file, s.Lineage[0].Flags)
		}
	}
}

// rewrite copies an APK through archive/zip, which drops its signing block, changing what change says: an entry's
// contents by its name, nil to leave one out, and new entries under names it does not have.
func rewrite(t *testing.T, data []byte, change map[string][]byte) []byte {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	seen := map[string]bool{}
	for _, f := range r.File {
		seen[f.Name] = true
		repl, changed := change[f.Name]
		switch {
		case changed && repl == nil:
			continue
		case changed:
			e, _ := w.Create(f.Name)
			e.Write(repl)
		default:
			if err := w.Copy(f); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, data := range change {
		if !seen[name] && data != nil {
			e, _ := w.Create(name)
			e.Write(data)
		}
	}
	w.Close()
	return out.Bytes()
}

// TestChangedAfterSigning finds an APK that was changed after it was signed, or whose signature was taken apart, and one
// with no signature at all: what someone else's copy of an app looks like.
func TestChangedAfterSigning(t *testing.T) {
	v1, all := testdata(t, "v1-sha1-rsa.apk"), testdata(t, "v123-rsa.apk")
	var file string
	if r, err := zip.NewReader(bytes.NewReader(v1), int64(len(v1))); err == nil {
		for _, f := range r.File {
			if strings.HasPrefix(f.Name, "res/") {
				file = f.Name
				break
			}
		}
	}
	if file == "" {
		t.Fatal("no file to change")
	}
	// A byte of an entry's compressed data in an APK of the newer schemes.
	flipped := bytes.Clone(all)
	flipped[100] ^= 0x01
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"a file changed":          {rewrite(t, v1, map[string][]byte{file: []byte("changed")}), &BrokenError{}},
		"a file added":            {rewrite(t, v1, map[string][]byte{"assets/added.txt": []byte("x")}), &BrokenError{}},
		"its signature taken out": {rewrite(t, v1, map[string][]byte{"META-INF/RSA.RSA": nil, "META-INF/RSA.SF": nil, "META-INF/MANIFEST.MF": nil}), ErrUnsigned},
		"its block taken out":     {rewrite(t, all, nil), &BrokenError{}},
		"a byte changed":          {flipped, &BrokenError{}},
		"never signed":            {rewrite(t, v1, map[string][]byte{"META-INF/RSA.RSA": nil, "META-INF/RSA.SF": nil}), ErrUnsigned},
		"manifest changed":        {rewrite(t, v1, map[string][]byte{"META-INF/MANIFEST.MF": []byte("Manifest-Version: 1.0\r\n\r\n")}), &BrokenError{}},
	} {
		_, err := verify(c.data)
		var be *BrokenError
		switch {
		case errors.Is(c.want, ErrUnsigned) && !errors.Is(err, ErrUnsigned):
			t.Errorf("%s: %v, want not signed", name, err)
		case !errors.Is(c.want, ErrUnsigned) && !errors.As(err, &be):
			t.Errorf("%s: %v, want a signature that does not hold", name, err)
		}
	}
}

// TestPackedAppsVerify reads the signer of an APK signed as packing signs, with either certificate of a key.
func TestPackedAppsVerify(t *testing.T) {
	k, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	own, err := k.ForPackage("org.example.app")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []*sign.Key{k, own} {
		s, err := verify(signed(t, key))
		if err != nil || len(s.Certs) != 1 || !bytes.Equal(s.Certs[0], key.Cert.Raw) {
			t.Errorf("%s: %v", key.Cert.Subject, err)
		}
	}
}

// TestDamagedAnywhere reads signed APKs with bytes changed anywhere: an error, and no crash.
func TestDamagedAnywhere(t *testing.T) {
	for _, name := range []string{"v1-two.apk", "rotated-v31.apk", "jarsigner-sha1.apk"} {
		whole := testdata(t, name)
		for i := 0; i < len(whole); i += 7 {
			data := bytes.Clone(whole)
			data[i] ^= 0xa5
			verify(data)
			Certificate(bytes.NewReader(data), int64(len(data)))
		}
		// Cut anywhere.
		for i := 0; i < len(whole); i += 97 {
			if _, err := verify(whole[:i]); err == nil {
				t.Fatalf("%s cut at %d verifies", name, i)
			}
		}
	}
}

// TestStopsWhenAsked stops reading a large APK when the context ends.
func TestStopsWhenAsked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, name := range []string{"v123-rsa.apk", "v1-sha1-rsa.apk"} {
		data := testdata(t, name)
		if _, err := Verify(ctx, bytes.NewReader(data), int64(len(data))); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
