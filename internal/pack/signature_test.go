package pack

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/sdktest"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// signedAPK writes the sample app as a store signs it, with files of its own beside the signature's.
func signedAPK(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "signed.apk")
	writeZip(t, p, []file{
		{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
		{"lib/armeabi-v7a/libmain.so", libMain, zipx.Deflate},
		{"META-INF/MANIFEST.MF", []byte("Manifest-Version: 1.0\r\n\r\nName: classes.dex\r\nSHA1-Digest: AA==\r\n\r\n"), zipx.Deflate},
		{"META-INF/CERT.SF", []byte("Signature-Version: 1.0\r\nX-Android-APK-Signed: 2\r\n\r\n"), zipx.Deflate},
		{"META-INF/CERT.RSA", []byte("the original's"), zipx.Deflate},
		{"META-INF/services/org.example.Service", []byte("org.example.Impl\n"), zipx.Deflate},
		{"META-INF/extra.mf", []byte("the app's own"), zipx.Deflate},
	})
	return p
}

// TestOldSignatureGoes leaves out the original's JAR signature, which is wrong for the packed app, and nothing else of
// that folder, and puts none in its place: only Android before 7 reads one.
func TestOldSignatureGoes(t *testing.T) {
	res, err := Pack(context.Background(), options(t, signedAPK(t, t.TempDir())))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for name := range entries(t, res.Output) {
		if strings.HasPrefix(name, "META-INF/") {
			got = append(got, name)
		}
	}
	slices.Sort(got)
	if want := []string{"META-INF/extra.mf", "META-INF/services/org.example.Service"}; !slices.Equal(got, want) {
		t.Errorf("in META-INF: %q, want %q", got, want)
	}
}

// TestEveryAPKVerifiesAlone has apksigner take each packed APK, a bundle's splits too, from the minimum SDK it says
// itself and from Android 7.
func TestEveryAPKVerifiesAlone(t *testing.T) {
	apksigner := sdktest.Tool(t, "apksigner")
	for _, in := range []string{signedAPK(t, t.TempDir()), sampleBundle(t, t.TempDir())} {
		o := options(t, in)
		o.WorkDir, o.APKsOnly = t.TempDir(), true
		res, err := Pack(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.APKs {
			for _, args := range [][]string{{"verify", p}, {"verify", "--min-sdk-version", "24", p}} {
				// Its warnings come on standard output. A new Java writes some of its own on the other, about apksigner.
				cmd := exec.Command(apksigner, args...)
				var said strings.Builder
				cmd.Stderr = &said
				if out, err := cmd.Output(); err != nil || len(out) > 0 {
					t.Errorf("%s %s: %v\n%s%s", filepath.Base(p), args, err, out, &said)
				}
			}
			if min := manifestOf(t, entries(t, p)).MinSDK; min != 24 {
				t.Errorf("%s: minimum SDK %d", filepath.Base(p), min)
			}
		}
	}
}

// TestDamageAnywhereIsFound refuses an app with one wrong byte in a file that packing only copies, whichever way it is
// kept in the archive: the packed app would carry it under a signature that says all is well.
func TestDamageAnywhereIsFound(t *testing.T) {
	for name, method := range map[string]uint16{"stored": zipx.Store, "compressed": zipx.Deflate} {
		dir := t.TempDir()
		p := filepath.Join(dir, "sample.apk")
		// Bytes that do not compress: a wrong one is wrong data, which only the checksum tells.
		var level []byte
		for i := range 4000 {
			level = append(level, byte(i*i*31>>7))
		}
		writeZip(t, p, []file{
			{"AndroidManifest.xml", read(t, "../axml/testdata/sample-manifest.bin"), zipx.Deflate},
			{"lib/armeabi-v7a/libmain.so", libMain, zipx.Deflate},
			{"assets/level.dat", level, method},
		})
		e := entries(t, p)["assets/level.dat"]
		at, err := e.DataOffset()
		if err != nil {
			t.Fatal(err)
		}
		data := bytes.Clone(read(t, p))
		data[at+int64(e.CompressedSize64)/2] ^= 0x10
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Pack(context.Background(), options(t, p)); err == nil || !strings.Contains(err.Error(), "is damaged (") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
