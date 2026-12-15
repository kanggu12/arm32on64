package pack

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// TestRuntimeReadsTheSameProxyMark compares the words packing writes before the name of the library that a proxy stands for
// with the ones the runtime looks for. Where they differ, an app that copies its libraries and opens the copy fails on the
// phone, and no other test on this computer sees it.
func TestRuntimeReadsTheSameProxyMark(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "runtime", "src", "app.cpp"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`kProxyMark = ("[^"]*");`).FindSubmatch(src)
	if m == nil {
		t.Fatal("no kProxyMark in app.cpp")
	}
	// The escapes in it are the same in C++ and in Go.
	mark, err := strconv.Unquote(string(m[1]))
	if err != nil || mark != proxyMark {
		t.Fatalf("app.cpp looks for %s (%v), packing writes %q", m[1], err, proxyMark)
	}
}
