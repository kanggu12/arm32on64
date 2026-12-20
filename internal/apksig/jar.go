package apksig

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto"
	"crypto/dsa"
	"crypto/ecdsa"
	_ "crypto/md5" // MD5 digests, which the oldest JAR signatures have
	"crypto/rsa"
	_ "crypto/sha1" // SHA-1, which most JAR signatures of old apps have
	_ "crypto/sha256"
	_ "crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"io"
	"math/big"
	"path"
	"sort"
	"strings"

	"github.com/kanggu12/arm32on64/internal/stopio"
)

// The most of a JAR signature's own files that is read: an app's manifest lists every one of its files, a few MB for
// tens of thousands of them; its signature files are a few KB.
const mostManifest, mostSignature = 64 << 20, 1 << 20

// verifyJAR checks the JAR signature (v1) as Android does for an APK without the newer schemes: each signature block
// signs its signature file, which signs the manifest, which has the digest of every file of the APK.
func verifyJAR(ctx context.Context, r io.ReaderAt, size int64) (Signer, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return Signer{}, broken("%v", err)
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		// Android refuses an APK with an entry twice.
		if files[f.Name] != nil {
			return Signer{}, broken("it has %s twice", f.Name)
		}
		files[f.Name] = f
	}
	// The signature blocks, by the name of their signature file.
	var blocks []string
	for name := range files {
		base, ok := strings.CutPrefix(name, "META-INF/")
		ext := strings.ToUpper(path.Ext(base))
		if ok && !strings.Contains(base, "/") && (ext == ".RSA" || ext == ".DSA" || ext == ".EC") {
			blocks = append(blocks, name)
		}
	}
	sort.Strings(blocks)
	manifestFile := files["META-INF/MANIFEST.MF"]
	if len(blocks) == 0 {
		return Signer{}, ErrUnsigned
	}
	if manifestFile == nil {
		return Signer{}, broken("it has no META-INF/MANIFEST.MF")
	}
	manifest, err := readAll(manifestFile, mostManifest)
	if err != nil {
		return Signer{}, err
	}
	m, err := parseManifest(manifest)
	if err != nil {
		return Signer{}, err
	}
	var out Signer
	// Which entries each signer signs: all of them, or those its signature file lists.
	var covers []map[string]bool
	for _, name := range blocks {
		sfName := strings.TrimSuffix(name, path.Ext(name)) + ".SF"
		sfFile := files[sfName]
		if sfFile == nil {
			return Signer{}, broken("%s has no %s", name, sfName)
		}
		block, err := readAll(files[name], mostSignature)
		if err != nil {
			return Signer{}, err
		}
		sf, err := readAll(sfFile, mostManifest)
		if err != nil {
			return Signer{}, err
		}
		cert, err := verifyPKCS7(block, sf)
		if err != nil {
			return Signer{}, err
		}
		s, err := parseManifest(sf)
		if err != nil {
			return Signer{}, err
		}
		// A signature file that says the APK had a newer signature too, where it has none, was taken apart.
		for _, v := range strings.Split(s.main["X-Android-APK-Signed"], ",") {
			if v := strings.TrimSpace(v); v == "2" || v == "3" {
				return Signer{}, broken("its v%s signature was removed", v)
			}
		}
		covered, err := signedEntries(s, m, manifest)
		if err != nil {
			return Signer{}, err
		}
		out.Certs = append(out.Certs, cert)
		covers = append(covers, covered)
	}
	// Every file of the APK but those of the signature, signed by every signer, with the digest the manifest has.
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") || strings.HasPrefix(f.Name, "META-INF/") {
			continue
		}
		attrs, ok := m.entries[f.Name]
		if !ok {
			return Signer{}, broken("%s is not in its manifest", f.Name)
		}
		for _, c := range covers {
			if !c[f.Name] {
				return Signer{}, broken("%s is not signed by every signer", f.Name)
			}
		}
		if err := checkEntry(ctx, f, attrs); err != nil {
			return Signer{}, err
		}
	}
	return out, nil
}

// readAll reads an entry whole, up to a limit.
func readAll(f *zip.File, most int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(most) {
		return nil, broken("%s is larger than a signature's files are", f.Name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, most+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > most {
		return nil, broken("%s is larger than a signature's files are", f.Name)
	}
	return data, nil
}

// checkEntry compares an entry's digest with the manifest's, in the strongest algorithm the manifest has for it.
func checkEntry(ctx context.Context, f *zip.File, attrs map[string]string) error {
	for _, h := range hashes {
		want, ok := attrs[h.name+"-Digest"]
		if !ok {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		w := newHashFor(h.hash)
		_, err = io.Copy(w, stopio.Reader(ctx, rc))
		rc.Close()
		if err != nil {
			return err
		}
		if !digestIs(want, w.Sum(nil)) {
			return broken("%s was changed after it was signed", f.Name)
		}
		return nil
	}
	return broken("%s has no digest in its manifest", f.Name)
}

// digestIs reports whether a digest in base64 is the one given.
func digestIs(b64 string, sum []byte) bool {
	want, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	return err == nil && bytes.Equal(want, sum)
}

// manifest is a JAR manifest or signature file: its main attributes and its sections by entry name, with the bytes of
// each as they are in the file.
type manifest struct {
	main     map[string]string
	mainEnd  int
	entries  map[string]map[string]string
	sections map[string][2]int
}

// parseManifest reads a manifest as Android does: sections that end with an empty line, lines that go on in the next one
// when it starts with a space.
func parseManifest(data []byte) (*manifest, error) {
	m := &manifest{main: map[string]string{}, entries: map[string]map[string]string{}, sections: map[string][2]int{}}
	pos := 0
	// readSection reads the attributes up to an empty line or the end, and returns false when there were none.
	readSection := func() (map[string]string, bool, error) {
		attrs := map[string]string{}
		var name, value string
		any := false
		flush := func() {
			if name != "" {
				attrs[name] = value
			}
			name, value = "", ""
		}
		for pos < len(data) {
			end := bytes.IndexAny(data[pos:], "\r\n")
			var line []byte
			next := len(data)
			if end < 0 {
				line = data[pos:]
			} else {
				line = data[pos : pos+end]
				next = pos + end + 1
				if data[pos+end] == '\r' && next < len(data) && data[next] == '\n' {
					next++
				}
			}
			pos = next
			if len(line) == 0 {
				break
			}
			any = true
			if line[0] == ' ' {
				if name == "" {
					return nil, false, broken("a line of its manifest goes on from nothing")
				}
				value += string(line[1:])
				continue
			}
			flush()
			k, v, ok := strings.Cut(string(line), ": ")
			if !ok {
				return nil, false, broken("a line of its manifest is not an attribute")
			}
			name, value = k, v
		}
		flush()
		return attrs, any, nil
	}
	main, _, err := readSection()
	if err != nil {
		return nil, err
	}
	m.main, m.mainEnd = main, pos
	for pos < len(data) {
		start := pos
		attrs, any, err := readSection()
		if err != nil {
			return nil, err
		}
		if !any {
			continue
		}
		name, ok := attrs["Name"]
		if !ok {
			return nil, broken("a section of its manifest has no name")
		}
		if _, twice := m.entries[name]; twice {
			return nil, broken("its manifest has %s twice", name)
		}
		m.entries[name] = attrs
		m.sections[name] = [2]int{start, pos}
	}
	return m, nil
}

// signedEntries checks a signature file against the manifest and returns the entries it signs: all of them when its
// digest of the whole manifest holds, else those whose sections' digests it has and that hold.
func signedEntries(sf, m *manifest, manifestBytes []byte) (map[string]bool, error) {
	out := map[string]bool{}
	// The digest of the manifest's main section, where the signature file has one.
	if ok, found := digestOf(sf.main, "-Digest-Manifest-Main-Attributes", manifestBytes[:m.mainEnd]); found && !ok {
		return nil, broken("its manifest was changed after it was signed")
	}
	if ok, found := digestOf(sf.main, "-Digest-Manifest", manifestBytes); found && ok {
		for name := range m.entries {
			out[name] = true
		}
		return out, nil
	}
	for name, attrs := range sf.entries {
		section, ok := m.sections[name]
		if !ok {
			// What Android does: the rest is not looked at, and signs nothing.
			return out, nil
		}
		if ok, found := digestOf(attrs, "-Digest", manifestBytes[section[0]:section[1]]); !found || !ok {
			return nil, broken("%s was changed in its manifest after it was signed", name)
		}
		out[name] = true
	}
	return out, nil
}

// digestOf compares data with the attribute of the strongest algorithm that attrs has with that suffix. found is false
// when it has none.
func digestOf(attrs map[string]string, suffix string, data []byte) (ok, found bool) {
	for _, h := range hashes {
		if want, there := attrs[h.name+suffix]; there {
			return digestIs(want, hashOf(h.hash, data)), true
		}
	}
	return false, false
}

// The object identifiers of PKCS #7 and of the algorithms of JAR signatures.
var (
	oidSignedData    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidMessageDigest = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}
	digestOIDs       = map[string]crypto.Hash{
		"1.3.14.3.2.26":          crypto.SHA1,
		"2.16.840.1.101.3.4.2.4": crypto.SHA224,
		"2.16.840.1.101.3.4.2.1": crypto.SHA256,
		"2.16.840.1.101.3.4.2.2": crypto.SHA384,
		"2.16.840.1.101.3.4.2.3": crypto.SHA512,
		"1.2.840.113549.2.5":     crypto.MD5,
		"1.2.840.113549.1.1.5":   crypto.SHA1, // sha1WithRSAEncryption, which some tools name as the digest
		"1.2.840.113549.1.1.11":  crypto.SHA256,
		"1.2.840.10040.4.3":      crypto.SHA1, // dsa-with-sha1
		"2.16.840.1.101.3.4.3.2": crypto.SHA256,
		"1.2.840.10045.4.1":      crypto.SHA1, // ecdsa-with-SHA1
		"1.2.840.10045.4.3.2":    crypto.SHA256,
		"1.2.840.113549.1.1.4":   crypto.MD5,
		"2.16.840.1.101.3.4.3.1": crypto.SHA224,
		"1.2.840.10045.4.3.1":    crypto.SHA224,
		"1.2.840.10045.4.3.3":    crypto.SHA384,
		"1.2.840.10045.4.3.4":    crypto.SHA512,
		"1.2.840.113549.1.1.12":  crypto.SHA384,
		"1.2.840.113549.1.1.13":  crypto.SHA512,
		"1.2.840.113549.1.1.14":  crypto.SHA224,
	}
)

// The parts of PKCS #7 SignedData that a JAR signature has.
type contentInfo struct {
	ContentType asn1.ObjectIdentifier
	Content     asn1.RawValue `asn1:"explicit,optional,tag:0"`
}

type signedData struct {
	Version          int
	DigestAlgorithms asn1.RawValue
	ContentInfo      asn1.RawValue
	Certificates     asn1.RawValue `asn1:"optional,tag:0"`
	CRLs             asn1.RawValue `asn1:"optional,tag:1"`
	SignerInfos      []signerInfo  `asn1:"set"`
}

type signerInfo struct {
	Version                   int
	Issuer                    issuerAndSerial
	DigestAlgorithm           pkix.AlgorithmIdentifier
	AuthenticatedAttributes   asn1.RawValue `asn1:"optional,tag:0"`
	DigestEncryptionAlgorithm pkix.AlgorithmIdentifier
	EncryptedDigest           []byte
	UnauthenticatedAttributes asn1.RawValue `asn1:"optional,tag:1"`
}

type issuerAndSerial struct {
	Issuer asn1.RawValue
	Serial *big.Int
}

type attribute struct {
	Type   asn1.ObjectIdentifier
	Values asn1.RawValue `asn1:"set"`
}

// verifyPKCS7 checks a signature block's signature of its signature file, and returns the certificate of its signer.
func verifyPKCS7(block, content []byte) ([]byte, error) {
	var ci contentInfo
	if rest, err := asn1.Unmarshal(block, &ci); err != nil || len(rest) > 0 || !ci.ContentType.Equal(oidSignedData) {
		return nil, broken("its signature block cannot be read")
	}
	var sd signedData
	if _, err := asn1.Unmarshal(ci.Content.Bytes, &sd); err != nil {
		return nil, broken("its signature block cannot be read: %v", err)
	}
	certs, err := x509.ParseCertificates(sd.Certificates.Bytes)
	if err != nil || len(certs) == 0 {
		return nil, broken("its signature block has no certificate it can read")
	}
	// Android takes a block of one signer.
	if len(sd.SignerInfos) != 1 {
		return nil, broken("its signature block has %d signers", len(sd.SignerInfos))
	}
	si := sd.SignerInfos[0]
	var cert *x509.Certificate
	for _, c := range certs {
		if bytes.Equal(c.RawIssuer, si.Issuer.Issuer.FullBytes) && si.Issuer.Serial != nil && c.SerialNumber.Cmp(si.Issuer.Serial) == 0 {
			cert = c
			break
		}
	}
	if cert == nil {
		return nil, broken("its signature block does not have its signer's certificate")
	}
	h, ok := digestOIDs[si.DigestAlgorithm.Algorithm.String()]
	if !ok || !h.Available() {
		return nil, broken("its signature is in an algorithm Android does not read")
	}
	signed := content
	if len(si.AuthenticatedAttributes.FullBytes) > 0 {
		// The attributes are signed, as a SET, and one of them is the digest of the content.
		var attrs []attribute
		set := bytes.Clone(si.AuthenticatedAttributes.FullBytes)
		set[0] = 0x31
		if _, err := asn1.UnmarshalWithParams(set, &attrs, "set"); err != nil {
			return nil, broken("its signed attributes cannot be read")
		}
		found := false
		for _, a := range attrs {
			if !a.Type.Equal(oidMessageDigest) {
				continue
			}
			var d []byte
			if _, err := asn1.Unmarshal(a.Values.Bytes, &d); err != nil || !bytes.Equal(d, hashOf(h, content)) {
				return nil, broken("its signature file was changed after it was signed")
			}
			found = true
		}
		if !found {
			return nil, broken("its signed attributes have no digest")
		}
		signed = set
	}
	digest := hashOf(h, signed)
	sig := si.EncryptedDigest
	switch k := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		ok = rsa.VerifyPKCS1v15(k, h, digest, sig) == nil
	case *ecdsa.PublicKey:
		ok = ecdsa.VerifyASN1(k, digest, sig)
	case *dsa.PublicKey:
		ok = verifyDSA(k, digest, sig)
	default:
		ok = false
	}
	if !ok {
		return nil, broken("its signature does not match its signature file")
	}
	return cert.Raw, nil
}
