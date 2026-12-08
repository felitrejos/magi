// Package semver reads and compares the major.minor.patch versions that
// magi and the agents it runs report.
package semver

import (
	"strconv"
	"strings"
)

// Version is a major.minor.patch version.
type Version [3]int

// Parse reads the version that starts text, such as "2.1.300" in
// "2.1.300 (Claude Code)". It reports false when text doesn't start with
// one, as with a dev build's "dev".
func Parse(text string) (Version, bool) {
	var v Version
	words := strings.Fields(text)
	if len(words) == 0 {
		return v, false
	}
	parts := strings.SplitN(words[0], ".", 3)
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// Compare returns a negative number when a is older than b, zero when they
// are the same, and a positive number when a is newer.
func Compare(a, b Version) int {
	for i := range a {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	return 0
}

// Older reports whether installed is older than current. It reports false
// when either isn't a version.
func Older(installed, current string) bool {
	there, ok := Parse(installed)
	here, ours := Parse(current)
	return ok && ours && Compare(there, here) < 0
}
