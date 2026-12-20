package live

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
	"github.com/kanggu12/arm32on64/internal/axml"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
	"github.com/kanggu12/arm32on64/internal/sign"
)

// signedAPK writes a small APK of the sample app (org.example.sample), or of manifest when it is given, signed with k.
func signedAPK(t *testing.T, path string, k *sign.Key, manifest ...[]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := os.ReadFile("../../axml/testdata/sample-manifest.bin")
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) > 0 {
		m = manifest[0]
	}
	src := filepath.Join(t.TempDir(), "in.zip")
	in, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(in)
	w, _ := zw.Create("AndroidManifest.xml")
	w.Write(m)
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
// own already, or with anything else. What dumpsys says is checked against the APK on the device, which has to be of the
// package and signed by the key in that certificate: a device can say any hash.
func TestSignedAsTheAppOnTheDevice(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "signing-key.pem")
	k, _, err := sign.LoadOrCreate(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	own, err := k.ForPackage("org.example.sample")
	if err != nil {
		t.Fatal(err)
	}
	someone, err := sign.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	apks := map[string]string{}
	for name, key := range map[string]*sign.Key{"shared": k, "own": own, "someone": someone} {
		apks[name] = filepath.Join(dir, name+".apk")
		signedAPK(t, apks[name], key)
	}
	// The key's certificate on an APK of another app: the certificate is right, the app is not.
	sample, err := os.ReadFile("../../axml/testdata/sample-manifest.bin")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := axml.Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	for i, str := range doc.Strings {
		if str == "org.example.sample" {
			doc.Strings[i] = "org.example.another"
		}
	}
	otherManifest, err := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	apks["another app's"] = filepath.Join(dir, "another.apk")
	signedAPK(t, apks["another app's"], k, otherManifest)
	d := core.Device{Serial: "emulator-5554", SDK: 30}
	user := adbtest.Rule{Match: `shell am get-current-user$`, Out: "0\n"}
	dumpsys := func(line string) adbtest.Rule {
		return adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: "Packages:\n  Package [org.example.sample] (1):\n" +
			"    codePath=/data/app/x\n    versionCode=7 minSdk=24 targetSdk=24\n" + line}
	}
	sharedLine := "    signatures=PackageSignatures{1 version:3, signatures:[" + adb.SignatureHash(k.Cert.Raw) + "], past signatures:[]}\n"
	for _, c := range []struct {
		name  string
		rule  adbtest.Rule
		apk   string
		want  pack.Cert
		reads bool
	}{
		{"not there", adbtest.Rule{Match: `shell dumpsys package org\.example\.sample$`, Out: "Packages:\n"}, "", pack.CertOwn, false},
		{"packed before 0.4.1", dumpsys(sharedLine), "shared", pack.CertShared, true},
		{"its own", dumpsys("    signatures=PackageSignatures{1 version:3, signatures:[" + adb.SignatureHash(own.Cert.Raw) + "], past signatures:[]}\n"), "", pack.CertOwn, false},
		{"another publisher's", dumpsys("    signatures=PackageSignatures{1 [12345678]}\n"), "", pack.CertOwn, false},
		{"says the key's, and is its own", dumpsys(sharedLine), "own", pack.CertOwn, true},
		{"says the key's, and is someone else's", dumpsys(sharedLine), "someone", pack.CertOwn, true},
		{"says the key's, and is another app", dumpsys(sharedLine), "another app's", pack.CertOwn, true},
		{"says nothing, packed before", dumpsys(""), "shared", pack.CertShared, true},
		{"says nothing, its own", dumpsys(""), "own", pack.CertOwn, true},
	} {
		rules := []adbtest.Rule{user, c.rule}
		if c.apk != "" {
			st, err := os.Stat(apks[c.apk])
			if err != nil {
				t.Fatal(err)
			}
			rules = append(rules, adbtest.Rule{Match: `shell pm path org\.example\.sample$`, Out: "package:/data/app/x/base.apk\n"},
				adbtest.Rule{Match: `shell ls -l '/data/app/x/base\.apk'$`,
					Out: "-rw-r--r-- 1 system system " + strconv.FormatInt(st.Size(), 10) + " 2026-12-01 10:00 /data/app/x/base.apk\n"},
				adbtest.Rule{Match: `exec-out .*'/data/app/x/base\.apk'`, File: apks[c.apk]})
		}
		f := adbtest.New(t, append(adbtest.DeviceRules(), rules...)...)
		s := New(Options{KeyPath: keyFile})
		cl, err := s.client(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		p, there, err := cl.PackageOnDevice(context.Background(), d.Serial, "org.example.sample")
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.signingWith(context.Background(), cl, d, p, there, nil)
		if err != nil || got.cert != c.want {
			t.Errorf("%s: %+v, %v\n%q", c.name, got, err, f.Calls())
		}
		if f.Called(`exec-out`) != c.reads {
			t.Errorf("%s: the APK read: %v", c.name, !c.reads)
		}
		if got.cert == pack.CertShared && got.why != "the app on emulator-5554 has it" {
			t.Errorf("%s: why %q", c.name, got.why)
		}
	}
}
