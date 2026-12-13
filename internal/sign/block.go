package sign

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"os"

	"github.com/kanggu12/arm32on64/internal/stopio"
)

// The IDs in the APK Signing Block.
const (
	blockIDv2 = 0x7109871a // APK Signature Scheme v2
	blockIDv3 = 0xf05368c0 // APK Signature Scheme v3
)

// sigRSASHA256 is RSASSA-PKCS1-v1_5 with SHA2-256 over the chunked digest: the
// algorithm apksigner picks for RSA keys up to 3072 bits.
const sigRSASHA256 = 0x0103

// strippingProtection is the v2 attribute that says a v3 signature is there too, so
// that removing the v3 block is noticed.
const strippingProtection = 0xbeeff00d

// v3MinSDK is the first Android that reads v3 signatures (9, API 28).
const v3MinSDK = 28

// chunkSize is the unit of the chunked digest: 1 MiB.
const chunkSize = 1 << 20

// blockMagic ends the APK Signing Block.
var blockMagic = []byte("APK Sig Block 42")

// zipLayout is where the parts of a zip file are.
type zipLayout struct {
	cdOffset int64 // the central directory's start
	cdSize   int64 // its size
	eocd     int64 // the end of central directory record's start
	size     int64 // the file's size
}

// findLayout reads the end of central directory record of a zip with no comment or a
// short one.
func findLayout(f *os.File) (zipLayout, error) {
	st, err := f.Stat()
	if err != nil {
		return zipLayout{}, err
	}
	size := st.Size()
	// The record is 22 bytes plus a comment of at most 65535 bytes.
	tail := int64(22 + 65535)
	if tail > size {
		tail = size
	}
	buf := make([]byte, tail)
	if _, err := f.ReadAt(buf, size-tail); err != nil && err != io.EOF {
		return zipLayout{}, err
	}
	for i := len(buf) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(buf[i:]) != 0x06054b50 {
			continue
		}
		// The comment's length must reach exactly to the end of the file.
		if int(binary.LittleEndian.Uint16(buf[i+20:]))+i+22 != len(buf) {
			continue
		}
		l := zipLayout{
			cdSize:   int64(binary.LittleEndian.Uint32(buf[i+12:])),
			cdOffset: int64(binary.LittleEndian.Uint32(buf[i+16:])),
			eocd:     size - tail + int64(i),
			size:     size,
		}
		if l.cdOffset+l.cdSize != l.eocd {
			return zipLayout{}, errors.New("the zip has data between its central directory and its end record")
		}
		return l, nil
	}
	return zipLayout{}, errors.New("not a zip file: no end of central directory record")
}

// chunkedDigest is the SHA-256 chunked digest of the entries, the central directory and
// the end record, as v2 and v3 sign it.
func chunkedDigest(ctx context.Context, f *os.File, l zipLayout) ([]byte, error) {
	var chunks [][]byte
	buf := make([]byte, chunkSize)
	// Each section in chunks of 1 MiB; a chunk never spans two sections.
	section := func(r io.Reader, n int64) error {
		for n > 0 {
			size := int64(chunkSize)
			if n < size {
				size = n
			}
			if _, err := io.ReadFull(stopio.Reader(ctx, r), buf[:size]); err != nil {
				return err
			}
			h := sha256.New()
			var head [5]byte
			head[0] = 0xa5
			binary.LittleEndian.PutUint32(head[1:], uint32(size))
			h.Write(head[:])
			h.Write(buf[:size])
			chunks = append(chunks, h.Sum(nil))
			n -= size
		}
		return nil
	}
	if err := section(io.NewSectionReader(f, 0, l.cdOffset), l.cdOffset); err != nil {
		return nil, err
	}
	if err := section(io.NewSectionReader(f, l.cdOffset, l.cdSize), l.cdSize); err != nil {
		return nil, err
	}
	// The end record as it is now: its central directory offset is where the signing
	// block will begin, which is what a verifier puts back before it checks.
	if err := section(io.NewSectionReader(f, l.eocd, l.size-l.eocd), l.size-l.eocd); err != nil {
		return nil, err
	}
	top := sha256.New()
	var head [5]byte
	head[0] = 0x5a
	binary.LittleEndian.PutUint32(head[1:], uint32(len(chunks)))
	top.Write(head[:])
	for _, c := range chunks {
		top.Write(c)
	}
	return top.Sum(nil), nil
}

// lp returns b prefixed with its length as a 32-bit little-endian number.
func lp(b []byte) []byte {
	out := make([]byte, 4+len(b))
	binary.LittleEndian.PutUint32(out, uint32(len(b)))
	copy(out[4:], b)
	return out
}

// u32 returns v as 4 little-endian bytes.
func u32(v uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return b[:]
}

// signer builds one v2 or v3 signer for the chunked digest.
func signer(k *Key, digest []byte, v3 bool, minSDK int) ([]byte, error) {
	// digests: one (algorithm, digest) pair.
	digests := lp(lp(append(u32(sigRSASHA256), lp(digest)...)))
	certs := lp(lp(k.Cert.Raw))
	var attrs []byte
	if !v3 {
		// v2 says v3 is there too.
		attrs = lp(append(u32(strippingProtection), u32(3)...))
	}
	var signed bytes.Buffer
	signed.Write(digests)
	signed.Write(certs)
	lo := v3MinSDK
	if minSDK > lo {
		lo = minSDK
	}
	if v3 {
		// v3's signed data names the platform versions it applies to.
		signed.Write(u32(uint32(lo)))
		signed.Write(u32(0x7fffffff))
	}
	signed.Write(lp(attrs))
	h := sha256.Sum256(signed.Bytes())
	sig, err := rsa.SignPKCS1v15(rand.Reader, k.Private, crypto.SHA256, h[:])
	if err != nil {
		return nil, err
	}
	pub, err := x509.MarshalPKIXPublicKey(&k.Private.PublicKey)
	if err != nil {
		return nil, err
	}
	var s bytes.Buffer
	s.Write(lp(signed.Bytes()))
	if v3 {
		// And so does the signer itself, outside the signed data.
		s.Write(u32(uint32(lo)))
		s.Write(u32(0x7fffffff))
	}
	s.Write(lp(lp(append(u32(sigRSASHA256), lp(sig)...))))
	s.Write(lp(pub))
	return s.Bytes(), nil
}

// signingBlock builds the APK Signing Block with v2 and v3 signatures.
func signingBlock(k *Key, digest []byte, minSDK int) ([]byte, error) {
	v2, err := signer(k, digest, false, minSDK)
	if err != nil {
		return nil, err
	}
	v3, err := signer(k, digest, true, minSDK)
	if err != nil {
		return nil, err
	}
	// Each pair: its length (8 bytes), its ID (4 bytes), its value. A scheme's value
	// is the sequence of its signers.
	pair := func(id uint32, value []byte) []byte {
		var b bytes.Buffer
		binary.Write(&b, binary.LittleEndian, uint64(4+len(value)))
		b.Write(u32(id))
		b.Write(value)
		return b.Bytes()
	}
	pairs := append(pair(blockIDv2, lp(lp(v2))), pair(blockIDv3, lp(lp(v3)))...)
	// The block's size, after the first size field: the pairs, the second size and the magic.
	size := uint64(len(pairs) + 8 + 16)
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, size)
	b.Write(pairs)
	binary.Write(&b, binary.LittleEndian, size)
	b.Write(blockMagic)
	return b.Bytes(), nil
}
