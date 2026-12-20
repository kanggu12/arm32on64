// Package apksig reads who signed an APK: the certificates of its signature, as Android
// compares them when one app is installed over another.
package apksig

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// The IDs of the signature schemes in the APK Signing Block. Android takes the newest it
// reads: v3.1 (Android 13 and later), v3 (9 and later), v2 (7 and later).
const (
	idV31 = 0x1b93ad61
	idV3  = 0xf05368c0
	idV2  = 0x7109871a
)

// blockMagic ends the APK Signing Block.
var blockMagic = []byte("APK Sig Block 42")

// mostBlock is the largest signing block read: an APK's has a few certificates and
// signatures, a few KB, and room for padding and the blocks of other tools.
const mostBlock = 16 << 20

// ErrNoBlock is an APK without an APK Signing Block: unsigned, or signed with the JAR
// signature (v1) alone.
var ErrNoBlock = errors.New("no APK Signing Block")

// archive is where the parts of an APK are, as the v2 scheme sees them.
type archive struct {
	r          io.ReaderAt
	size       int64
	blockStart int64             // where the signing block starts: where the entries end
	cdStart    int64             // where the central directory starts
	eocd       []byte            // the end record, as it is in the file
	pairs      map[uint32][]byte // the signing block's values by ID
}

// open finds the end record, the central directory and the signing block before it.
func open(r io.ReaderAt, size int64) (*archive, error) {
	// The end record is 22 bytes and a comment of up to 65535.
	tail := min(size, 22+65535)
	buf := make([]byte, tail)
	if _, err := r.ReadAt(buf, size-tail); err != nil && err != io.EOF {
		return nil, err
	}
	at := -1
	// From the end, the first record whose comment reaches the end of the file exactly.
	for i := len(buf) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(buf[i:]) == 0x06054b50 && i+22+int(binary.LittleEndian.Uint16(buf[i+20:])) == len(buf) {
			at = i
			break
		}
	}
	if at < 0 {
		return nil, errors.New("not a zip file: no end record")
	}
	a := &archive{r: r, size: size, eocd: buf[at:]}
	cdSize := int64(binary.LittleEndian.Uint32(a.eocd[12:]))
	a.cdStart = int64(binary.LittleEndian.Uint32(a.eocd[16:]))
	eocdStart := size - tail + int64(at)
	// The central directory right before the end record, as the v2 scheme requires.
	if a.cdStart+cdSize != eocdStart {
		return a, ErrNoBlock
	}
	a.blockStart = a.cdStart
	if a.cdStart < 32 {
		return a, ErrNoBlock
	}
	footer := make([]byte, 24)
	if _, err := r.ReadAt(footer, a.cdStart-24); err != nil {
		return nil, err
	}
	if !bytes.Equal(footer[8:], blockMagic) {
		return a, ErrNoBlock
	}
	// The block's size, after its first 8 bytes, at both its ends.
	blockSize := binary.LittleEndian.Uint64(footer)
	if blockSize < 24 || blockSize > mostBlock || int64(blockSize)+8 > a.cdStart {
		return nil, errors.New("a damaged APK Signing Block")
	}
	a.blockStart = a.cdStart - int64(blockSize) - 8
	block := make([]byte, blockSize+8)
	if _, err := r.ReadAt(block, a.blockStart); err != nil {
		return nil, err
	}
	if binary.LittleEndian.Uint64(block) != blockSize {
		return nil, errors.New("a damaged APK Signing Block")
	}
	a.pairs = map[uint32][]byte{}
	// The pairs: a length of 8 bytes, which counts the ID of 4 that follows it, and the value.
	for rest := block[8 : len(block)-24]; len(rest) > 0; {
		if len(rest) < 12 {
			return nil, errors.New("a damaged APK Signing Block")
		}
		n := binary.LittleEndian.Uint64(rest)
		if n < 4 || n > uint64(len(rest)-8) {
			return nil, errors.New("a damaged APK Signing Block")
		}
		id := binary.LittleEndian.Uint32(rest[8:])
		// The first of an ID counts, as for Android.
		if _, seen := a.pairs[id]; !seen {
			a.pairs[id] = rest[12 : 8+n]
		}
		rest = rest[8+n:]
	}
	return a, nil
}

// reader reads the length-prefixed values the signature schemes are made of.
type reader struct {
	b   []byte
	err error
}

// fail keeps the first thing that went wrong.
func (r *reader) fail(what string) {
	if r.err == nil {
		r.err = fmt.Errorf("a damaged signature: %s", what)
	}
}

// u32 reads a 32-bit little-endian number.
func (r *reader) u32() uint32 {
	if len(r.b) < 4 {
		r.fail("cut short")
		r.b = nil
		return 0
	}
	v := binary.LittleEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

// lp reads a value prefixed with its 32-bit length.
func (r *reader) lp() *reader {
	n := r.u32()
	if uint64(n) > uint64(len(r.b)) {
		r.fail("a length past its end")
		r.b = nil
		return &reader{err: r.err}
	}
	out := &reader{b: r.b[:n], err: r.err}
	r.b = r.b[n:]
	return out
}

// bytes reads a value prefixed with its length, as bytes.
func (r *reader) bytes() []byte { return r.lp().b }

// done reports whether nothing is left.
func (r *reader) done() bool { return len(r.b) == 0 }

// signer is one signer of the v2, v3 or v3.1 scheme, as read and not yet checked.
type signer struct {
	signed     []byte   // the signed data, as signed
	digests    []pair   // the digests of the contents, by algorithm
	certs      [][]byte // its certificates, its own first
	minSDK     uint32   // the Android versions it is for (v3 and v3.1)
	maxSDK     uint32   // 0x7fffffff for every later one
	attrs      []pair   // the signed attributes, by ID
	signatures []pair   // its signatures of the signed data, by algorithm
	publicKey  []byte   // its public key, as SubjectPublicKeyInfo
}

// pair is an ID or an algorithm with its value.
type pair struct {
	id    uint32
	value []byte
}

// pairs reads a sequence of length-prefixed (ID, value) pairs, the value length-prefixed
// when inner is set.
func (r *reader) pairs(inner bool) []pair {
	var out []pair
	for seq := r.lp(); !seq.done() && seq.err == nil; {
		p := seq.lp()
		id := p.u32()
		value := p.b
		if inner {
			value = p.bytes()
		}
		if p.err != nil {
			r.fail("a pair")
			return nil
		}
		out = append(out, pair{id, value})
	}
	return out
}

// signers reads the signers of a v2, v3 or v3.1 value.
func signers(value []byte, v3 bool) ([]signer, error) {
	top := &reader{b: value}
	var out []signer
	for all := top.lp(); !all.done() && all.err == nil; {
		s := all.lp()
		var one signer
		signed := s.lp()
		one.signed = signed.b
		one.digests = signed.pairs(true)
		for certs := signed.lp(); !certs.done() && certs.err == nil; {
			one.certs = append(one.certs, certs.bytes())
		}
		one.maxSDK = 0x7fffffff
		if v3 {
			one.minSDK, one.maxSDK = signed.u32(), signed.u32()
		}
		one.attrs = signed.pairs(false)
		if v3 {
			// The signer says its versions again, outside what it signed: Android takes those
			// that are the same.
			if min, max := s.u32(), s.u32(); min != one.minSDK || max != one.maxSDK {
				s.fail("the versions it is for")
			}
		}
		one.signatures = s.pairs(true)
		one.publicKey = s.bytes()
		for _, r := range []*reader{signed, s, all} {
			if r.err != nil {
				return nil, r.err
			}
		}
		if len(one.certs) == 0 {
			return nil, errors.New("a damaged signature: a signer without its certificate")
		}
		out = append(out, one)
	}
	if top.err != nil {
		return nil, top.err
	}
	if len(out) == 0 {
		return nil, errors.New("a damaged signature: no signer")
	}
	return out, nil
}

// newest is the signer of the newest Android among those of a v3 or v3.1 scheme.
func newest(all []signer) signer {
	best := all[0]
	for _, s := range all[1:] {
		if s.maxSDK > best.maxSDK || s.maxSDK == best.maxSDK && s.minSDK > best.minSDK {
			best = s
		}
	}
	return best
}

// Certificate is the certificate an APK is signed with by the APK signature schemes, of
// the newest that it has, without checking the signature: which of a known few it is
// signed with. An APK without an APK Signing Block gives ErrNoBlock.
func Certificate(r io.ReaderAt, size int64) ([]byte, error) {
	a, err := open(r, size)
	if err != nil {
		return nil, err
	}
	for _, id := range []uint32{idV31, idV3, idV2} {
		value, ok := a.pairs[id]
		if !ok {
			continue
		}
		all, err := signers(value, id != idV2)
		if err != nil {
			return nil, err
		}
		return newest(all).certs[0], nil
	}
	return nil, ErrNoBlock
}
