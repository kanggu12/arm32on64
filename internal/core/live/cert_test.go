package live

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
	"github.com/kanggu12/arm32on64/internal/sign"
)

// signedAPK writes a small APK signed with k.
func signedAPK(t *testing.T, path string, k *sign.Key) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	src := filepath.Join(t.TempDir(), "in.zip")
	in, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(in)
	w, _ := zw.Create("AndroidManifest.xml")
	w.Write([]byte("manifest"))
	zw.Close()
	in.Close()
	r, err := zip.OpenReader(src)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	sw := sign.NewWriter(context.Background(), f, k, 24)
	if err := sw.Copy(r.File[0], "AndroidManifest.xml"); err != nil {
		t.Fatal(err)
	}
	if err := sw.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestSignedAsTheAppOnTheDevice signs an app for a device with the key's own certificate when the app there was packed
// with it, by an arm32on64 before 0.4.1, and with the app's own otherwise: when it is not there, is signed with the app's
// own already, or with anything else. An Android that does not say is asked for the APK, of which a few blocks are read.
func TestSignedAsTheAppOnTheDevice(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "signing-key.pem")
	k, _, err := sign.LoadOrCreate(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	own, err := k.ForPackage("org.example.app")
	if err != nil {
		t.Fatal(err)
	}
	ownAPK, sharedAPK := filepath.Join(dir, "own.apk"), filepath.Join(dir, "shared.apk")
	signedAPK(t, ownAPK, own)
	signedAPK(t, sharedAPK, k)
	d := core.Device{Serial: "emulator-5554", SDK: 30}
	installed := adbtest.Rule{Match: `pm list packages .*org\.example\.app$`, Out: "package:org.example.app\n"}
	user := adbtest.Rule{Match: `shell am get-current-user$`, Out: "0\n"}
	dumpsys := func(line string) adbtest.Rule {
		return adbtest.Rule{Match: `shell dumpsys package org\.example\.app$`, Out: appOut + line}
	}
	base := []adbtest.Rule{
		{Match: `shell pm path org\.example\.app$`, Out: "package:/data/app/x/base.apk\n"},
		{Match: `shell ls -l '/data/app/x/base\.apk'$`, Out: "-rw-r--r-- 1 system system SIZE 2026-12-01 10:00 /data/app/x/base.apk\n"},
	}
	for _, c := range []struct {
		name  string
		rules []adbtest.Rule
		apk   string
		want  pack.Cert
	}{
		{"not there", []adbtest.Rule{user, {Match: `pm list packages`, Out: ""}, {Match: `shell dumpsys package org\.example\.app$`, Out: "Packages:\n"}}, "", pack.CertOwn},
		{"another user's, packed before 0.4.1", []adbtest.Rule{user, {Match: `pm list packages`, Out: ""}, dumpsys("    signatures=PackageSignatures{1 [" + adb.SignatureHash(k.Cert.Raw) + "]}\n")}, "", pack.CertShared},
		{"packed before 0.4.1", []adbtest.Rule{installed, user, dumpsys("    signatures=PackageSignatures{1 version:3, signatures:[" + adb.SignatureHash(k.Cert.Raw) + "], past signatures:[]}\n")}, "", pack.CertShared},
		{"its own", []adbtest.Rule{installed, user, dumpsys("    signatures=PackageSignatures{1 version:3, signatures:[" + adb.SignatureHash(own.Cert.Raw) + "], past signatures:[]}\n")}, "", pack.CertOwn},
		{"another publisher's", []adbtest.Rule{installed, user, dumpsys("    signatures=PackageSignatures{1 [12345678]}\n")}, "", pack.CertOwn},
		{"Android says nothing, packed before", []adbtest.Rule{installed, user, dumpsys("")}, sharedAPK, pack.CertShared},
		{"Android says nothing, its own", []adbtest.Rule{installed, user, dumpsys("")}, ownAPK, pack.CertOwn},
	} {
		rules := c.rules
		if c.apk != "" {
			st, err := os.Stat(c.apk)
			if err != nil {
				t.Fatal(err)
			}
			rules = append(rules, base[0], adbtest.Rule{Match: base[1].Match, Out: strings.Replace(base[1].Out, "SIZE", itoa(st.Size()), 1)},
				adbtest.Rule{Match: `exec-out dd if='/data/app/x/base\.apk'`, File: c.apk})
		}
		f := adbtest.New(t, append(adbtest.DeviceRules(), rules...)...)
		s := New(Options{KeyPath: keyFile})
		cl, err := s.client(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.signingFor(context.Background(), cl, d, "org.example.app")
		if err != nil || got.cert != c.want {
			t.Errorf("%s: %+v, %v\n%q", c.name, got, err, f.Calls())
		}
		if got.cert == pack.CertShared && got.why != "the app on emulator-5554 has it" {
			t.Errorf("%s: why %q", c.name, got.why)
		}
	}
}

// itoa is a number in decimal.
func itoa(n int64) string { return strconv.FormatInt(n, 10) }
