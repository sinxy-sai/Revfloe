package vcs

import (
	"container/heap"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type identity struct {
	name, email string
	date        time.Time
}

func parseIdentity(raw string) identity {
	name, rest, _ := strings.Cut(raw, " <")
	mail, when, _ := strings.Cut(rest, "> ")
	stamp, tz, _ := strings.Cut(when, " ")
	sec, _ := strconv.ParseInt(stamp, 10, 64)
	date := time.Unix(sec, 0).UTC()
	if z, e := time.Parse("-0700", tz); e == nil {
		date = date.In(z.Location())
	}
	return identity{name, mail, date}
}

type revision struct {
	id       string
	c        commit
	stamp    int64
	side     string
	order    int
	priority int
	paths    []string
}
type revQueue []*revision

func (q revQueue) Len() int { return len(q) }
func (q revQueue) Less(i, j int) bool {
	if q[i].priority != q[j].priority {
		return q[i].priority > q[j].priority
	}
	if q[i].stamp == q[j].stamp {
		return q[i].order < q[j].order
	}
	return q[i].stamp > q[j].stamp
}
func (q revQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *revQueue) Push(v any)   { *q = append(*q, v.(*revision)) }
func (q *revQueue) Pop() any     { i := len(*q) - 1; v := (*q)[i]; *q = (*q)[:i]; return v }

func (r *repo) revPair(expr string) (string, string, bool, error) {
	left, right, _ := strings.Cut(expr, "..")
	right, three := strings.CutPrefix(right, ".")
	if left == "" {
		left = "HEAD"
	}
	if right == "" {
		right = "HEAD"
	}
	a, err := r.commitID(left)
	if err != nil {
		return "", "", false, err
	}
	b, err := r.commitID(right)
	return a, b, three, err
}

func (r *repo) revSet(args []string, o options) (tips, exclude []string, left map[string]int, err error) {
	if o.has("--all") || o.has("--branches") || o.has("--tags") || o.has("--remotes") {
		refs, e := r.refs()
		if e != nil {
			err = e
			return
		}
		if o.has("--all") {
			_, id, e := r.head()
			if e != nil {
				err = e
				return
			}
			if id != "" {
				tips = append(tips, id)
			}
		}
		for _, name := range keys(refs) {
			if o.has("--all") || o.has("--branches") && strings.HasPrefix(name, "refs/heads/") || o.has("--tags") && strings.HasPrefix(name, "refs/tags/") || o.has("--remotes") && strings.HasPrefix(name, "refs/remotes/") {
				id, e := r.peel(refs[name], "commit")
				if e == nil {
					tips = append(tips, id)
				} else if !strings.HasPrefix(name, "refs/tags/") {
					err = e
					return
				}
			}
		}
	} else if len(args) == 0 {
		args = []string{"HEAD"}
	}
	inverted := false
	for _, s := range args {
		if s == "--not" {
			inverted = !inverted
			continue
		}
		s, neg := strings.CutPrefix(s, "^")
		include, omit := &tips, &exclude
		if neg != inverted {
			include, omit = omit, include
		}
		if strings.Contains(s, "..") {
			a, b, three, e := r.revPair(s)
			if e != nil {
				err = e
				return
			}
			if three {
				bases, e := r.bestBases([]string{a}, b)
				if e != nil {
					err = e
					return
				}
				left, err = r.ancestors(a)
				if err != nil {
					return
				}
				*include = append(*include, a, b)
				*omit = append(*omit, bases...)
			} else {
				*include = append(*include, b)
				*omit = append(*omit, a)
			}
		} else {
			id, e := r.commitID(s)
			if e != nil {
				err = e
				return
			}
			*include = append(*include, id)
		}
	}
	return
}
func walkParents(c commit, o options) []string {
	if o.has("--no-walk") {
		return nil
	}
	if o.has("--first-parent") && len(c.parents) > 0 {
		return c.parents[:1]
	}
	return c.parents
}

// Discover the DAG once, counting children. Only queue a parent after its
// last selected child, even when a commit has a skewed timestamp.
func (r *repo) walkHistory(args []string, o options) ([]revision, error) {
	var paths []string
	if o.has("--") {
		i, _ := strconv.Atoi(o["--"])
		if i < 0 || i > len(args) {
			return nil, errors.New("invalid revision arguments")
		}
		for _, p := range args[i:] {
			rel, e := r.relative(p)
			if e != nil {
				return nil, e
			}
			paths = append(paths, r.pathKey(rel))
		}
		args = args[:i]
	}
	if o.has("--follow") && len(paths) != 1 {
		return nil, errors.New("--follow requires one path")
	}
	tips, exclude, left, e := r.revSet(args, o)
	if e != nil {
		return nil, e
	}
	banned := map[string]bool{}
	for _, id := range exclude {
		set, e := r.ancestors(id)
		if e != nil {
			return nil, e
		}
		for x := range set {
			banned[x] = true
		}
	}
	if o.has("--left-only") && o.has("--right-only") || o.has("--cherry-pick") && o.has("--cherry-mark") {
		return nil, errors.New("incompatible history options")
	}
	compare := o.has("--cherry-mark") || o.has("--cherry-pick")
	if (compare || o.has("--left-only") || o.has("--right-only")) && left == nil {
		return nil, errors.New("specify a symmetric range A...B")
	}
	// A bounded, unfiltered query on a single chain needs no older objects.
	bound, _ := strconv.Atoi(o.get("-n", o.get("--max-count", "-1")))
	if len(tips) != 1 || len(paths) > 0 || compare {
		bound = -1
	}
	for _, k := range []string{"--author", "--committer", "--grep", "--merges", "--no-merges", "--skip", "--after", "--before", "--until", "--since", "-S", "-G"} {
		if o.has(k) {
			bound = -1
		}
	}
	nodes := map[string]*revision{}
	children := map[string]int{}
	for len(tips) > 0 {
		id := tips[0]
		tips = tips[1:]
		if nodes[id] != nil || banned[id] {
			continue
		}
		c, e := r.getCommit(id)
		if e != nil {
			return nil, e
		}
		v := &revision{id: id, c: c, stamp: parseIdentity(c.committer).date.Unix(), order: len(nodes)}
		if o.has("--left-right") || compare || o.has("--left-only") || o.has("--right-only") {
			if _, ok := left[id]; ok {
				v.side = "<"
			} else {
				v.side = ">"
			}
		}
		nodes[id] = v
		if bound > 0 && len(nodes) >= bound {
			break
		}
		if len(walkParents(c, o)) > 1 {
			bound = -1
		}
		for _, p := range walkParents(c, o) {
			if !banned[p] {
				children[p]++
				tips = append(tips, p)
			}
		}
	}
	equivalent := map[string]bool{}
	if compare {
		equivalent, e = r.patchEquivalence(nodes)
		if e != nil {
			return nil, e
		}
	}
	var q revQueue
	for id, v := range nodes {
		if children[id] == 0 {
			heap.Push(&q, v)
		}
	}
	limit, e := strconv.Atoi(o.get("-n", o.get("--max-count", "-1")))
	if e != nil || limit < -1 {
		return nil, errors.New("invalid count")
	}
	skip, e := strconv.Atoi(o.get("--skip", "0"))
	if e != nil || skip < 0 {
		return nil, errors.New("invalid skip")
	}
	since, until := int64(-1<<63), int64(1<<63-1)
	now := time.Now()
	if s := o.get("--since", o["--after"]); s != "" {
		since, e = logTime(s, now)
		if e != nil {
			return nil, e
		}
	}
	if s := o.get("--until", o["--before"]); s != "" {
		until, e = logTime(s, now)
		if e != nil {
			return nil, e
		}
	}
	regex := map[string]*regexp.Regexp{}
	for _, key := range []string{"--author", "--committer", "--grep", "-G"} {
		if s, ok := o[key]; ok {
			if o.has("-i") || o.has("--regexp-ignore-case") {
				s = "(?i)" + s
			}
			regex[key], e = regexp.Compile(s)
			if e != nil {
				return nil, e
			}
		}
	}
	if o.has("-S") && o["-S"] == "" {
		return nil, errors.New("empty search string")
	}
	matches := func(k, v string) bool { return regex[k] == nil || regex[k].MatchString(v) }
	priority := 0
	var result []revision
	for len(q) > 0 && limit != 0 {
		v := heap.Pop(&q).(*revision)
		c := v.c
		for _, p := range walkParents(c, o) {
			children[p]--
			if children[p] == 0 {
				if o.has("--topo-order") || o.has("--graph") {
					priority++
					nodes[p].priority = priority
				}
				heap.Push(&q, nodes[p])
			}
		}
		if o.has("--left-only") && v.side != "<" || o.has("--right-only") && v.side != ">" || o.has("--cherry-pick") && equivalent[v.id] {
			continue
		}
		if o.has("--cherry-mark") && equivalent[v.id] {
			v.side = "="
		} else if !o.has("--left-right") {
			v.side = ""
			if o.has("--cherry-mark") {
				v.side = "+"
			}
		}
		include := v.stamp >= since && v.stamp <= until && (!o.has("--merges") || len(c.parents) > 1) && (!o.has("--no-merges") || len(c.parents) < 2) && matches("--author", c.author) && matches("--committer", c.committer) && matches("--grep", c.message) != (o.has("--invert-grep") && o.has("--grep"))
		if !include && !o.has("--follow") {
			continue
		}
		if len(paths) > 0 || o.has("-S") || o.has("-G") {
			if len(paths) == 1 && len(c.parents) <= 1 && !o.has("--follow") && !o.has("-G") && !o.has("-S") && r.bloomExcludes(v.id, paths[0]) {
				continue
			}
			v.paths = slices.Clone(paths)
			changed, e := r.pickChanges(c, paths, o, regex["-G"])
			if e != nil {
				return nil, e
			}
			if !changed || !include {
				continue
			}
			if o.has("--follow") && paths[0] != v.paths[0] {
				v.paths = append(v.paths, paths[0])
			}
		}
		if skip > 0 {
			skip--
			continue
		}
		result = append(result, *v)
		limit--
	}
	if o.has("--reverse") {
		slices.Reverse(result)
	}
	return result, nil
}
func (r *repo) blobText(e entry) (string, error) {
	if e.id == "" {
		return "", nil
	}
	if e.mode == 0160000 {
		return string(gitlinkText(e)), nil
	}
	b, err := r.read(e.id)
	return string(b.data), err
}
func (r *repo) pickChanges(c commit, paths []string, o options, re *regexp.Regexp) (bool, error) {
	before, e := r.files(firstParent(c))
	if e != nil {
		return false, e
	}
	after, e := r.files(c.tree)
	if e != nil {
		return false, e
	}
	if o.has("--follow") || o.has("-S") || re != nil {
		threshold, e := r.renameThreshold("diff", o)
		if e != nil {
			return false, e
		}
		moves, e := r.renames(before, after, threshold, "diff")
		if e != nil {
			return false, e
		}
		for src, m := range moves {
			if o.has("--follow") && r.pathKey(m.to) == paths[0] {
				paths[0] = r.pathKey(src)
				after[src] = after[m.to]
				if re == nil && !o.has("-S") {
					return true, nil
				}
				delete(after, m.to)
				continue
			}
			if len(paths) == 0 {
				before[m.to] = before[src]
				delete(before, src)
			}
		}
	}
	for _, p := range affectedPaths(before, after, nil) {
		key := r.pathKey(p)
		match := len(paths) == 0
		for _, x := range paths {
			glob, _ := path.Match(x, key)
			if x == "" || x == key || glob || strings.HasPrefix(key, x+"/") {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		if re == nil && !o.has("-S") {
			return true, nil
		}
		a, e := r.blobText(before[p])
		if e != nil {
			return false, e
		}
		b, e := r.blobText(after[p])
		if e != nil {
			return false, e
		}
		if needle := o["-S"]; needle != "" && strings.Count(a, needle) != strings.Count(b, needle) {
			return true, nil
		}
		if re != nil {
			old := lines([]byte(a))
			for _, edit := range shortest(old, lines([]byte(b))) {
				for _, part := range [][]string{old[edit.start:edit.end], edit.replacement} {
					for _, l := range part {
						if re.MatchString(strings.TrimSuffix(l, "\n")) {
							return true, nil
						}
					}
				}
			}
		}
	}
	return false, nil
}
func (r *repo) rangeIDs(args []string, reverse bool) ([]string, error) {
	o := options{}
	if reverse {
		o["--reverse"] = ""
	}
	list, e := r.walkHistory(args, o)
	if e != nil {
		return nil, e
	}
	var ids []string
	for _, v := range list {
		ids = append(ids, v.id)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("empty revision range")
	}
	return ids, nil
}
