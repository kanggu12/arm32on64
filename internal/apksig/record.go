package apksig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Record is what a packed app keeps of who signed the app it was packed from, the publisher
// whose signature packing replaces: the SHA-256 of each certificate, in hex. An app that was
// not signed, or whose signature did not hold, has none.
type Record struct {
	Certs   []string     // the signers' certificates, sorted
	Lineage []RecordNode // the certificates its key was rotated from, oldest first, its own last; none without
}

// RecordNode is one certificate of a lineage, with what it allows the newer ones.
type RecordNode struct {
	Cert  string
	Flags uint32
}

// digest is a certificate's SHA-256 in hex, as apksigner prints it.
func digest(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// Record is what a packed app keeps of the signer.
func (s Signer) Record() Record {
	var r Record
	for _, c := range s.Certs {
		r.Certs = append(r.Certs, digest(c))
	}
	slices.Sort(r.Certs)
	for _, n := range s.Lineage {
		r.Lineage = append(r.Lineage, RecordNode{digest(n.Cert), n.Flags})
	}
	return r
}

// noSigner is how a record of an app without a signature is written.
const noSigner = "none"

// SignerLine is the record's signers as they are written: the digests, or "none".
func (r Record) SignerLine() string {
	if len(r.Certs) == 0 {
		return noSigner
	}
	return strings.Join(r.Certs, " ")
}

// LineageLine is the record's lineage as it is written: each digest with its flags, "" for none.
func (r Record) LineageLine() string {
	var parts []string
	for _, n := range r.Lineage {
		parts = append(parts, n.Cert+"/"+strconv.FormatUint(uint64(n.Flags), 10))
	}
	return strings.Join(parts, " ")
}

// ParseRecord reads a record as SignerLine and LineageLine wrote it. ok is false when there is
// none, as in an app packed before records were kept, or when it cannot be read.
func ParseRecord(signers, lineage string) (r Record, ok bool) {
	signers = strings.TrimSpace(signers)
	if signers == "" {
		return Record{}, false
	}
	if signers != noSigner {
		for _, c := range strings.Fields(signers) {
			if !isDigest(c) {
				return Record{}, false
			}
			r.Certs = append(r.Certs, c)
		}
		slices.Sort(r.Certs)
	}
	for _, part := range strings.Fields(lineage) {
		c, f, found := strings.Cut(part, "/")
		flags, err := strconv.ParseUint(f, 10, 32)
		if !found || err != nil || !isDigest(c) {
			return Record{}, false
		}
		r.Lineage = append(r.Lineage, RecordNode{c, uint32(flags)})
	}
	return r, true
}

// isDigest reports whether s is a SHA-256 in lowercase hex.
func isDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

// Signed reports whether the record has a signer.
func (r Record) Signed() bool { return len(r.Certs) > 0 }

// Takes reports whether Android would take next as an update of an app installed from r, had
// they kept their signatures: the same signers, a key rotated from r's that lets it keep the
// data, or one rotated back to next's where r's lineage lets it. Two records of no signer are
// alike: such an app has no publisher to tell apart.
func (r Record) Takes(next Record) bool {
	if slices.Equal(r.Certs, next.Certs) {
		return true
	}
	if len(r.Certs) == 1 {
		for _, n := range next.Lineage {
			if n.Cert == r.Certs[0] && n.Flags&CapInstalledData != 0 {
				return true
			}
		}
	}
	if len(next.Certs) == 1 {
		for _, n := range r.Lineage {
			if n.Cert == next.Certs[0] && n.Flags&CapRollback != 0 {
				return true
			}
		}
	}
	return false
}

// Short names the record's signer in a few words: the start of its certificate's digest, as
// key show prints a key's. It is for a record with a signer (Signed).
func (r Record) Short() string {
	switch len(r.Certs) {
	case 0:
		return "no certificate"
	case 1:
		return "certificate " + r.Certs[0][:16]
	}
	var parts []string
	for _, c := range r.Certs {
		parts = append(parts, c[:16])
	}
	return fmt.Sprintf("certificates %s", strings.Join(parts, " and "))
}
