package update

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Off is the environment variable that keeps arm32on64 from looking for new versions by itself, whatever its value.
const Off = "ARM32ON64_NO_UPDATE_CHECK"

// Every is how often it looks by itself, at the most.
const Every = 24 * time.Hour

// Known is what the last look found, kept in the person's cache folder.
type Known struct {
	Version string    `json:"version"` // the newest release; "" when it was not found yet
	Looked  time.Time `json:"looked"`  // when it was last looked for, found or not
}

// file is where Known is kept; "" where the system has no such folder.
func file() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "arm32on64", "latest-release.json")
}

// Recall reads what the last look found. A file that is not there or cannot be read is a look that never was.
func Recall() Known {
	var k Known
	b, err := os.ReadFile(file())
	if err != nil || json.Unmarshal(b, &k) != nil || k.Version != "" && !released.MatchString("v"+k.Version) {
		return Known{}
	}
	return k
}

// Keep writes it down. Where that fails the next command looks again, which is no reason to stop this one.
func (k Known) Keep() {
	name := file()
	b, err := json.Marshal(k)
	if name == "" || err != nil || os.MkdirAll(filepath.Dir(name), 0o700) != nil {
		return
	}
	// Beside it and renamed: another arm32on64 may read it now.
	t, err := os.CreateTemp(filepath.Dir(name), "latest-release-*.json")
	if err != nil {
		return
	}
	_, werr := t.Write(b)
	if cerr := t.Close(); werr != nil || cerr != nil || os.Rename(t.Name(), name) != nil {
		os.Remove(t.Name())
	}
}

// Due reports whether it is time for another look. A time in the future is from a clock that was set back.
func (k Known) Due(now time.Time) bool {
	since := now.Sub(k.Looked)
	return since >= Every || since < 0
}

// Look finds the newest release and keeps what it found. A look that fails counts too, so that a computer without a network
// is not slowed down by one with every command.
func (s Source) Look(ctx context.Context) (Known, error) {
	k := Recall()
	v, err := s.Latest(ctx)
	if err != nil && ctx.Err() == context.Canceled {
		// The person went on before the answer came: not a look.
		return k, err
	}
	k.Looked = time.Now()
	if err == nil {
		k.Version = v
	}
	k.Keep()
	Tidy("")
	return k, err
}
