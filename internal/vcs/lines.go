package vcs

import (
	"slices"
	"sort"
	"strings"
)

// A change replaces the half-open range [start,end) of the common ancestor.
// Both sides use the same coordinates even when one of them inserted lines.
type lineEdit struct {
	start, end  int
	replacement []string
}

func lineEdits(base, side []string) []lineEdit { return regionEdits(base, side, true) }
func regionEdits(base, side []string, anchor bool) []lineEdit {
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
	// Limit the LCS table to 8 MiB. Recurse through unique anchors once.
	const cells = 4 << 20
	if n == 0 || m == 0 || n+1 > cells/(m+1) {
		if anchor && n > 0 && m > 0 && n+m <= 500000 {
			return anchoredEdits(base, side, offset)
		}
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

// Large regions can still have many unambiguous anchors. Use an increasing
// subsequence of lines unique to both versions, then diff the gaps.
func anchoredEdits(base, side []string, offset int) []lineEdit {
	unique := func(lines []string) map[string]int {
		m := map[string]int{}
		for i, s := range lines {
			if m[s] == 0 {
				m[s] = i + 1
			} else {
				m[s] = -1
			}
		}
		return m
	}
	left, right := unique(base), unique(side)
	var ends []int
	prev := make([]int, len(base))
	for i, s := range base {
		if left[s] < 1 || right[s] < 1 {
			continue
		}
		pos := sort.Search(len(ends), func(j int) bool { return right[base[ends[j]]] >= right[s] })
		prev[i] = -1
		if pos > 0 {
			prev[i] = ends[pos-1]
		}
		if pos < len(ends) {
			ends[pos] = i
		} else {
			ends = append(ends, i)
		}
	}
	if len(ends) == 0 {
		return []lineEdit{{offset, offset + len(base), side}}
	}
	anchors := []int{}
	for p := ends[len(ends)-1]; p != -1; p = prev[p] {
		anchors = append(anchors, p)
	}
	slices.Reverse(anchors)
	a, b := 0, 0
	var result []lineEdit
	for _, i := range append(anchors, len(base)) {
		j := len(side)
		if i < len(base) {
			j = right[base[i]] - 1
		}
		for _, edit := range regionEdits(base[a:i], side[b:j], false) {
			edit.start += offset + a
			edit.end += offset + a
			result = append(result, edit)
		}
		a, b = i+1, j+1
	}
	return result
}

type mergeTextOptions struct {
	ours, base, theirs, style, favor string
	width                            int
}

func (o mergeTextOptions) markers(ancestor, left, right []string) string {
	var out strings.Builder
	width := o.width
	if width <= 0 {
		width = 7
	}
	section := func(ch, label string, content []string) {
		out.WriteString(strings.Repeat(ch, width))
		if label != "" {
			out.WriteString(" " + label)
		}
		out.WriteByte('\n')
		for _, s := range content {
			out.WriteString(s)
		}
		if len(content) > 0 && !strings.HasSuffix(content[len(content)-1], "\n") {
			out.WriteByte('\n')
		}
	}
	if o.style == "union" {
		a, b := strings.Join(left, ""), strings.Join(right, "")
		if a != "" && b != "" && !strings.HasSuffix(a, "\n") {
			a += "\n"
		}
		return a + b
	}
	var tail []string
	if o.style != "diff3" {
		for len(left) > 0 && len(right) > 0 && left[0] == right[0] {
			out.WriteString(left[0])
			left, right = left[1:], right[1:]
		}
		for len(left) > 0 && len(right) > 0 && left[len(left)-1] == right[len(right)-1] {
			tail = append(tail, left[len(left)-1])
			left, right = left[:len(left)-1], right[:len(right)-1]
		}
	}
	section("<", o.ours, left)
	if o.style == "diff3" || o.style == "zdiff3" {
		section("|", o.base, ancestor)
	}
	section("=", "", right)
	section(">", o.theirs, nil)
	for i := len(tail) - 1; i >= 0; i-- {
		out.WriteString(tail[i])
	}
	return out.String()
}

// Edits form connected groups in ancestor coordinates. Emit independent
// changes directly and mark only conflicting groups, preserving both sides'
// other edits and all untouched text, including a missing final newline.
func mergeText(base, ours, theirs []byte, opt mergeTextOptions) ([]byte, bool) {
	common := lines(base)
	edits := [2][]lineEdit{lineEdits(common, lines(ours)), lineEdits(common, lines(theirs))}
	var out strings.Builder
	write := func(rows []string) {
		for _, s := range rows {
			out.WriteString(s)
		}
	}
	clean, pos := true, 0
	for len(edits[0])+len(edits[1]) > 0 {
		first := 0
		if len(edits[0]) == 0 || len(edits[1]) != 0 && edits[1][0].start < edits[0][0].start {
			first = 1
		}
		change := edits[first][0]
		start, end := change.start, change.end
		write(common[pos:start])
		other := edits[1-first]
		if len(other) == 0 || other[0].start > start && other[0].start >= end {
			write(change.replacement)
			edits[first] = edits[first][1:]
			pos = end
			continue
		}
		var pieces [2][]string
		cursors := [2]int{start, start}
		for {
			more := false
			for side, list := range edits {
				for len(list) != 0 && (list[0].start == start || list[0].start < end) {
					e := list[0]
					pieces[side] = append(pieces[side], common[cursors[side]:e.start]...)
					pieces[side] = append(pieces[side], e.replacement...)
					cursors[side] = e.end
					end = max(end, e.end)
					more = true
					list = list[1:]
				}
				edits[side] = list
			}
			if !more {
				break
			}
		}
		for side := range pieces {
			pieces[side] = append(pieces[side], common[cursors[side]:end]...)
		}
		a, b := pieces[0], pieces[1]
		switch {
		case slices.Equal(a, b) || slices.Equal(b, common[start:end]):
			write(a)
		case slices.Equal(a, common[start:end]):
			write(b)
		case opt.favor == "ours":
			write(a)
		case opt.favor == "theirs":
			write(b)
		default:
			out.WriteString(opt.markers(common[start:end], a, b))
			if opt.style != "union" {
				clean = false
			}
		}
		pos = end
	}
	write(common[pos:])
	return []byte(out.String()), clean
}

func mergeLines(base, ours, theirs []byte) ([]byte, bool) {
	merged, ok := mergeText(base, ours, theirs, mergeTextOptions{})
	if !ok {
		return nil, false
	}
	return merged, true
}
