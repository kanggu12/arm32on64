package sign

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"hash"
	"math/big"
	"strings"
	"unicode/utf8"
)

// v1Name is the base name of the signature files: META-INF/CERT.SF and CERT.RSA.
const v1Name = "CERT"

// isV1File reports whether an entry is part of a JAR signature, which signing replaces
// and which is not itself listed in the manifest.
func isV1File(name string) bool {
	if !strings.HasPrefix(name, "META-INF/") {
		return false
	}
	base := strings.TrimPrefix(name, "META-INF/")
	// Only files directly in META-INF count; META-INF/services/... are app data.
	if strings.Contains(base, "/") {
		return false
	}
	upper := strings.ToUpper(base)
	if upper == "MANIFEST.MF" || strings.HasPrefix(upper, "SIG-") {
		return true
	}
	for _, ext := range []string{".SF", ".RSA", ".DSA", ".EC"} {
		if strings.HasSuffix(upper, ext) {
			return true
		}
	}
	return false
}

// v1Digest is the digest the JAR signature uses: SHA-256 from Android 4.3 (API 18),
// SHA-1 for apps that still install on older Android, as apksigner chooses.
type v1Digest struct {
	name string           // the attribute prefix: "SHA-256" or "SHA1"
	new  func() hash.Hash // the hash
	alg  crypto.Hash      // for the RSA signature
	oid  asn1.ObjectIdentifier
}

// digestFor picks the v1 digest for an app's minimum SDK.
func digestFor(minSDK int) v1Digest {
	if minSDK >= 18 {
		return v1Digest{"SHA-256", sha256.New, crypto.SHA256, asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}}
	}
	return v1Digest{"SHA1", sha1.New, crypto.SHA1, asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}}
}

// entryDigest is one entry's name and the digest of its uncompressed data.
type entryDigest struct {
	name   string
	digest []byte
}

// writeAttr writes "Key: value" with the manifest's 72-byte lines: a longer line goes
// on in lines that start with one space. A line never breaks inside a UTF-8 character.
func writeAttr(b *bytes.Buffer, key, value string) {
	line := key + ": " + value
	first := true
	for len(line) > 0 {
		max := 72
		// A continuation line's leading space counts toward its 72 bytes.
		if !first {
			max = 71
			b.WriteByte(' ')
		}
		n := len(line)
		if n > max {
			n = max
			// Back off to the start of a character.
			for n > 0 && !utf8.RuneStart(line[n]) {
				n--
			}
		}
		b.WriteString(line[:n])
		b.WriteString("\r\n")
		line = line[n:]
		first = false
	}
}

// v1Files returns MANIFEST.MF, CERT.SF and CERT.RSA for the entries given, in that
// order. sf says the APK also has v2 and v3 signatures, so that a verifier that sees
// only the v1 one knows something was stripped.
func v1Files(entries []entryDigest, d v1Digest, k *Key) (mf, sf, sig []byte, err error) {
	var m bytes.Buffer
	writeAttr(&m, "Manifest-Version", "1.0")
	writeAttr(&m, "Created-By", "1.0 (Android)")
	m.WriteString("\r\n")
	main := m.Len()
	// Each entry's section, kept for its own digest in CERT.SF.
	sections := make([][]byte, len(entries))
	for i, e := range entries {
		start := m.Len()
		writeAttr(&m, "Name", e.name)
		writeAttr(&m, d.name+"-Digest", base64.StdEncoding.EncodeToString(e.digest))
		m.WriteString("\r\n")
		sections[i] = m.Bytes()[start:m.Len()]
	}
	mf = m.Bytes()

	var s bytes.Buffer
	writeAttr(&s, "Signature-Version", "1.0")
	writeAttr(&s, "Created-By", "1.0 (Android)")
	h := d.new()
	h.Write(mf)
	writeAttr(&s, d.name+"-Digest-Manifest", base64.StdEncoding.EncodeToString(h.Sum(nil)))
	h = d.new()
	h.Write(mf[:main])
	writeAttr(&s, d.name+"-Digest-Manifest-Main-Attributes", base64.StdEncoding.EncodeToString(h.Sum(nil)))
	// Android 7 and later refuse an APK whose v2 or v3 signature was stripped when this says it had one.
	writeAttr(&s, "X-Android-APK-Signed", "2, 3")
	s.WriteString("\r\n")
	for i, e := range entries {
		h := d.new()
		h.Write(sections[i])
		writeAttr(&s, "Name", e.name)
		writeAttr(&s, d.name+"-Digest", base64.StdEncoding.EncodeToString(h.Sum(nil)))
		s.WriteString("\r\n")
	}
	sf = s.Bytes()
	sig, err = pkcs7(sf, d, k)
	return mf, sf, sig, err
}

// The ASN.1 shapes of a PKCS #7 SignedData with one signer and no signed attributes,
// as JAR signatures are.
type algorithmIdentifier struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type issuerAndSerial struct {
	Issuer asn1.RawValue
	Serial *big.Int
}

type signerInfo struct {
	Version                   int
	IssuerAndSerialNumber     issuerAndSerial
	DigestAlgorithm           algorithmIdentifier
	DigestEncryptionAlgorithm algorithmIdentifier
	EncryptedDigest           []byte
}

type contentInfoData struct {
	ContentType asn1.ObjectIdentifier
}

type signedData struct {
	Version          int
	DigestAlgorithms []algorithmIdentifier `asn1:"set"`
	ContentInfo      contentInfoData
	Certificates     asn1.RawValue `asn1:"tag:0,optional"`
	SignerInfos      []signerInfo  `asn1:"set"`
}

type contentInfo struct {
	ContentType asn1.ObjectIdentifier
	Content     asn1.RawValue // [0] EXPLICIT, written as a raw tagged value
}

// The object identifiers PKCS #7 needs here.
var (
	oidData          = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidSignedData    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidRSAEncryption = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	asn1Null         = asn1.RawValue{Tag: asn1.TagNull}
)

// pkcs7 signs content and returns the detached PKCS #7 SignedData: CERT.RSA.
func pkcs7(content []byte, d v1Digest, k *Key) ([]byte, error) {
	h := d.alg.New()
	h.Write(content)
	signature, err := rsa.SignPKCS1v15(rand.Reader, k.Private, d.alg, h.Sum(nil))
	if err != nil {
		return nil, err
	}
	digestAlg := algorithmIdentifier{Algorithm: d.oid, Parameters: asn1Null}
	sd := signedData{
		Version:          1,
		DigestAlgorithms: []algorithmIdentifier{digestAlg},
		ContentInfo:      contentInfoData{ContentType: oidData},
		// [0] IMPLICIT SET OF Certificate: the certificate's own DER inside.
		Certificates: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: k.Cert.Raw},
		SignerInfos: []signerInfo{{
			Version:                   1,
			IssuerAndSerialNumber:     issuerAndSerial{Issuer: asn1.RawValue{FullBytes: k.Cert.RawIssuer}, Serial: k.Cert.SerialNumber},
			DigestAlgorithm:           digestAlg,
			DigestEncryptionAlgorithm: algorithmIdentifier{Algorithm: oidRSAEncryption, Parameters: asn1Null},
			EncryptedDigest:           signature,
		}},
	}
	inner, err := asn1.Marshal(sd)
	if err != nil {
		return nil, err
	}
	// [0] EXPLICIT SignedData: a context tag around the SignedData's own DER. A raw
	// value with FullBytes would skip the tag, so the tag is spelled out.
	return asn1.Marshal(contentInfo{ContentType: oidSignedData,
		Content: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: inner}})
}
