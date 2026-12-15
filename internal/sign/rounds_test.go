package sign

import (
	"encoding/json"
	"os"
	"testing"
)

// TestExportMakesGuessingSlow holds that an export takes the work to try a password that keeps a lost file safe for a
// while: 600,000 rounds, what OWASP asks of PBKDF2 with SHA-256. The file says how many it was sealed with, and an import
// takes that many, so what it says is what was done.
func TestExportMakesGuessingSlow(t *testing.T) {
	path, _ := exported(t, t.TempDir(), "key.export")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f exportFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.KDF != "pbkdf2-sha256" || f.Iterations < 600_000 || len(f.Salt) < 16 {
		t.Errorf("sealed with %s, %d rounds and %d bytes of salt", f.KDF, f.Iterations, len(f.Salt))
	}
}
