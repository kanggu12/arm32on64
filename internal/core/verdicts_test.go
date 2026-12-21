package core

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

// update writes the file of verdicts that the app on the phone's test reads, instead of comparing with it.
var update = flag.Bool("update", false, "write app/test/verdicts.json")

// TestVerdictsForThePhone keeps the app on the phone saying of an app file what the command says: its test reads the
// facts of each kind of file and the verdict from app/test/verdicts.json, which this test writes from Verdict and
// compares with.
func TestVerdictsForThePhone(t *testing.T) {
	type c struct {
		Info    ApkInfo `json:"info"`
		Verdict Verdict `json:"verdict"`
	}
	var all []c
	for _, info := range []ApkInfo{
		{ABIs: []string{"armeabi-v7a"}},
		{ABIs: []string{"armeabi"}},
		{ABIs: []string{"armeabi-v7a", "x86", "x86_64"}},
		{ABIs: []string{"arm64-v8a"}, Has64: true},
		{ABIs: []string{"arm64-v8a", "armeabi-v7a"}, Has64: true},
		{},
		{ABIs: []string{"arm64-v8a", "armeabi-v7a"}, Has64: true, Packed: true, PackedBy: "0.2.0"},
		{ABIs: []string{"x86"}},
		{ABIs: []string{"x86", "x86_64"}},
		{Partial: true},
		{ABIs: []string{"armeabi-v7a"}, Partial: true},
		{ABIs: []string{"armeabi-v7a"}, Backup: &Saved{}},
	} {
		v, _ := info.Verdict()
		all = append(all, c{info, v})
	}
	got, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("..", "..", "app", "test", "verdicts.json")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(got) {
		t.Errorf("%s is not what the command says now: go test ./internal/core -run TestVerdictsForThePhone -update", path)
	}
}
