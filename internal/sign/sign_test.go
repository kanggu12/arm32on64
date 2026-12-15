package sign

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kanggu12/arm32on64/internal/sdktest"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// testKey is made once: an RSA key takes a moment.
var (
	keyOnce sync.Once
	key     *Key
)

func testKey(t *testing.T) *Key {
	t.Helper()
	keyOnce.Do(func() {
		k, err := NewKey()
		if err != nil {
			t.Fatal(err)
		}
		key = k
	})
	return key
}

// unsigned writes a small APK-shaped zip with the sample manifest and an old signature.
func unsigned(t *testing.T, dir string) string {
	t.Helper()
	manifest, err := os.ReadFile("../axml/testdata/sample-manifest.bin")
	if err != nil {
		t.Fatal(err)
	}
	table, _ := os.ReadFile("../axml/testdata/sample-resources.arsc")
	path := filepath.Join(dir, "in.apk")
	f, _ := os.Create(path)
	w := zipx.NewWriter(f, flate.DefaultCompression)
	_ = w.Add("AndroidManifest.xml", manifest, zipx.Deflate)
	_ = w.Add("resources.arsc", table, zipx.Store)
	_ = w.Add("classes.dex", bytes.Repeat([]byte("dex\n"), 300), zipx.Deflate)
	_ = w.Add("lib/armeabi-v7a/libgame.so", bytes.Repeat([]byte{1, 2, 3, 4}, 70000), zipx.Store)
	_ = w.Add("assets/a-name-outside-ascii-ü.txt", []byte("x"), zipx.Deflate)
	_ = w.Add("META-INF/services/org.example.Service", []byte("impl\n"), zipx.Deflate)
	_ = w.Add("META-INF/OLD.RSA", []byte("stale"), zipx.Deflate)
	_ = w.Add("META-INF/OLD.SF", []byte("stale"), zipx.Deflate)
	_ = w.Add("META-INF/MANIFEST.MF", []byte("stale"), zipx.Deflate)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return path
}

// signFile signs the APK at in as packing does, entry by entry, into out.
func signFile(ctx context.Context, in, out string, k *Key, minSDK int) error {
	r, err := zip.OpenReader(in)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	w := NewWriter(ctx, f, k, minSDK)
	for _, e := range r.File {
		if SignatureFile(e.Name) {
			continue
		}
		if err := w.Copy(e, e.Name); err != nil {
			return err
		}
	}
	return w.Close()
}

// TestApksignerVerifies has apksigner check both schemes for an app's oldest Android, one that v3 counts from and a later
// one among them, and finds no trace of the old signature.
func TestApksignerVerifies(t *testing.T) {
	apksigner := sdktest.Tool(t, "apksigner")
	dir := t.TempDir()
	in := unsigned(t, dir)
	k := testKey(t)
	for _, minSDK := range []int{24, 28, 31} {
		out := filepath.Join(dir, "out.apk")
		if err := signFile(context.Background(), in, out, k, minSDK); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(apksigner, "verify", "--verbose", "--min-sdk-version", strconv.Itoa(minSDK), out)
		got, err := cmd.CombinedOutput()
		text := string(got)
		if err != nil {
			t.Fatalf("minSDK %d: apksigner: %v\n%s", minSDK, err, text)
		}
		wants := []string{"Verified using v3 scheme (APK Signature Scheme v3): true"}
		// apksigner checks v2 only for Android before 9, which reads nothing newer.
		if minSDK < 28 {
			wants = append(wants, "Verified using v2 scheme (APK Signature Scheme v2): true")
		}
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("minSDK %d: missing %q:\n%s", minSDK, want, text)
			}
		}
		if strings.Contains(text, "OLD") {
			t.Fatalf("old signature left behind:\n%s", text)
		}
	}
}

// TestSignatureFile tells the files of a JAR signature from an app's own in the same folder.
func TestSignatureFile(t *testing.T) {
	for name, want := range map[string]bool{
		"META-INF/MANIFEST.MF":         true,
		"META-INF/manifest.mf":         true,
		"META-INF/CERT.SF":             true,
		"META-INF/CERT.RSA":            true,
		"META-INF/cert.dsa":            true,
		"META-INF/KEY0.EC":             true,
		"META-INF/SIG-OLD":             true,
		"META-INF/extra.mf":            false,
		"META-INF/LICENSE.txt":         false,
		"META-INF/services/CERT.SF":    false,
		"assets/META-INF/CERT.RSA":     false,
		"META-INF/org.example.version": false,
	} {
		if got := SignatureFile(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// TestKeyFileAndExport makes, saves, exports and imports a key.
func TestKeyFileAndExport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf", "signing-key.pem")
	k1, made, err := LoadOrCreate(path)
	if err != nil || !made {
		t.Fatalf("create: %v made=%v", err, made)
	}
	k2, made, err := LoadOrCreate(path)
	if err != nil || made || k2.Fingerprint() != k1.Fingerprint() {
		t.Fatalf("reload: %v made=%v", err, made)
	}
	// Readable by its owner only. Windows has no such bits (Go reports 0666 for any file
	// that can be written); there the user's own profile folder keeps it private.
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", st.Mode().Perm())
	}
	exp := filepath.Join(dir, "key.export")
	if err := k1.Export(exp, "short"); err == nil {
		t.Fatal("a short password must be refused")
	}
	if err := k1.Export(exp, "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	// An export never goes over an existing file.
	if err := k1.Export(exp, "correct horse battery"); err == nil {
		t.Fatal("export over an existing file")
	}
	if _, _, err := Import(exp, "wrong password!", filepath.Join(dir, "other.pem")); err == nil {
		t.Fatal("a wrong password must be refused")
	}
	// Importing over a key keeps the old one aside.
	other, _, _ := LoadOrCreate(filepath.Join(dir, "other.pem"))
	k3, _, err := Import(exp, "correct horse battery", filepath.Join(dir, "other.pem"))
	if err != nil || k3.Fingerprint() != k1.Fingerprint() {
		t.Fatalf("import: %v", err)
	}
	old, _, err := LoadOrCreate(filepath.Join(dir, "other.pem.old"))
	if err != nil || old.Fingerprint() != other.Fingerprint() {
		t.Fatalf("the replaced key was not kept: %v", err)
	}
}

// TestKeyMadeOnce makes the key once when several packs start at once with no key yet:
// all of them sign with the one that got the name, and no temporary file is left.
func TestKeyMadeOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf", "signing-key.pem")
	const n = 4
	type got struct {
		fp   string
		made bool
		err  error
	}
	results := make(chan got, n)
	for range n {
		go func() {
			k, made, err := LoadOrCreate(path)
			if err != nil {
				results <- got{err: err}
				return
			}
			results <- got{k.Fingerprint(), made, nil}
		}()
	}
	var fps []string
	made := 0
	for range n {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		fps = append(fps, r.fp)
		if r.made {
			made++
		}
	}
	// One maker, one key for everyone, and the one on disk.
	onDisk, _, err := LoadOrCreate(path)
	if err != nil || made != 1 {
		t.Fatalf("%d made it: %v", made, err)
	}
	for _, fp := range fps {
		if fp != onDisk.Fingerprint() {
			t.Fatalf("signed with %s, the key on disk is %s", fp, onDisk.Fingerprint())
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("left in the folder: %v", entries)
	}
}

// TestKeyFolderRefused says in one sentence why no key could be made, and what to do.
func TestKeyFolderRefused(t *testing.T) {
	dir := t.TempDir()
	// A file where the folder should be: refused for anyone, the administrator included.
	blocker := filepath.Join(dir, "conf")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := LoadOrCreate(filepath.Join(blocker, "arm32on64", "signing-key.pem"))
	if err == nil || !strings.Contains(err.Error(), "cannot be made") || !strings.Contains(err.Error(), "set "+KeyEnv) ||
		strings.Count(err.Error(), blocker) != 1 {
		t.Fatalf("%v", err)
	}
}
