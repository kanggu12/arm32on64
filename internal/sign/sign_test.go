package sign

import (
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
	// A long name with characters outside ASCII, to cross the manifest's 72-byte lines.
	_ = w.Add("assets/a-rather-long-folder-name/with-a-file-name-that-goes-past-seventy-two-bytes-ü.txt", []byte("x"), zipx.Deflate)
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

// TestApksignerVerifies signs with both v1 digests and has apksigner check every scheme.
func TestApksignerVerifies(t *testing.T) {
	apksigner := sdktest.Tool(t, "apksigner")
	dir := t.TempDir()
	in := unsigned(t, dir)
	k := testKey(t)
	for _, minSDK := range []int{9, 24} {
		out := filepath.Join(dir, "out.apk")
		if err := File(context.Background(), in, out, k, minSDK); err != nil {
			t.Fatal(err)
		}
		// From the oldest Android the signature is made for, so the v1 one is checked too.
		cmd := exec.Command(apksigner, "verify", "--verbose", "--min-sdk-version", strconv.Itoa(minSDK), out)
		got, err := cmd.CombinedOutput()
		text := string(got)
		if err != nil {
			t.Fatalf("minSDK %d: apksigner: %v\n%s", minSDK, err, text)
		}
		wants := []string{
			"Verified using v2 scheme (APK Signature Scheme v2): true",
			"Verified using v3 scheme (APK Signature Scheme v3): true",
		}
		// apksigner checks the v1 signature only for Android before 7, which reads nothing else.
		if minSDK < 24 {
			wants = append(wants, "Verified using v1 scheme (JAR signing): true")
		}
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("minSDK %d: missing %q:\n%s", minSDK, want, text)
			}
		}
		// Only one signer: the old signature files are gone.
		if strings.Contains(text, "WARNING") && strings.Contains(text, "OLD") {
			t.Fatalf("old signature left behind:\n%s", text)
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

// TestWriteAttrLines checks the 72-byte line rule, also across a UTF-8 character.
func TestWriteAttrLines(t *testing.T) {
	var b bytes.Buffer
	writeAttr(&b, "Name", strings.Repeat("ü", 60))
	for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\r\n"), "\r\n") {
		if len(line) > 72 {
			t.Fatalf("line of %d bytes", len(line))
		}
	}
	// Joined again, the value is whole.
	joined := strings.ReplaceAll(b.String(), "\r\n ", "")
	if !strings.Contains(joined, strings.Repeat("ü", 60)) {
		t.Fatal("value broken")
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
