package backup

import (
	"archive/tar"
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core"
)

// tarFile is a file or a folder in Android's backup.
type tarFile struct {
	name, data string
	mode       int64
	kind       byte
}

// plainTar is the tar in Android's backup, compressed as it is there.
func plainTar(t *testing.T, files []tarFile) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zlib.NewWriter(&out)
	w := tar.NewWriter(z)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.data)), ModTime: day, Typeflag: f.kind}
		if f.kind == 0 {
			h.Typeflag = tar.TypeReg
		}
		if f.kind == tar.TypeSymlink {
			h.Linkname = "/data/data/other"
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, f.data)
	}
	w.Close()
	z.Close()
	return out.Bytes()
}

// open is that without a password, and sealed is it with one, as Android seals it: the key from the password opens an
// envelope with the key of the data.
func open(body []byte) []byte { return append([]byte("ANDROID BACKUP\n5\n1\nnone\n"), body...) }

func sealed(t *testing.T, password string, body []byte) []byte {
	t.Helper()
	random := func(n int) []byte { b := make([]byte, n); rand.Read(b); return b }
	seal := func(key, iv, data []byte) []byte {
		block, err := aes.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		pad := aes.BlockSize - len(data)%aes.BlockSize
		data = append(slices.Clone(data), bytes.Repeat([]byte{byte(pad)}, pad)...)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
		return data
	}
	salt, checksum, iv, key, dataIV := random(64), random(64), random(16), random(32), random(16)
	const rounds = 1000
	fromPassword, err := pbkdf2.Key(sha1.New, password, salt, rounds, 32)
	if err != nil {
		t.Fatal(err)
	}
	envelope := slices.Concat([]byte{16}, dataIV, []byte{32}, key, []byte{32}, random(32))
	head := fmt.Sprintf("ANDROID BACKUP\n4\n1\nAES-256\n%X\n%X\n%d\n%X\n%s\n", salt, checksum, rounds, iv, strings.ToUpper(hex.EncodeToString(seal(fromPassword, iv, envelope))))
	return append([]byte(head), seal(key, dataIV, body)...)
}

// given reads Android's backup into one of arm32on64, and returns the entries of that. The app keeps something of the areas
// in kept out of it.
func given(t *testing.T, answer []byte, obb bool, kept ...string) (entries []string, n int, left []string, err error) {
	t.Helper()
	w, err := Create(filepath.Join(t.TempDir(), "a.backup.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Discard()
	n, left, err = w.FromAndroid(bytes.NewReader(answer), "com.example.game", obb, func(area string) bool { return !slices.Contains(kept, area) }, func(int64) {})
	if err != nil {
		return nil, n, left, err
	}
	if err := w.Finish(core.Saved{Package: "com.example.game"}); err != nil {
		t.Fatal(err)
	}
	b, err := Open(w.path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, f := range b.zip.File {
		if f.Name != MetaName {
			entries = append(entries, f.Name)
		}
	}
	return entries, n, left, nil
}

// game is a backup as Android 11 makes it, with more than one app's data in it and more than a restore takes.
var game = []tarFile{
	{"apps/com.example.game/_manifest", "1\ncom.example.game\n", 0o600, 0},
	{"apps/com.example.game/f/save", "level 3", 0o600, 0},
	{"apps/com.example.game/f/tool", "#!", 0o700, 0},
	{"apps/com.example.game/f/cache/kept", "kept", 0o600, 0},
	{"apps/com.example.game/f/link", "", 0o600, tar.TypeSymlink},
	{"apps/com.example.game/db/scores.db", "scores", 0o600, 0},
	{"apps/com.example.game/sp/prefs.xml", "<map/>", 0o600, 0},
	{"apps/com.example.game/r/app_textures/", "", 0o700, tar.TypeDir},
	{"apps/com.example.game/ef/downloaded", "file", 0o600, 0},
	{"apps/com.example.game/obb/main.1.com.example.game.obb", "expansion", 0o600, 0},
	{"apps/com.example.game/c/cached", "x", 0o600, 0},
	{"apps/com.example.game/d_f/early", "x", 0o600, 0},
	{"apps/com.example.gametwo/f/save", "another app's", 0o600, 0},
}

// TestAndroidsBackup holds what is taken of Android's backup, sealed and not: the app's data by its areas, each of them
// named so that a restore empties it, and no other app's.
func TestAndroidsBackup(t *testing.T) {
	want := []string{"data/f/save", "data/f/tool", "data/f/cache/kept", "data/db/scores.db", "data/sp/prefs.xml", "data/r/app_textures/",
		"data/ef/downloaded", "data/f/", "data/db/", "data/sp/", "data/r/", "data/ef/"}
	withOBB := slices.Insert(slices.Clone(want), 7, "obb/main.1.com.example.game.obb")
	body := plainTar(t, game)
	for name, answer := range map[string][]byte{"open": open(body), "sealed": sealed(t, Password, body)} {
		got, n, left, err := given(t, answer, false)
		if err != nil || !slices.Equal(got, want) || n != 12 || !slices.Equal(left, []string{"d_f"}) {
			t.Errorf("%s: %d entries, left %q, %v:\n%q, want\n%q", name, n, left, err, got, want)
		}
		if got, _, _, err := given(t, answer, true); err != nil || !slices.Equal(got, withOBB) {
			t.Errorf("%s, with expansion files: %v:\n%q, want\n%q", name, err, got, withOBB)
		}
	}
}

// TestNoWordOfWhatWasKeptOut holds that an area the app kept something of out of the backup is not called empty, as a
// restore would empty it on the other phone then. One with files in the backup has them.
func TestNoWordOfWhatWasKeptOut(t *testing.T) {
	answer := open(plainTar(t, []tarFile{game[0], game[1]}))
	got, _, _, err := given(t, answer, false, "f", "sp", "r")
	if want := []string{"data/f/save", "data/db/", "data/ef/"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%q, %v, want %q", got, err, want)
	}
}

// TestNoBackupFromAndroid holds the answers that have nothing for the person: none at all, one without the app, another
// password, one that was cut off, and a kind that is not known.
func TestNoBackupFromAndroid(t *testing.T) {
	body := plainTar(t, game)
	for name, c := range map[string]struct {
		answer []byte
		want   error
	}{
		"nothing":          {nil, ErrNoBackup},
		"half a head":      {[]byte("ANDROID BACKUP\n5\n"), ErrNoBackup},
		"an error":         {[]byte("adb: unable to connect for backup\n\n\n\n"), ErrNoBackup},
		"another password": {sealed(t, "77", body), ErrSealed},
		"cut off":          {open(body[:len(body)-20]), errCut},
		"cut early":        {open(body[:30]), errCut},
		"sealed, cut off":  {sealed(t, Password, body)[:len(sealed(t, Password, body))-16], errCut},
		"no whole block":   {append(sealed(t, Password, body), 1), errCut},
	} {
		if _, _, _, err := given(t, c.answer, false); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, n, _, err := given(t, open(plainTar(t, game[12:])), false); n != 0 || err != nil {
		t.Errorf("without the app: %d entries, %v", n, err)
	}
	if _, _, _, err := given(t, []byte("ANDROID BACKUP\n9\n1\nAES-512\n"), false); err == nil || !strings.Contains(err.Error(), `"AES-512"`) {
		t.Errorf("another seal: %v", err)
	}
	if _, _, _, err := given(t, open(plainTar(t, []tarFile{{name: "apps/com.example.game/f/../../../x", data: "x", mode: 0o600}})), false); err == nil {
		t.Error("a name that leads out went in")
	}
}

// TestSealedLengths holds the opening of a seal for lengths around its own buffer, where the last block has to wait for
// whether more follows.
func TestSealedLengths(t *testing.T) {
	room := (1 << 15) - aes.BlockSize
	for _, n := range []int{0, 1, 15, 16, 17, room - 17, room - 16, room - 1, room, room + 1, 2*room - 16, 2 * room, 3*room + 5} {
		data := make([]byte, n)
		rand.Read(data)
		answer := sealed(t, Password, data)
		lines := bytes.SplitN(answer, []byte("\n"), 5+sealedHead)
		var head [sealedHead]string
		for i := range head {
			head[i] = string(lines[4+i])
		}
		r, err := unseal(bytes.NewReader(lines[4+sealedHead]), head, Password)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, data) {
			t.Errorf("%d bytes came as %d, %v", n, len(got), err)
		}
	}
}

// TestFromAndroidByRules reads a backup by an app's rules: Android gives a file that a rule names from the top of the app's
// folder from there, and one that two rules name twice.
func TestFromAndroidByRules(t *testing.T) {
	const top = "apps/com.example.game/"
	entries, _, left, err := given(t, open(plainTar(t, []tarFile{
		{name: top + "_manifest", data: "1"},
		{name: top + "r/files/saves", kind: tar.TypeDir},
		{name: top + "r/files/saves/one", data: "1"},
		{name: top + "r/databases/d.db", data: "2"},
		{name: top + "r/shared_prefs/p.xml", data: "3"},
		{name: top + "r/no_backup/x", data: "4"},
		{name: top + "r/app_x/x", data: "5"},
		{name: top + "f/saves/one", data: "1"},
		{name: top + "f/saves/one", data: "1"},
	})), false, "f", "db", "sp", "r", "ef")
	if err != nil || len(left) > 0 {
		t.Fatal(err, left)
	}
	if want := []string{"data/f/saves/", "data/f/saves/one", "data/db/d.db", "data/sp/p.xml", "data/r/app_x/x"}; !slices.Equal(entries, want) {
		t.Errorf("%q, want %q", entries, want)
	}
}
