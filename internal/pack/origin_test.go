package pack

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/sign"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// publisherSigned writes the sample app signed by a publisher's key, as a store has it.
func publisherSigned(t *testing.T, dir string, k *sign.Key) string {
	t.Helper()
	src := sampleAPK(t, dir)
	r, err := zip.OpenReader(src)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out := filepath.Join(dir, "store.apk")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := sign.NewWriter(context.Background(), f, k, 9)
	for _, e := range r.File {
		if sign.SignatureFile(e.Name) {
			continue
		}
		if err := w.Copy(e, e.Name); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

// origin opens a file and says who signed the app it is or was packed from.
func origin(t *testing.T, file string, k *sign.Key) OriginInfo {
	t.Helper()
	in, err := apk.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	o, err := Origin(context.Background(), in, k)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// TestThePublisherIsKept keeps in a packed app who signed the app it was packed from, and packing it again keeps it on.
// What a packed file says counts only when this key packed it: anybody can write that file.
func TestThePublisherIsKept(t *testing.T) {
	dir := t.TempDir()
	publisher, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	input := publisherSigned(t, dir, publisher)
	sum := sha256.Sum256(publisher.Cert.Raw)
	want := hex.EncodeToString(sum[:])
	if o := origin(t, input, nil); !o.Known || o.Record.SignerLine() != want || o.Says != "is signed by certificate "+want[:16] {
		t.Fatalf("the store's app: %+v", o)
	}
	o := options(t, input)
	o.Output = filepath.Join(dir, "packed.apk")
	res, err := Pack(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if facts := factsOf(t, res.Output); facts.Signer != want || facts.Lineage != "" {
		t.Fatalf("the packed app keeps %+v", facts)
	}
	if got := origin(t, res.Output, o.Key); !got.Known || got.Record.SignerLine() != want ||
		got.Says != "was packed from an app signed by certificate "+want[:16] {
		t.Errorf("packed with this key: %+v", got)
	}
	// Another key's packing says nothing that counts.
	other, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if got := origin(t, res.Output, other); got.Known {
		t.Errorf("packed with another key: %+v", got)
	}
	// Packed again, it keeps who signed the app.
	again := options(t, res.Output)
	again.Key, again.Output = o.Key, filepath.Join(dir, "again.apk")
	if res, err = Pack(context.Background(), again); err != nil {
		t.Fatal(err)
	}
	if facts := factsOf(t, res.Output); facts.Signer != want {
		t.Errorf("packed again: %+v", facts)
	}
	// The sample app with an old signature that holds nothing: as good as none.
	if got := origin(t, sampleAPK(t, t.TempDir()), nil); !got.Known || got.Record.Signed() {
		t.Errorf("an old signature: %+v", got)
	}
}

// factsOf reads the facts of a packed file's settings file.
func factsOf(t *testing.T, file string) Facts {
	t.Helper()
	in, err := apk.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	facts, ok := packedFacts(in)
	if !ok {
		t.Fatal("no settings file")
	}
	return facts
}

// withoutRecord writes a copy of a packed file as arm32on64 0.4.0 made it: its settings file without the lines that say
// who signed the app, signed by k.
func withoutRecord(t *testing.T, packed, out string, k *sign.Key) string {
	t.Helper()
	r, err := zip.OpenReader(packed)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := sign.NewWriter(context.Background(), f, k, 24)
	for _, e := range r.File {
		if filepath.Base(e.Name) != SettingsLib {
			if err := w.Copy(e, e.Name); err != nil {
				t.Fatal(err)
			}
			continue
		}
		rc, err := e.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		rc.Close()
		var kept []string
		for _, line := range strings.SplitAfter(string(data), "\n") {
			if !strings.HasPrefix(line, "# signer:") && !strings.HasPrefix(line, "# lineage:") {
				kept = append(kept, line)
			}
		}
		if err := w.Add(e.Name, []byte(strings.Join(kept, "")), zipx.Deflate); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestYourOwnOldPackCannotSay holds that a file this key packed before records were kept says that it cannot tell whose
// app it was packed from, not that it is someone else's.
func TestYourOwnOldPackCannotSay(t *testing.T) {
	dir := t.TempDir()
	publisher, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	o := options(t, publisherSigned(t, dir, publisher))
	o.Output = filepath.Join(dir, "packed.apk")
	if _, err := Pack(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	old := withoutRecord(t, o.Output, filepath.Join(dir, "old.apk"), o.Key)
	got := origin(t, old, o.Key)
	if got.Known || got.Says != "was packed with your key by arm32on64 0.4.0 or earlier, which kept no word of whose app it was packed from" {
		t.Errorf("%+v", got)
	}
}

// TestYourRefreshedAppStaysYours holds that refresh, which packs again the app on a phone that this key packed before
// records were kept, marks it as the person's own from their phone, and that packing it again keeps the mark; a file
// packed with another key and packed again by this one gets none.
func TestYourRefreshedAppStaysYours(t *testing.T) {
	dir := t.TempDir()
	publisher, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	o := options(t, publisherSigned(t, dir, publisher))
	o.Output = filepath.Join(dir, "packed.apk")
	if _, err := Pack(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	old := withoutRecord(t, o.Output, filepath.Join(dir, "old.apk"), o.Key)
	refresh := options(t, old)
	refresh.Key, refresh.FromPhone, refresh.Output = o.Key, true, filepath.Join(dir, "refreshed.apk")
	if _, err := Pack(context.Background(), refresh); err != nil {
		t.Fatal(err)
	}
	if facts := factsOf(t, refresh.Output); facts.From != FromPhone || facts.Signer != "" {
		t.Fatalf("refreshed: %+v", facts)
	}
	got := origin(t, refresh.Output, o.Key)
	if !got.Phone || !got.Own || got.Known || got.Says != "was packed with your key from the app on your phone" {
		t.Errorf("refreshed: %+v", got)
	}
	// Packed again, as a backup's app is restored: still the person's own.
	again := options(t, refresh.Output)
	again.Key, again.Output = o.Key, filepath.Join(dir, "again.apk")
	if _, err := Pack(context.Background(), again); err != nil {
		t.Fatal(err)
	}
	if facts := factsOf(t, again.Output); facts.From != FromPhone {
		t.Errorf("packed again: %+v", facts)
	}
	// Not for another key's file, nor for a pack that is no refresh.
	if got := origin(t, refresh.Output, publisher); got.Phone || got.Own {
		t.Errorf("another key: %+v", got)
	}
	plain := options(t, old)
	plain.Key, plain.Output, plain.Version = o.Key, filepath.Join(dir, "plain.apk"), "0.4.1-dev"
	if _, err := Pack(context.Background(), plain); err != nil {
		t.Fatal(err)
	}
	if got := origin(t, plain.Output, o.Key); got.Phone || got.Says != "was packed with your key from a packed file that could not say whose app it was packed from" {
		t.Errorf("packed again without refresh: %+v", got)
	}
}
