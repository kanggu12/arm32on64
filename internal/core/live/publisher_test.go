package live

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
	"github.com/kanggu12/arm32on64/internal/runtime/runtimetest"
	"github.com/kanggu12/arm32on64/internal/sign"
	"github.com/kanggu12/arm32on64/internal/zipx"
	"io"
)

// certDigest is the SHA-256 of a certificate of the signature tests, in hex.
func certDigest(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("../../apksig/testdata/" + name + ".der")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// withoutSignature writes a copy of a signed APK of the signature tests with its JAR signature taken out, and one with a
// file changed after it was signed.
func withoutSignature(t *testing.T, dir string) (unsigned, changed string) {
	t.Helper()
	data, err := os.ReadFile("../../apksig/testdata/v1-sha1-rsa.apk")
	if err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []struct {
		name string
		keep func(f *zip.File) bool
	}{{"unsigned.apk", func(f *zip.File) bool { return !strings.HasPrefix(f.Name, "META-INF/") }}, {"changed.apk", nil}} {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for _, f := range r.File {
			if out.keep != nil && !out.keep(f) {
				continue
			}
			if out.keep == nil && f.Name == "resources.arsc" {
				e, _ := w.Create(f.Name)
				e.Write([]byte("changed"))
				continue
			}
			w.Copy(f)
		}
		w.Close()
		if err := os.WriteFile(filepath.Join(dir, out.name), b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "unsigned.apk"), filepath.Join(dir, "changed.apk")
}

// TestAnotherPublishersAppIsRefused refuses an app file that would go over a packed app made from another publisher's
// app, before anything is done on the device, unless told otherwise: one signed by another key, one not signed, one
// changed after it was signed. The same publisher's app, a key rotated from its, and an app packed before records were
// kept go on to packing.
func TestAnotherPublishersAppIsRefused(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	opts := Options{Version: "0.4.1", RuntimeDir: rt, KeyPath: filepath.Join(dir, "signing-key.pem")}
	unsigned, changed := withoutSignature(t, dir)
	signedBy := func(name string) string { return "../../apksig/testdata/" + name }
	settings := func(signer string) string {
		return "# Settings of the arm32on64 runtime for this app, read when it starts.\n# app: Sample\n# packer: 0.4.1\n" + signer
	}
	rsa, old := certDigest(t, "rsa"), certDigest(t, "old")
	for _, c := range []struct {
		name, file, kept string
		other            bool
		says             string // what the refusal says the file is; "" for none
	}{
		{"the same publisher", signedBy("v1-sha1-rsa.apk"), "# signer: " + rsa + "\n", false, ""},
		{"another publisher", signedBy("v23-ec.apk"), "# signer: " + rsa + "\n", false, "v23-ec.apk is signed by certificate " + certDigest(t, "ec")[:16]},
		{"not signed", unsigned, "# signer: " + rsa + "\n", false, "unsigned.apk is not signed"},
		{"changed", changed, "# signer: " + rsa + "\n", false, "changed.apk has a signature that does not hold (resources.arsc was changed after it was signed)"},
		{"told to", unsigned, "# signer: " + rsa + "\n", true, ""},
		{"packed before 0.4.1", unsigned, "", false, ""},
		{"a rotated key", signedBy("rotated-v3.apk"), "# signer: " + old + "\n", false, ""},
		{"none before, none now", unsigned, "# signer: none\n", false, ""},
		{"none before, signed now", signedBy("v1-sha1-rsa.apk"), "# signer: none\n", false, "v1-sha1-rsa.apk is signed by certificate " + rsa[:16]},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := adbtest.New(t, append(adbtest.DeviceRules(),
				adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.sample\n"},
				adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: sampleOnDevice},
				adbtest.Rule{Match: `shell cat '/data/app/~~a==/org\.example\.sample-b=='/lib/\*/libarm32on64-settings\.so$`, Out: settings(c.kept)})...)
			_, err := New(opts).Install(context.Background(), "emulator-5554",
				core.PackOptions{Input: c.file, HostABI: "arm64-v8a", OtherPublisher: c.other}, nil)
			var pe *core.PublisherError
			if c.says == "" {
				// On to packing, which an app without native code goes no further than.
				if errors.As(err, &pe) || err == nil || !strings.Contains(err.Error(), "no native code") {
					t.Fatalf("%v", err)
				}
				return
			}
			if !errors.As(err, &pe) {
				t.Fatalf("%v", err)
			}
			want := "org.example.sample on emulator-5554 was packed from an app signed by certificate " + rsa[:16]
			if strings.Contains(c.kept, "none") {
				want = "org.example.sample on emulator-5554 was packed from an app that is not signed"
			}
			if !strings.HasPrefix(err.Error(), want+", and "+c.says+": someone else's app would get its data, and --other-publisher lets it") {
				t.Errorf("%v", err)
			}
			if f.Called(`install`) {
				t.Error("installed")
			}
		})
	}
}

// TestKeptDataIsNotLetThrough refuses an app file over an app packed since 0.4.1 whose word of whose app it was packed
// from cannot be read: its APK gone, as after an uninstall that kept its data, or its folder closed. Android gives the kept
// data to whatever is installed with the same certificate, which a pack gives any file. An app packed before 0.4.1 has
// the key's own certificate, and kept nothing to read anyway.
func TestKeptDataIsNotLetThrough(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	keyFile := filepath.Join(dir, "signing-key.pem")
	k, _, err := sign.LoadOrCreate(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	own, err := k.ForPackage("org.example.sample")
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Version: "0.4.1", RuntimeDir: rt, KeyPath: keyFile}
	unsigned, _ := withoutSignature(t, dir)
	dumpsys := func(cert []byte, installed string) string {
		return "Packages:\n  Package [org.example.sample] (1):\n    codePath=/data/app/~~a==/org.example.sample-b==\n" +
			"    versionCode=7 minSdk=24 targetSdk=24\n    signatures=PackageSignatures{1 version:3, signatures:[" + adb.SignatureHash(cert) +
			"], past signatures:[]}\n    User 0: ceDataInode=1 installed=" + installed + " hidden=false\n"
	}
	for _, c := range []struct {
		name, dumpsys string
		listed, other bool
		there         string // what the refusal says of the app there; "" for none
	}{
		{"uninstalled, its data kept", dumpsys(own.Cert.Raw, "true"), false, false,
			"was uninstalled with its data kept, and nothing there says any more whose app it was packed from"},
		{"its folder closed", dumpsys(own.Cert.Raw, "true"), true, false,
			"was packed by arm32on64 0.4.1 or later, and what it kept of whose app it was packed from cannot be read there"},
		{"told to", dumpsys(own.Cert.Raw, "true"), false, true, ""},
		{"packed before 0.4.1", dumpsys(k.Cert.Raw, "true"), false, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			listed := ""
			if c.listed {
				listed = "package:org.example.sample\n"
			}
			f := adbtest.New(t, append(adbtest.DeviceRules(),
				adbtest.Rule{Match: `pm list packages`, Out: listed},
				adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: c.dumpsys},
				adbtest.Rule{Match: `shell cat `, Err: "cat: /data/app/~~a==/org.example.sample-b==/lib/*/libarm32on64-settings.so: No such file or directory", Code: 1},
				adbtest.Rule{Match: `shell pm path`, Code: 1})...)
			_, err := New(opts).Install(context.Background(), "emulator-5554",
				core.PackOptions{Input: unsigned, HostABI: "arm64-v8a", OtherPublisher: c.other}, nil)
			var pe *core.PublisherError
			if c.there == "" {
				if errors.As(err, &pe) || err == nil || !strings.Contains(err.Error(), "no native code") {
					t.Fatalf("%v", err)
				}
				return
			}
			want := "org.example.sample on emulator-5554 " + c.there + ", and unsigned.apk is not signed: it may be another " +
				"publisher's app, which would get its data, and --other-publisher lets it"
			if !errors.As(err, &pe) || err.Error() != want {
				t.Errorf("got  %v\nwant %s", err, want)
			}
			if f.Called(`install`) {
				t.Error("installed")
			}
		})
	}
}

// relabel writes a copy of a packed file with its settings file changed by edit, signed by k: what a packing that kept
// other words would have made.
func relabel(t *testing.T, packed, out string, k *sign.Key, edit func(string) string) string {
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
		if filepath.Base(e.Name) != pack.SettingsLib {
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
		if err := w.Add(e.Name, []byte(edit(string(data))), zipx.Deflate); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestYourRefreshedAppGoesBack restores the person's own app, packed by 0.4.0 and refreshed since, over the same app
// installed from its own file, which keeps whose app it is: the refreshed one says it came from the person's phone. One
// of their 0.4.0 packs, which says nothing, is refused in words that say it may be another publisher's.
func TestYourRefreshedAppGoesBack(t *testing.T) {
	dir := t.TempDir()
	rt := filepath.Join(dir, "runtime")
	runtimetest.Write(t, rt)
	keyFile := filepath.Join(dir, "signing-key.pem")
	k, _, err := sign.LoadOrCreate(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "sample.apk")
	sampleAPK(t, app)
	s := New(Options{Version: "0.4.1", RuntimeDir: rt, KeyPath: keyFile})
	res, err := s.Pack(context.Background(), core.PackOptions{Input: app, Output: filepath.Join(dir, "packed.apk"), HostABI: "arm64-v8a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// As 0.4.0 packed it, with the key's own certificate and no word of whose app it was; and as refresh packs that again.
	strip := func(text string) string {
		var kept []string
		for _, line := range strings.SplitAfter(text, "\n") {
			if !strings.HasPrefix(line, "# signer:") && !strings.HasPrefix(line, "# lineage:") {
				kept = append(kept, line)
			}
		}
		return strings.Join(kept, "")
	}
	old := relabel(t, res.Output, filepath.Join(dir, "old.apk"), k, func(s string) string {
		return strings.Replace(strip(s), "# packer: 0.4.1", "# packer: 0.4.0", 1)
	})
	refreshed := relabel(t, res.Output, filepath.Join(dir, "refreshed.apk"), k, func(s string) string { return strip(s) + "# from: phone\n" })
	rsa := certDigest(t, "rsa")
	for _, c := range []struct {
		name, file, says string
	}{
		{"refreshed", refreshed, ""},
		{"packed by 0.4.0", old, "old.apk was packed with your key by arm32on64 0.4.0 or earlier, which kept no word of whose app it was packed from: " +
			"it may be another publisher's app"},
	} {
		t.Run(c.name, func(t *testing.T) {
			adbtest.New(t, append(adbtest.DeviceRules(),
				adbtest.Rule{Match: `pm list packages`, Out: "package:org.example.sample\n"},
				adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: sampleOnDevice},
				adbtest.Rule{Match: `shell cat `, Out: "# packer: 0.4.1\n# signer: " + rsa + "\n"},
				adbtest.Rule{Match: `^-s emulator-5554 install`, Out: "Success\n"},
				adbtest.Rule{Match: `shell pm grant`})...)
			_, err := s.Install(context.Background(), "emulator-5554", core.PackOptions{Input: c.file, HostABI: "arm64-v8a"}, nil)
			var pe *core.PublisherError
			if c.says == "" {
				if errors.As(err, &pe) {
					t.Fatalf("%v", err)
				}
				return
			}
			if !errors.As(err, &pe) || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), "someone else's") {
				t.Errorf("%v", err)
			}
		})
	}
}
