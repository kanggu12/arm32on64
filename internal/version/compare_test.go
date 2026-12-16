package version

import "testing"

// TestNewer compares versions as releases follow one another.
func TestNewer(t *testing.T) {
	// Each one comes after all that are before it.
	order := []string{"0.1.0", "0.2.0", "0.2.1-dev+abc1234", "0.2.1", "0.10.0", "1.0.0"}
	for i, a := range order {
		for j, b := range order {
			if got := Newer(a, b); got != (i > j) {
				t.Errorf("Newer(%q, %q) is %v", a, b, got)
			}
		}
	}
	// The same release, whatever the build; and text that is no version.
	for _, c := range [][2]string{{"0.3.0-dev+aaaaaaa", "0.3.0-dev+bbbbbbb"}, {"v0.3.0", "0.3.0"}, {"dev", "0.1.0"}, {"0.1.0", ""}} {
		if Newer(c[0], c[1]) || Newer(c[1], c[0]) {
			t.Errorf("%q and %q are in an order", c[0], c[1])
		}
	}
}
