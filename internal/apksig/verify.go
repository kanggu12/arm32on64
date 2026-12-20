package apksig

import (
	"bytes"
	"context"
	"crypto"
	"crypto/dsa"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"

	"github.com/kanggu12/arm32on64/internal/stopio"
)

// Signer is who signed an APK, as Android compares it when one app is installed over
// another: the certificates of its signers, and for a key that was rotated, the ones
// before it.
type Signer struct {
	Certs [][]byte // each signer's certificate, DER: one, or several for a JAR signature of several
	// Lineage is the v3 scheme's proof of rotation, oldest first, the signer's own certificate last: what each earlier
	// key lets the newer one do. Empty for a key that was never rotated.
	Lineage []Node
}

// Node is one certificate of a lineage, with what it allows the next one (the Cap flags).
type Node struct {
	Cert  []byte
	Flags uint32
}

// What a certificate of a lineage lets the newer ones do, as Android names it.
const (
	CapInstalledData = 1 // update an app installed with it and keep its data
	CapRollback      = 8 // be updated by an app signed with it again
	proofOfRotation  = 0x3ba06f8c
	strippingAttr    = 0xbeeff00d
)

// ErrUnsigned is an APK without a signature.
var ErrUnsigned = errors.New("not signed")

// BrokenError is an APK with a signature that does not hold: one that was changed after it
// was signed, or whose signature was taken apart. Android installs no such APK.
type BrokenError struct{ Why string }

func (e *BrokenError) Error() string { return "its signature does not hold: " + e.Why }

// broken is a BrokenError.
func broken(format string, args ...any) error { return &BrokenError{fmt.Sprintf(format, args...)} }

// Verify checks an APK's signature as Android 9 and later do, and says who signed it: by
// the newest of the APK signature schemes it has (v3.1, v3, v2), and by the JAR signature
// (v1) where it has none of them. Every byte the signature covers is read.
func Verify(ctx context.Context, r io.ReaderAt, size int64) (Signer, error) {
	a, err := open(r, size)
	if err != nil && !errors.Is(err, ErrNoBlock) {
		return Signer{}, broken("%v", err)
	}
	if err == nil {
		for _, id := range []uint32{idV31, idV3, idV2} {
			if value, ok := a.pairs[id]; ok {
				return a.verifyScheme(ctx, id, value)
			}
		}
	}
	// No block, or none of the schemes in it: the JAR signature.
	return verifyJAR(ctx, r, size)
}

// verifyScheme checks the signers of the v2, v3 or v3.1 scheme.
func (a *archive) verifyScheme(ctx context.Context, id uint32, value []byte) (Signer, error) {
	all, err := signers(value, id != idV2)
	if err != nil {
		return Signer{}, broken("%v", err)
	}
	// v2 counts every signer; v3 and v3.1 have one for each range of Android versions, and the newest is the one that
	// counts on the phones a packed app runs on.
	chosen := all
	if id != idV2 {
		chosen = []signer{newest(all)}
	}
	var out Signer
	digests := map[uint32][]byte{}
	for _, s := range chosen {
		alg, want, err := s.check()
		if err != nil {
			return Signer{}, err
		}
		// The digest of the contents, once for each algorithm, compared with what the signer signed.
		got, ok := digests[alg]
		if !ok {
			if got, err = a.contentDigest(ctx, alg); err != nil {
				return Signer{}, err
			}
			digests[alg] = got
		}
		if !bytes.Equal(got, want) {
			return Signer{}, broken("the APK was changed after it was signed")
		}
		out.Certs = append(out.Certs, s.certs[0])
		if id == idV2 {
			// A v2 signature that says a v3 one was beside it, where there is none, was taken apart.
			for _, attr := range s.attrs {
				if attr.id == strippingAttr && len(attr.value) >= 4 && binary.LittleEndian.Uint32(attr.value) >= 3 {
					if _, ok := a.pairs[idV3]; !ok {
						return Signer{}, broken("its v3 signature was removed")
					}
				}
			}
			continue
		}
		for _, attr := range s.attrs {
			if attr.id != proofOfRotation {
				continue
			}
			if out.Lineage, err = lineage(attr.value); err != nil {
				return Signer{}, err
			}
			// The lineage ends with the signer that carries it.
			if last := out.Lineage[len(out.Lineage)-1]; !bytes.Equal(last.Cert, s.certs[0]) {
				return Signer{}, broken("the lineage of its key ends with another certificate")
			}
		}
	}
	return out, nil
}

// The signature algorithms of the APK signature schemes.
const (
	rsaPSSSHA256    = 0x0101
	rsaPSSSHA512    = 0x0102
	rsaPKCS1SHA256  = 0x0103
	rsaPKCS1SHA512  = 0x0104
	ecdsaSHA256     = 0x0201
	ecdsaSHA512     = 0x0202
	dsaSHA256       = 0x0301
	chunkSize       = 1 << 20
	mostLineageSize = 64
)

// algorithms are the ones read, strongest first: Android takes the strongest it knows.
var algorithms = []uint32{rsaPKCS1SHA512, rsaPSSSHA512, ecdsaSHA512, rsaPKCS1SHA256, rsaPSSSHA256, ecdsaSHA256, dsaSHA256}

// sha512Alg reports whether an algorithm digests with SHA-512.
func sha512Alg(alg uint32) bool {
	return alg == rsaPSSSHA512 || alg == rsaPKCS1SHA512 || alg == ecdsaSHA512
}

// check verifies the signer's signature of its signed data with its public key, and that its certificate is of that
// key, and returns the algorithm and the digest of the contents that it signed.
func (s signer) check() (uint32, []byte, error) {
	var alg uint32
	var sig []byte
	for _, want := range algorithms {
		for _, p := range s.signatures {
			if p.id == want && alg == 0 {
				alg, sig = p.id, p.value
			}
		}
	}
	if alg == 0 {
		return 0, nil, broken("no signature in an algorithm Android reads")
	}
	cert, err := x509.ParseCertificate(s.certs[0])
	if err != nil {
		return 0, nil, broken("its certificate cannot be read: %v", err)
	}
	// The key that signed is the certificate's own.
	if !bytes.Equal(cert.RawSubjectPublicKeyInfo, s.publicKey) {
		return 0, nil, broken("its certificate is not of the key that signed")
	}
	if err := verifySignature(alg, cert.PublicKey, s.signed, sig); err != nil {
		return 0, nil, err
	}
	for _, d := range s.digests {
		if d.id == alg {
			return alg, d.value, nil
		}
	}
	return 0, nil, broken("its signature has no digest")
}

// verifySignature checks a signature of data in an algorithm of the APK signature schemes.
func verifySignature(alg uint32, key any, data, sig []byte) error {
	h := crypto.SHA256
	if sha512Alg(alg) {
		h = crypto.SHA512
	}
	digest := hashOf(h, data)
	var ok bool
	switch alg {
	case rsaPKCS1SHA256, rsaPKCS1SHA512:
		k, isRSA := key.(*rsa.PublicKey)
		ok = isRSA && rsa.VerifyPKCS1v15(k, h, digest, sig) == nil
	case rsaPSSSHA256, rsaPSSSHA512:
		k, isRSA := key.(*rsa.PublicKey)
		ok = isRSA && rsa.VerifyPSS(k, h, digest, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
	case ecdsaSHA256, ecdsaSHA512:
		k, isEC := key.(*ecdsa.PublicKey)
		ok = isEC && ecdsa.VerifyASN1(k, digest, sig)
	case dsaSHA256:
		k, isDSA := key.(*dsa.PublicKey)
		ok = isDSA && verifyDSA(k, digest, sig)
	}
	if !ok {
		return broken("its signature does not match what it signed")
	}
	return nil
}

// hashOf is the digest of data with h.
func hashOf(h crypto.Hash, data []byte) []byte {
	w := h.New()
	w.Write(data)
	return w.Sum(nil)
}

// verifyDSA checks a DSA signature, two numbers in a DER sequence.
func verifyDSA(k *dsa.PublicKey, digest, sig []byte) bool {
	var rs struct{ R, S *big.Int }
	if rest, err := asn1.Unmarshal(sig, &rs); err != nil || len(rest) > 0 || rs.R == nil || rs.S == nil {
		return false
	}
	// DSA signs no more of a digest than its subgroup is long.
	if n := k.Q.BitLen() / 8; len(digest) > n {
		digest = digest[:n]
	}
	return dsa.Verify(k, digest, rs.R, rs.S)
}

// contentDigest is the digest the v2 and v3 schemes sign: of the entries, the central directory and the end record with
// the directory's offset as it was before the signing block went in, in chunks of 1 MiB.
func (a *archive) contentDigest(ctx context.Context, alg uint32) ([]byte, error) {
	newHash := sha256.New
	if sha512Alg(alg) {
		newHash = sha512.New
	}
	eocd := bytes.Clone(a.eocd)
	binary.LittleEndian.PutUint32(eocd[16:], uint32(a.blockStart))
	eocdStart := a.size - int64(len(a.eocd))
	sections := []*io.SectionReader{io.NewSectionReader(a.r, 0, a.blockStart),
		io.NewSectionReader(a.r, a.cdStart, eocdStart-a.cdStart), io.NewSectionReader(bytes.NewReader(eocd), 0, int64(len(eocd)))}
	var chunks [][]byte
	buf := make([]byte, chunkSize)
	for _, s := range sections {
		for left := s.Size(); left > 0; {
			n := min(left, chunkSize)
			if _, err := io.ReadFull(stopio.Reader(ctx, s), buf[:n]); err != nil {
				return nil, err
			}
			h := newHash()
			h.Write(binary.LittleEndian.AppendUint32([]byte{0xa5}, uint32(n)))
			h.Write(buf[:n])
			chunks = append(chunks, h.Sum(nil))
			left -= n
		}
	}
	top := newHash()
	top.Write(binary.LittleEndian.AppendUint32([]byte{0x5a}, uint32(len(chunks))))
	for _, c := range chunks {
		top.Write(c)
	}
	return top.Sum(nil), nil
}

// lineage reads and checks a v3 proof of rotation: each certificate signed by the one before it.
func lineage(value []byte) ([]Node, error) {
	r := &reader{b: value}
	if version := r.u32(); version != 1 {
		return nil, broken("a lineage of version %d", version)
	}
	var out []Node
	var prev *x509.Certificate
	var prevAlg uint32
	for !r.done() && r.err == nil {
		// A node: what is signed (the certificate, and the algorithm it says the one before signs it in), what the
		// certificate allows, the algorithm it signs the next one in, and the signature of the one before.
		node := r.lp()
		signed := node.lp()
		data := signed.b
		cert := signed.bytes()
		signedAlg := signed.u32()
		flags := node.u32()
		nextAlg := node.u32()
		sig := node.bytes()
		if node.err != nil || signed.err != nil {
			return nil, broken("a damaged lineage")
		}
		c, err := x509.ParseCertificate(cert)
		if err != nil {
			return nil, broken("a certificate of its lineage cannot be read: %v", err)
		}
		// Each but the first is signed by the one before, in the algorithm that one named.
		if prev != nil {
			if signedAlg != prevAlg {
				return nil, broken("a lineage signed in another algorithm than it says")
			}
			if err := verifySignature(prevAlg, prev.PublicKey, data, sig); err != nil {
				return nil, broken("a certificate of its lineage is not signed by the one before it")
			}
		}
		// No certificate twice.
		for _, n := range out {
			if bytes.Equal(n.Cert, cert) {
				return nil, broken("a lineage with a certificate twice")
			}
		}
		out = append(out, Node{Cert: cert, Flags: flags})
		if len(out) > mostLineageSize {
			return nil, broken("a lineage of more certificates than any key has")
		}
		prev, prevAlg = c, nextAlg
	}
	if r.err != nil || len(out) == 0 {
		return nil, broken("a damaged lineage")
	}
	return out, nil
}

// hashes are the digest algorithms of the JAR signature by their names in a manifest, strongest first, as Android tries
// them.
var hashes = []struct {
	name string
	hash crypto.Hash
}{{"SHA-512", crypto.SHA512}, {"SHA-384", crypto.SHA384}, {"SHA-256", crypto.SHA256}, {"SHA1", crypto.SHA1}}

// newHashFor is a new hash of h.
func newHashFor(h crypto.Hash) hash.Hash { return h.New() }
