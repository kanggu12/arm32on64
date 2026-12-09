// Package sign signs APKs with the APK signature schemes Android checks: v1 (JAR
// signing, for Android before 7), v2 (Android 7 and later) and v3 (Android 9 and
// later), in pure Go, so packing needs no Java.
//
// Every app packed on one computer is signed with that computer's key. Android only
// updates an app with one signed by the same key, so the key is kept, can be exported
// with a password, and imported on another computer to go on updating the same apps.
package sign

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// KeyEnv names a key file to use instead of the default one: for tests, and for
// people who keep the key elsewhere.
const KeyEnv = "ARM32ON64_KEY"

// keyBits is the RSA key size: 3072 bits is what Android's tools make today, and
// every Android version verifies RSA of any size.
const keyBits = 3072

// Key is the signing key and its self-signed certificate.
type Key struct {
	Private *rsa.PrivateKey   // the private key
	Cert    *x509.Certificate // the certificate Android compares on update
}

// DefaultPath returns where the key lives: $ARM32ON64_KEY, or signing-key.pem in this
// user's configuration folder.
func DefaultPath() (string, error) {
	if p := os.Getenv(KeyEnv); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		// No home folder to keep it in: a service account, or a stripped environment.
		return "", fmt.Errorf("there is no folder for the signing key (%v): set HOME, or set %s to the key file to use", err, KeyEnv)
	}
	return filepath.Join(dir, "arm32on64", "signing-key.pem"), nil
}

// LoadOrCreate reads the key at path, making a new one there when there is no file.
// The second result is true when the key was just made.
func LoadOrCreate(path string) (*Key, bool, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		k, err := parsePEM(data)
		if err != nil {
			return nil, false, fmt.Errorf("the signing key %s cannot be read: %w", path, err)
		}
		return k, false, nil
	}
	// A file that is there and cannot be read; anything else (no file, no folder, a file
	// where the folder should be) is a key to make, and making it says what is wrong.
	if _, serr := os.Stat(path); serr == nil {
		return nil, false, fmt.Errorf("the signing key %s cannot be read (%v): make it readable, or set %s to another key file", path, cause(err), KeyEnv)
	}
	k, err := NewKey()
	if err != nil {
		return nil, false, err
	}
	made, err := k.create(path)
	if err != nil {
		return nil, false, err
	}
	// Another arm32on64 made one first: that one is the key, for both.
	if !made {
		return LoadOrCreate(path)
	}
	return k, true, nil
}

// cause is the reason inside a file error, such as "permission denied", without the
// path and the operation the message names in its own words.
func cause(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// NewKey makes a key and a certificate that names no person: only the tool.
func NewKey() (*Key, error) {
	priv, err := rsa.GenerateKey(rand.Reader, keyBits)
	if err != nil {
		return nil, fmt.Errorf("making a signing key: %w", err)
	}
	// A random serial, as certificates need one that is unique.
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	// Valid from yesterday (clocks drift) for fifty years: Android does not check the
	// dates of an app's certificate, but some tools warn about an expired one.
	now := time.Now().UTC().Truncate(24 * time.Hour)
	tmpl := &x509.Certificate{
		SerialNumber:       serial,
		Subject:            pkix.Name{CommonName: "arm32on64"},
		NotBefore:          now.Add(-24 * time.Hour),
		NotAfter:           now.AddDate(50, 0, 0),
		SignatureAlgorithm: x509.SHA256WithRSA,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, fmt.Errorf("making the certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &Key{Private: priv, Cert: cert}, nil
}

// pemBytes is the key and certificate as PEM text.
func (k *Key) pemBytes() ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(k.Private)
	if err != nil {
		return nil, err
	}
	out := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.Cert.Raw})...), nil
}

// create writes the key at path unless a key is there already, and reports whether it
// wrote it. Two arm32on64 packing at once both see no key: the file is complete before
// it appears under its name, and only one of them can give it that name, so both go on
// with the same key.
func (k *Key) create(path string) (bool, error) {
	data, err := k.pemBytes()
	if err != nil {
		return false, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, fmt.Errorf("the folder for the signing key, %s, cannot be made (%v): make its parent writable, or set %s to a key file elsewhere",
			dir, cause(err), KeyEnv)
	}
	// A name of this process's own beside it, so two never write the same file.
	tmp, err := os.CreateTemp(dir, ".signing-key-*.new")
	if err != nil {
		return false, fmt.Errorf("the signing key cannot be written in %s (%v): make that folder writable, or set %s to a key file elsewhere",
			dir, cause(err), KeyEnv)
	}
	defer os.Remove(tmp.Name())
	// Readable by this user only: whoever has the key can sign updates of the apps.
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		tmp.Close()
		return false, fmt.Errorf("the signing key cannot be kept private in %s (%v)", dir, cause(err))
	}
	_, werr := tmp.Write(data)
	// On disk before it has its name: a crash never leaves half a key under it.
	serr := tmp.Sync()
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = serr
	}
	if werr != nil {
		return false, fmt.Errorf("the signing key cannot be written in %s (%v): free some space there, or set %s to a key file elsewhere",
			dir, cause(werr), KeyEnv)
	}
	// A hard link fails when the name is taken, where a rename would replace a key another
	// arm32on64 has just signed with.
	err = os.Link(tmp.Name(), path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	// A file system without hard links: the name is checked, then taken by rename.
	if _, serr := os.Lstat(path); serr == nil {
		return false, nil
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return false, fmt.Errorf("the signing key cannot be saved as %s (%v): make that folder writable, or set %s to a key file elsewhere",
			path, cause(err), KeyEnv)
	}
	return true, nil
}

// save writes the key readable by this user only, in a folder of this user's.
func (k *Key) save(path string) error {
	data, err := k.pemBytes()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("making the key's folder: %w", err)
	}
	// Written beside and renamed over, so a crash never leaves half a key.
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("writing the signing key: %w", err)
	}
	return os.Rename(tmp, path)
}

// parsePEM reads a key and certificate written by pemBytes.
func parsePEM(data []byte) (*Key, error) {
	k := &Key{}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		switch block.Type {
		case "PRIVATE KEY":
			key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, err
			}
			rk, ok := key.(*rsa.PrivateKey)
			if !ok {
				return nil, errors.New("the key is not an RSA key")
			}
			k.Private = rk
		case "CERTIFICATE":
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, err
			}
			k.Cert = c
		}
	}
	if k.Private == nil || k.Cert == nil {
		return nil, errors.New("a key file needs a private key and a certificate")
	}
	// The certificate must be the key's own, or every signature would fail to verify.
	pub, ok := k.Cert.PublicKey.(*rsa.PublicKey)
	if !ok || !pub.Equal(&k.Private.PublicKey) {
		return nil, errors.New("the certificate is not the key's")
	}
	return k, nil
}

// exportFile is the password-protected form of a key.
type exportFile struct {
	Format     string `json:"format"`     // always "arm32on64-signing-key"
	Version    int    `json:"version"`    // 1
	KDF        string `json:"kdf"`        // "pbkdf2-sha256"
	Iterations int    `json:"iterations"` // PBKDF2 rounds
	Salt       []byte `json:"salt"`       // PBKDF2 salt
	Nonce      []byte `json:"nonce"`      // AES-GCM nonce
	Data       []byte `json:"data"`       // the PEM text, sealed with AES-256-GCM
}

// exportFormat names the export file's format.
const exportFormat = "arm32on64-signing-key"

// exportIterations is the PBKDF2 work: about half a second on a laptop.
const exportIterations = 600_000

// Export writes the key to path, sealed with a key made from password.
func (k *Key) Export(path, password string) error {
	if len(password) < 8 {
		return errors.New("the password needs at least 8 characters")
	}
	plain, err := k.pemBytes()
	if err != nil {
		return err
	}
	f := exportFile{Format: exportFormat, Version: 1, KDF: "pbkdf2-sha256", Iterations: exportIterations,
		Salt: make([]byte, 16), Nonce: make([]byte, 12)}
	if _, err := rand.Read(f.Salt); err != nil {
		return err
	}
	if _, err := rand.Read(f.Nonce); err != nil {
		return err
	}
	aead, err := sealer(password, f.Salt, f.Iterations)
	if err != nil {
		return err
	}
	// The header goes in as associated data, so it cannot be changed unnoticed.
	f.Data = aead.Seal(nil, f.Nonce, plain, []byte(exportFormat))
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	// Never over an existing file: an export is not a place to lose a key.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("writing the export: %w", err)
	}
	if _, err := file.Write(append(out, '\n')); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// Import reads an exported key with its password and makes it the key at dest. An
// existing key at dest is kept as dest + ".old", so nothing is lost by mistake.
func Import(src, password, dest string) (*Key, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", src, err)
	}
	var f exportFile
	if err := json.Unmarshal(data, &f); err != nil || f.Format != exportFormat {
		return nil, fmt.Errorf("%s is not an exported signing key", src)
	}
	if f.Version != 1 || f.KDF != "pbkdf2-sha256" || f.Iterations < 1 {
		return nil, fmt.Errorf("%s was exported by a newer version of arm32on64", src)
	}
	aead, err := sealer(password, f.Salt, f.Iterations)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, f.Nonce, f.Data, []byte(exportFormat))
	if err != nil {
		return nil, errors.New("the password is wrong, or the file was changed")
	}
	k, err := parsePEM(plain)
	if err != nil {
		return nil, err
	}
	// The key in place is kept aside, not overwritten.
	if _, err := os.Stat(dest); err == nil {
		if err := os.Rename(dest, dest+".old"); err != nil {
			return nil, fmt.Errorf("keeping the old key: %w", err)
		}
	}
	if err := k.save(dest); err != nil {
		return nil, err
	}
	return k, nil
}

// sealer makes the AES-256-GCM cipher for a password.
func sealer(password string, salt []byte, iterations int) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Fingerprint returns the SHA-256 of the certificate as lowercase hex, as apksigner
// prints it.
func (k *Key) Fingerprint() string {
	sum := sha256.Sum256(k.Cert.Raw)
	return hex.EncodeToString(sum[:])
}
