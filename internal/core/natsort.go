package core

import "strings"

// NaturalLess orders page and chapter names the way a reader expects: digit
// runs compare as numbers, everything else compares case-insensitively as text.
// So ch9 comes before ch10, and 002.png before 010.png.
//
// It reproduces the ordering of the original Python implementation,
// `re.split(r"(\d+)", s)` with digit runs converted to ints, with one addition:
// when two names are equivalent under those rules (differing only in zero
// padding or letter case) it falls back to a byte comparison. That makes the
// order total, so page order never depends on the order the filesystem happened
// to hand us the names in.
func NaturalLess(a, b string) bool {
	if a == b {
		return false
	}
	sa, sb := natSegments(a), natSegments(b)

	for i := 0; i < len(sa) && i < len(sb); i++ {
		// Segments alternate: even indices are text, odd indices are digit runs.
		if i%2 == 1 {
			if c := compareNumeric(sa[i], sb[i]); c != 0 {
				return c < 0
			}
			continue
		}
		if c := strings.Compare(strings.ToLower(sa[i]), strings.ToLower(sb[i])); c != 0 {
			return c < 0
		}
	}
	if len(sa) != len(sb) {
		return len(sa) < len(sb)
	}
	// Equivalent under the natural rules; break the tie deterministically.
	return a < b
}

// natSegments splits s into alternating text and digit runs, always starting
// and ending with a (possibly empty) text segment — matching the shape that
// Python's re.split with a capturing group produces.
func natSegments(s string) []string {
	segs := make([]string, 0, 8)
	i := 0
	for {
		j := i
		for j < len(s) && !isASCIIDigit(s[j]) {
			j++
		}
		segs = append(segs, s[i:j])
		if j == len(s) {
			return segs
		}
		k := j
		for k < len(s) && isASCIIDigit(s[k]) {
			k++
		}
		segs = append(segs, s[j:k])
		if k == len(s) {
			return append(segs, "")
		}
		i = k
	}
}

// compareNumeric compares two digit runs by value, without parsing them into a
// fixed-width integer — release naming occasionally carries numbers far longer
// than an int64 can hold, and wrapping would silently misorder pages.
func compareNumeric(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }
