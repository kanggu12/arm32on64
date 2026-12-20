package pack

import (
	"bytes"
	"context"
	"errors"

	"github.com/kanggu12/arm32on64/internal/apk"
	"github.com/kanggu12/arm32on64/internal/apksig"
	"github.com/kanggu12/arm32on64/internal/sign"
	"github.com/kanggu12/arm32on64/internal/version"
	"github.com/kanggu12/arm32on64/internal/zipx"
)

// OriginInfo is who signed an app before it was packed: the publisher whose signature packing replaces with the key's.
type OriginInfo struct {
	Record apksig.Record // the signers' certificates, none for an app without a signature
	Known  bool          // false when nothing can say: a file packed with another key, or by an arm32on64 before 0.4.1
	Says   string        // what the app file is, in words that follow its name: "is not signed"
	Own    bool          // the file is packed and signed with the key: the person's own packing
	// Phone is that the file, which keeps no word of whose app it was, is the person's own app from their phone: one that
	// an arm32on64 before 0.4.1 packed with the key, and refresh packed again (Facts.From).
	Phone bool
}

// Origin says who signed the app in: for an app not packed, its own signature, checked as Android checks it; for one
// packed with k, what that packing kept. A file packed with another key keeps what anybody may have written there, and
// says nothing.
func Origin(ctx context.Context, in *apk.Input, k *sign.Key) (OriginInfo, error) {
	signer, err := in.Signer(ctx)
	if ctx.Err() != nil {
		return OriginInfo{}, ctx.Err()
	}
	var bad *apksig.BrokenError
	packed, _ := in.Packed()
	switch {
	case packed:
		// Below.
	case errors.Is(err, apksig.ErrUnsigned):
		return OriginInfo{Known: true, Says: "is not signed"}, nil
	case errors.As(err, &bad):
		// No publisher's signature holds: as good as none.
		return OriginInfo{Known: true, Says: "has a signature that does not hold (" + bad.Why + ")"}, nil
	case err != nil:
		return OriginInfo{}, err
	default:
		r := signer.Record()
		return OriginInfo{Record: r, Known: true, Says: "is signed by " + r.Short()}, nil
	}
	// A packed app: what its packing kept counts only when this key signed it, the person's own packing.
	if err != nil || k == nil || !ownSigner(signer, k, in.Base().Info.Package) {
		return OriginInfo{Says: "was packed with another key, and cannot say whose app it was packed from"}, nil
	}
	facts, ok := packedFacts(in)
	r, kept := apksig.ParseRecord(facts.Signer, facts.Lineage)
	switch {
	case ok && kept && !r.Signed():
		return OriginInfo{Record: r, Known: true, Own: true, Says: "was packed from an app that is not signed"}, nil
	case ok && kept:
		return OriginInfo{Record: r, Known: true, Own: true, Says: "was packed from an app signed by " + r.Short()}, nil
	case ok && facts.From == FromPhone:
		return OriginInfo{Own: true, Phone: true, Says: "was packed with your key from the app on your phone"}, nil
	case ok && version.Newer(facts.Packer, "0.4.0"):
		// Packed since records are kept, from a file that could not say: one packed with another key.
		return OriginInfo{Own: true, Says: "was packed with your key from a packed file that could not say whose app it was packed from"}, nil
	}
	return OriginInfo{Own: true, Says: "was packed with your key by arm32on64 0.4.0 or earlier, which kept no word of whose app it was packed from"}, nil
}

// ownSigner reports whether an app was signed with k: its own certificate, or the app's (sign.Key.ForPackage).
func ownSigner(s apksig.Signer, k *sign.Key, pkg string) bool {
	if len(s.Certs) != 1 {
		return false
	}
	if k.Shared(s.Certs[0]) {
		return true
	}
	own, err := k.ForPackage(pkg)
	return err == nil && bytes.Equal(own.Cert.Raw, s.Certs[0])
}

// packedFacts reads the facts of a packed app's settings file, in whichever library folder it is.
func packedFacts(in *apk.Input) (Facts, bool) {
	for _, a := range in.APKs {
		for abi, libs := range a.Libs {
			for _, l := range libs {
				if l != SettingsLib {
					continue
				}
				f := zipx.Find(a.Zip, "lib/"+abi+"/"+SettingsLib)
				if f == nil {
					continue
				}
				data, err := zipx.ReadAll(f, 1<<20)
				if err != nil {
					return Facts{}, false
				}
				facts, _ := ParseSettingsFile(data)
				return facts, true
			}
		}
	}
	return Facts{}, false
}
