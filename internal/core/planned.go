package core

import "regexp"

// tenses turn the words for a change packing made into words for one it will make.
var tenses = []struct {
	made *regexp.Regexp
	make string
}{
	{regexp.MustCompile(`^added `), "adds "},
	{regexp.MustCompile(`^left `), "leaves "},
	{regexp.MustCompile(`^marked `), "marks "},
	{regexp.MustCompile(`^offered `), "offers "},
	{regexp.MustCompile(`^signed with `), "signs it with "},
	{regexp.MustCompile(`^(minimum|target) SDK (\d+) raised to (\d+)`), "raises the $1 SDK from $2 to $3"},
}

// Planned are the changes of a pack (PackResult.Changes) as what packing does, not as
// what it did. A change in words of its own is said as it is.
func Planned(changes []string) []string {
	var out []string
	for _, c := range changes {
		for _, t := range tenses {
			c = t.made.ReplaceAllString(c, t.make)
		}
		out = append(out, c)
	}
	return out
}
