package main

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// events is go test -json of three packages: one with a test left out that CI may not leave out and a part of one that it
// may, one that fails in a test and then ends in a panic, and one without tests.
const events = `{"Action":"start","Package":"example.org/x/pack"}
{"Action":"run","Package":"example.org/x/pack","Test":"TestTool"}
{"Action":"output","Package":"example.org/x/pack","Test":"TestTool","Output":"=== RUN   TestTool\n"}
{"Action":"output","Package":"example.org/x/pack","Test":"TestTool","Output":"    pack_test.go:30: no aapt2 here\n"}
{"Action":"output","Package":"example.org/x/pack","Test":"TestTool","Output":"--- SKIP: TestTool (0.00s)\n"}
{"Action":"skip","Package":"example.org/x/pack","Test":"TestTool"}
{"Action":"output","Package":"example.org/x/pack","Test":"TestNativeStarts/part","Output":"    native_test.go:7: not ELF\n"}
{"Action":"skip","Package":"example.org/x/pack","Test":"TestNativeStarts/part"}
{"Action":"output","Package":"example.org/x/pack","Test":"TestGood","Output":"--- PASS: TestGood (0.00s)\n"}
{"Action":"pass","Package":"example.org/x/pack","Test":"TestGood"}
{"Action":"output","Package":"example.org/x/pack","Output":"PASS\n"}
{"Action":"output","Package":"example.org/x/pack","Output":"ok  \texample.org/x/pack\t0.1s\n"}
{"Action":"pass","Package":"example.org/x/pack"}
{"Action":"output","Package":"example.org/x/apk","Test":"TestBad","Output":"    apk_test.go:9: wrong\n"}
{"Action":"fail","Package":"example.org/x/apk","Test":"TestBad"}
{"Action":"output","Package":"example.org/x/apk","Test":"TestGone","Output":"panic: gone\n"}
{"Action":"output","Package":"example.org/x/apk","Output":"FAIL\texample.org/x/apk\t0.1s\n"}
{"Action":"fail","Package":"example.org/x/apk"}
{"Action":"output","Package":"example.org/x/none","Output":"?   \texample.org/x/none\t[no test files]\n"}
{"Action":"skip","Package":"example.org/x/none"}
`

// TestSkippedTestsAreTold prints what go test does and then each test that was left out with its reason, and counts those
// that CI may not leave out.
func TestSkippedTestsAreTold(t *testing.T) {
	var out strings.Builder
	refused, err := report(strings.NewReader(events), &out, "windows")
	if err != nil {
		t.Fatal(err)
	}
	want := "ok  \texample.org/x/pack\t0.1s\n" +
		"    apk_test.go:9: wrong\npanic: gone\nFAIL\texample.org/x/apk\t0.1s\n" +
		"?   \texample.org/x/none\t[no test files]\n" +
		"skipped  pack.TestTool: pack_test.go:30: no aapt2 here  (CI has to run it)\n" +
		"skipped  pack.TestNativeStarts/part: native_test.go:7: not ELF\n"
	if out.String() != want || refused != 1 {
		t.Errorf("%d refused, printed\n%s\nwant\n%s", refused, out.String(), want)
	}
	// The list goes by the system: on Linux the second one runs, or something is wrong.
	if refused, _ := report(strings.NewReader(events), &strings.Builder{}, "linux"); refused != 2 {
		t.Errorf("on Linux %d refused, want both", refused)
	}
}

// TestAllowedNamesTestsThatExist keeps the list from going on about tests that were renamed or are gone.
func TestAllowedNamesTestsThatExist(t *testing.T) {
	var have []string
	err := filepath.WalkDir("..", func(p string, d os.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(p, "_test.go") {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range regexp.MustCompile(`(?m)^func (Test\w+)\(`).FindAllStringSubmatch(string(data), -1) {
			have = append(have, filepath.Base(filepath.Dir(p))+"."+m[1])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range allowed {
		found := false
		for _, h := range have {
			ok, err := path.Match(a.test, h)
			if err != nil {
				t.Fatal(err)
			}
			found = found || ok
		}
		if !found || a.why == "" {
			t.Errorf("%q is no test, or has no reason", a.test)
		}
	}
}
