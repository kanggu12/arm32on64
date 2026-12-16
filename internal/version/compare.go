package version

import (
	"regexp"
	"strconv"
)

// parts are a version's numbers, and what makes it a build on the way to that release ("-dev").
var parts = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?(\+.*)?$`)

// Newer reports whether version a comes after version b. A build on the way to a release comes before it, and after the
// one before. Text that is no version comes after nothing, and nothing after it.
func Newer(a, b string) bool {
	x, y := parts.FindStringSubmatch(a), parts.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		// The pattern lets only digits through; a number no release has would count as the largest.
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return x[4] == "" && y[4] != ""
}
