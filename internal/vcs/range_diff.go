package vcs

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
)

type seriesPatch struct {
	rev     revision
	key     string
	content [sha256.Size]byte
}

// Retain only fingerprints while matching. Materialize a patch again only
// for changed pairs that need a displayed interdiff.
func (r *repo) seriesDiff(rev revision) ([]byte, error) {
	a, err := r.files(firstParent(rev.c))
	if err != nil {
		return nil, err
	}
	b, err := r.files(rev.c.tree)
	if err != nil {
		return nil, err
	}
	var patch bytes.Buffer
	err = r.diffTrees(&patch, options{"--binary": "", "--no-renames": ""}, a, b, nil, nil)
	return patch.Bytes(), err
}

func (r *repo) readSeries(expr string) ([]seriesPatch, error) {
	if !strings.Contains(expr, "..") {
		return nil, errors.New("expected a revision range")
	}
	revs, err := r.walkHistory([]string{expr}, options{"--no-merges": "", "--reverse": ""})
	if err != nil {
		return nil, err
	}
	var result []seriesPatch
	for _, rev := range revs {
		patch, e := r.seriesDiff(rev)
		if e != nil {
			return nil, e
		}
		var digest bytes.Buffer
		if e = patchIDs(bytes.NewReader(patch), options{"--stable": ""}, &digest); e != nil {
			return nil, e
		}
		result = append(result, seriesPatch{rev, digest.String(), sha256.Sum256(patch)})
	}
	return result, nil
}
func (r *repo) rangeDiff(a []string, o options, w io.Writer) error {
	switch len(a) {
	case 1:
		x, y, ok := strings.Cut(a[0], "...")
		if !ok {
			return errors.New("expected two ranges or a symmetric difference")
		}
		a = []string{y + ".." + x, x + ".." + y}
	case 3:
		a = []string{a[0] + ".." + a[1], a[0] + ".." + a[2]}
	case 2:
	default:
		return errors.New("expected ranges")
	}
	left, e := r.readSeries(a[0])
	if e != nil {
		return e
	}
	right, e := r.readSeries(a[1])
	if e != nil {
		return e
	}
	pairs := map[int]int{}
	used := make([]bool, len(left))
	// FIFO queues give duplicate subjects or patches stable left-to-right
	// matches, in linear time for each of the three passes.
	for _, key := range []func(seriesPatch) string{
		func(p seriesPatch) string { return p.rev.id },
		func(p seriesPatch) string { return p.key },
		func(p seriesPatch) string { return subjectLine(p.rev.c) },
	} {
		queues := make(map[string][]int, len(left))
		for i, v := range left {
			if !used[i] {
				if k := key(v); k != "" {
					queues[k] = append(queues[k], i)
				}
			}
		}
		for j, v := range right {
			if _, found := pairs[j]; found {
				continue
			}
			k := key(v)
			if q := queues[k]; len(q) > 0 {
				pairs[j], used[q[0]], queues[k] = q[0], true, q[1:]
			}
		}
	}
	for i, p := range left {
		if !used[i] {
			fmt.Fprintf(w, "%d:  %.7s < -:  ------- %s\n", i+1, p.rev.id, subjectLine(p.rev.c))
		}
	}
	for j, p := range right {
		i, ok := pairs[j]
		if !ok {
			fmt.Fprintf(w, "-:  ------- > %d:  %.7s %s\n", j+1, p.rev.id, subjectLine(p.rev.c))
			continue
		}
		v := left[i]
		mark := "="
		if v.content != p.content || v.rev.c.message != p.rev.c.message || v.rev.c.author != p.rev.c.author {
			mark = "!"
		}
		fmt.Fprintf(w, "%d:  %.7s %s %d:  %.7s %s\n", i+1, v.rev.id, mark, j+1, p.rev.id, subjectLine(p.rev.c))
		if mark == "!" && !o.has("--no-patch") && !o.has("-s") {
			old, e := r.seriesDiff(v.rev)
			if e != nil {
				return e
			}
			next, e := r.seriesDiff(p.rev)
			if e != nil {
				return e
			}
			before := lines(append([]byte(v.rev.c.message+"\n"), old...))
			after := lines(append([]byte(p.rev.c.message+"\n"), next...))
			for _, h := range hunks(len(before), shortest(before, after), 3) {
				h.print(w, before, nil)
			}
		}
	}
	return nil
}
