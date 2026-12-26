package vcs

import (
	"slices"
	"strings"
)

// A change replaces the half-open range [start,end) of the common ancestor.
// Both sides use the same coordinates even when one of them inserted lines.
type lineEdit struct {
	start, end  int
	replacement []string
}

func lineEdits(base, side []string) []lineEdit {
	offset := 0
	for len(base) > 0 && len(side) > 0 && base[0] == side[0] {
		offset++
		base, side = base[1:], side[1:]
	}
	for len(base) > 0 && len(side) > 0 && base[len(base)-1] == side[len(side)-1] {
		base, side = base[:len(base)-1], side[:len(side)-1]
	}
	n, m := len(base), len(side)
	if n == 0 && m == 0 {
		return nil
	}
	// Bound LCS memory to 8 MiB. Treat a large unmatched region as one
	// replacement, which may cause a conflict but never drops an edit.
	const cells = 4 << 20
	if n == 0 || m == 0 || n+1 > cells/(m+1) {
		return []lineEdit{{offset, offset + n, side}}
	}
	width := m + 1
	lcs := make([]uint16, (n+1)*width)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			pos := i*width + j
			if base[i] == side[j] {
				lcs[pos] = lcs[pos+width+1] + 1
			} else {
				lcs[pos] = max(lcs[pos+width], lcs[pos+1])
			}
		}
	}
	var edits []lineEdit
	for i, j := 0, 0; i < n || j < m; {
		if i < n && j < m && base[i] == side[j] {
			i++
			j++
			continue
		}
		start, left := i, j
		for (i < n || j < m) && !(i < n && j < m && base[i] == side[j]) {
			pos := i*width + j
			if j == m || i < n && lcs[pos+width] >= lcs[pos+1] {
				i++
			} else {
				j++
			}
		}
		edits = append(edits, lineEdit{offset + start, offset + i, side[left:j]})
	}
	return edits
}

func mergeLines(base, ours, theirs []byte) ([]byte, bool) {
	common := lines(base)
	a, b := lineEdits(common, lines(ours)), lineEdits(common, lines(theirs))
	var result strings.Builder
	write := func(ll []string) {
		for _, s := range ll {
			result.WriteString(s)
		}
	}
	pos := 0
	for len(a) > 0 || len(b) > 0 {
		if len(a) == 0 || len(b) > 0 && b[0].start < a[0].start {
			a, b = b, a
		}
		x := a[0]
		a = a[1:]
		if len(b) > 0 {
			y := b[0]
			if x.start == y.start && x.end == y.end && slices.Equal(x.replacement, y.replacement) {
				b = b[1:]
			} else if y.start < x.end || y.start == x.start {
				return nil, false
			}
		}
		write(common[pos:x.start])
		write(x.replacement)
		pos = x.end
	}
	write(common[pos:])
	return []byte(result.String()), true
}
