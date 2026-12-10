package npm

import (
	"strings"
	"unicode"
)

// compareLocations orders install locations as npm's resolver takes them:
// shallower first, then in locale order.
func compareLocations(a, b string) int {
	if da, db := depth(a), depth(b); da != db {
		return da - db
	}
	return localeCompare(a, b)
}

func depth(loc string) int {
	if loc == "" {
		return 0
	}
	return strings.Count(loc, "node_modules/")
}

// punctuation lists ASCII punctuation in the order of the Unicode collation
// (CLDR root, which "en" uses): all of it sorts before digits, and digits
// before letters. npm compares with localeCompare(a, b, "en"), which orders
// "@scope" before letters and "_" before "-", unlike byte order.
const punctuation = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

// collationRank ranks a character at the primary level: case is ignored.
func collationRank(r rune) int {
	if i := strings.IndexRune(punctuation, r); i >= 0 {
		return i
	}
	switch {
	case r >= '0' && r <= '9':
		return 100 + int(r-'0')
	case r < unicode.MaxASCII && unicode.IsLetter(r):
		return 200 + int(unicode.ToLower(r)-'a')
	}
	return 1000 + int(r)
}

// localeCompare approximates JavaScript's a.localeCompare(b, "en") for the
// ASCII names and paths npm deals with: primary differences first, then
// lower case before upper case.
func localeCompare(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < len(ra) && i < len(rb); i++ {
		if d := collationRank(ra[i]) - collationRank(rb[i]); d != 0 {
			return d
		}
	}
	if len(ra) != len(rb) {
		return len(ra) - len(rb)
	}
	for i := range ra {
		la, lb := unicode.IsLower(ra[i]), unicode.IsLower(rb[i])
		if la != lb {
			if la {
				return -1
			}
			return 1
		}
	}
	return 0
}
