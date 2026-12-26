package vcs

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

type rename struct {
	from, to string
	score    int
}

func (r *repo) renameThreshold(section string, opt options) (int, error) {
	v := strings.ToLower(r.setting(section, "renames"))
	if v == "" && section != "diff" {
		v = strings.ToLower(r.setting("diff", "renames"))
	}
	if opt.has("--no-renames") {
		return 0, nil
	}
	if value, ok := opt["--find-renames"]; ok {
		if value == "" {
			return 50, nil
		}
		// Git reads an unsuffixed digit string as a decimal fraction.
		digits := strings.TrimSuffix(value, "%")
		if digits == "" || strings.Trim(digits, "0123456789") != "" {
			return 0, errors.New("expected rename similarity between 1% and 100%")
		}
		if value == digits {
			digits = (digits + "00")[:2]
		}
		n, err := strconv.Atoi(digits)
		if err != nil || n < 1 || n > 100 {
			return 0, errors.New("expected rename similarity between 1% and 100%")
		}
		return n, nil
	}
	switch v {
	case "false", "off", "0", "no":
		return 0, nil
	}
	return 50, nil
}

// Count matching bytes in newline- or 64-byte-delimited spans. Repetition
// is limited by the smaller multiplicity, so copies never score above 100%.
type spanSet struct {
	size  int
	spans map[string]int
}

func fingerprint(data []byte) spanSet {
	s := spanSet{len(data), map[string]int{}}
	start := 0
	for i, c := range data {
		if c == '\n' || i+1-start == 64 || i+1 == len(data) {
			s.spans[string(data[start:i+1])] += i + 1 - start
			start = i + 1
		}
	}
	return s
}

func similarity(a, b spanSet, minimum int) int {
	size := max(a.size, b.size)
	if size == 0 || min(a.size, b.size)*100 < size*minimum {
		return 0
	}
	if len(a.spans) > len(b.spans) {
		a, b = b, a
	}
	common := 0
	for p, n := range a.spans {
		common += min(n, b.spans[p])
	}
	return min(99, common*100/size)
}

func regular(e entry) bool { return e.mode == 0100644 || e.mode == 0100755 }

// Match exact IDs first, including binary files. Only the second pass
// needs blob contents and pairwise comparisons. Resolve ties predictably.
func (r *repo) renames(old, next snapshot, threshold int, section string) (map[string]rename, error) {
	result := map[string]rename{}
	if threshold == 0 {
		return result, nil
	}
	deleted, added := map[string]entry{}, map[string]entry{}
	byID := map[string][]string{}
	for p, e := range old {
		if next[p].id == "" {
			deleted[p] = e
		}
	}
	for p, e := range next {
		if old[p].id == "" {
			added[p] = e
		}
	}
	if len(deleted) == 0 || len(added) == 0 {
		return result, nil
	}
	for _, p := range keys(deleted) {
		id := deleted[p].id
		byID[id] = append(byID[id], p)
	}
	take := func(m rename) { result[m.from] = m; delete(deleted, m.from); delete(added, m.to) }
	for _, to := range keys(added) {
		e := added[to]
		candidates := byID[e.id]
		best := -1
		for i, from := range candidates {
			src := deleted[from]
			if src.mode != e.mode && !(regular(src) && regular(e)) {
				continue
			}
			if best < 0 {
				best = i
			}
			if path.Base(from) == path.Base(to) {
				best = i
				break
			}
			if i >= 99 {
				break
			}
		}
		if best >= 0 {
			take(rename{candidates[best], to, 100})
			candidates[best] = candidates[0]
			byID[e.id] = candidates[1:]
		}
	}
	if threshold >= 100 || len(deleted) == 0 || len(added) == 0 {
		return result, nil
	}
	limit := 500
	raw := r.setting(section, "renamelimit")
	if raw == "" {
		raw = r.setting("diff", "renamelimit")
	}
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		limit = min(n, 1000)
	}
	if len(deleted) > limit*limit/len(added) {
		return result, nil
	}
	// Bound both retained signature data and the total work spent comparing
	// spans. Over budget, prefer explicit delete/add over a speculative move.
	const maxBytes = 16 << 20
	bytes, work := 0, 0
	cache := map[string]spanSet{}
	load := func(e entry) (spanSet, error) {
		if s, ok := cache[e.id]; ok {
			return s, nil
		}
		o, err := r.read(e.id)
		if err != nil {
			return spanSet{}, err
		}
		if o.kind != "blob" || len(o.data) > maxBytes-bytes {
			cache[e.id] = spanSet{}
			return spanSet{}, nil
		}
		bytes += len(o.data)
		s := fingerprint(o.data)
		cache[e.id] = s
		return s, nil
	}
	var options []rename
	targets := keys(added)
	for _, p := range keys(deleted) {
		if !regular(deleted[p]) {
			continue
		}
		a, err := load(deleted[p])
		if err != nil {
			return nil, err
		}
		if a.size == 0 {
			continue
		}
		for _, q := range targets {
			if !regular(added[q]) {
				continue
			}
			b, err := load(added[q])
			if err != nil {
				return nil, err
			}
			work += min(len(a.spans), len(b.spans))
			if work > 16<<20 {
				return result, nil
			}
			if score := similarity(a, b, threshold); score >= threshold {
				options = append(options, rename{p, q, score})
			}
		}
	}
	sort.SliceStable(options, func(i, j int) bool {
		a, b := options[i], options[j]
		if a.score != b.score {
			return a.score > b.score
		}
		return path.Base(a.from) == path.Base(a.to) && path.Base(b.from) != path.Base(b.to)
	})
	for _, m := range options {
		if deleted[m.from].id != "" && added[m.to].id != "" {
			take(m)
		}
	}
	return result, nil
}

// A clean tracked file can be moved without a window where only one of
// the worktree and the index reflects the operation.
func (r *repo) moveFile(src, dst string) error {
	from, err := r.relative(src)
	if err != nil {
		return err
	}
	to, err := r.relative(dst)
	if err != nil {
		return err
	}
	if isDir(r.work(to)) {
		to = path.Join(to, path.Base(from))
	}
	if err = r.checkPath(to); err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	rec := idx.normal(from)
	if !regular(rec.entry) || rec.skip || rec.intent || rec.assume {
		return fmt.Errorf("expected a tracked regular file: %s", src)
	}
	if idx.entries[to] != nil || exists(r.work(to)) {
		return errors.New("destination already exists")
	}
	sparse, err := r.sparseRules()
	if err != nil {
		return err
	}
	if sparse.excluded(to) {
		return errors.New("destination outside sparse checkout")
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	if _, err = r.watch(from, true); err != nil {
		return err
	}
	disk, err := r.disk(from, rec.entry)
	if err != nil {
		return err
	}
	if disk != rec.entry {
		return errors.New("stage changes before moving the file")
	}
	delete(idx.entries, from)
	idx.entries[to] = []record{{entry: rec.entry}}
	return r.applyFiles(snapshot{from: rec.entry}, snapshot{to: rec.entry}, idx.attrSource(), map[string]bool{from: true, to: true}, func() error { return r.saveIndex(idx) })
}
