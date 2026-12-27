package vcs

import (
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
)

func subjectLine(c commit) string { return strings.TrimSpace(strings.SplitN(c.message, "\n", 2)[0]) }
func (r *repo) describe(a []string, o options, w io.Writer) error {
	if len(a) > 0 && o.has("--dirty") {
		return errors.New("--dirty requires the worktree HEAD")
	}
	if len(a) == 0 {
		a = []string{"HEAD"}
	}
	n, err := strconv.Atoi(o.get("--abbrev", "7"))
	if err != nil || n < 0 || n > 2*r.hashSize() || n == 0 && o.has("--long") {
		return errors.New("invalid abbreviation")
	}
	if n > 0 && n < 4 {
		n = 4
	}
	refs, err := r.refs()
	if err != nil {
		return err
	}
	type candidate struct {
		name, id  string
		annotated bool
		stamp     int64
	}
	var names []candidate
	for _, ref := range keys(refs) {
		tag := strings.HasPrefix(ref, "refs/tags/")
		if !tag && !o.has("--all") {
			continue
		}
		name := strings.TrimPrefix(ref, "refs/tags/")
		if o.has("--match") {
			if ok, _ := path.Match(o["--match"], name); !ok {
				continue
			}
		}
		if ok, _ := path.Match(o["--exclude"], name); ok {
			continue
		}
		raw, e := r.read(refs[ref])
		if e != nil {
			return e
		}
		ann := raw.kind == "tag"
		if !ann && !o.has("--tags") && !o.has("--all") {
			continue
		}
		id, e := r.peel(refs[ref], "commit")
		if e != nil {
			continue
		}
		if o.has("--all") {
			name = strings.TrimPrefix(ref, "refs/")
		}
		var stamp int64
		if ann {
			for _, l := range strings.Split(string(raw.data), "\n") {
				if strings.HasPrefix(l, "tagger ") {
					stamp = parseIdentity(l[7:]).date.Unix()
					break
				}
			}
		}
		names = append(names, candidate{name, id, ann, stamp})
	}
	for _, rev := range a {
		tip, e := r.commitID(rev)
		if e != nil {
			return e
		}
		var best candidate
		dist := -1
		var reachable map[string]int
		first := map[string]int{}
		if o.has("--first-parent") {
			for id := tip; id != "" && !r.shallow[id]; {
				if _, seen := first[id]; seen {
					break
				}
				first[id] = len(first)
				c, e := r.getCommit(id)
				if e != nil {
					return e
				}
				id = firstParent(c)
			}
		}
		for _, tag := range names {
			d := 0
			if tag.id != tip {
				if o.has("--exact-match") || dist == 0 {
					continue
				}
				if o.has("--first-parent") {
					var found bool
					d, found = first[tag.id]
					if !found {
						continue
					}
				} else {
					if reachable == nil {
						reachable, e = r.ancestors(tip)
						if e != nil {
							return e
						}
					}
					if _, ok := reachable[tag.id]; !ok {
						continue
					}
					older, e := r.ancestors(tag.id)
					if e != nil {
						return e
					}
					d = len(reachable) - len(older)
				}
			}
			if dist < 0 || d < dist || d == dist && (tag.annotated && !best.annotated || tag.annotated == best.annotated && tag.stamp > best.stamp) {
				dist = d
				best = tag
			}
		}
		label := best.name
		if dist < 0 {
			if !o.has("--always") {
				return fmt.Errorf("no name describes %s", tip)
			}
			label = tip[:max(4, n)]
		} else if n != 0 && (dist > 0 || o.has("--long")) {
			label += fmt.Sprintf("-%d-g%s", dist, tip[:n])
		}
		if o.has("--dirty") {
			var b strings.Builder
			if e = r.status(&b, options{"--short": "", "--untracked-files": "no"}); e != nil {
				return e
			}
			if b.Len() > 0 {
				suffix := o["--dirty"]
				if suffix == "" {
					suffix = "-dirty"
				}
				label += suffix
			}
		}
		fmt.Fprintln(w, label)
	}
	return nil
}
func (r *repo) shortlog(a []string, o options, w io.Writer) error {
	count := o.has("-n") || o.has("--numbered")
	delete(o, "-n")
	group := o.get("--group", "author")
	if o.has("-c") || o.has("--committer") {
		group = "committer"
		delete(o, "--committer")
	}
	if group != "author" && group != "committer" {
		return errors.New("expected author or committer")
	}
	revs, e := r.walkHistory(a, o)
	if e != nil {
		return e
	}
	groups := map[string][]string{}
	for _, v := range revs {
		raw := v.c.author
		if group == "committer" {
			raw = v.c.committer
		}
		p := parseIdentity(raw)
		key := p.name
		if o.has("-e") || o.has("--email") {
			key += " <" + p.email + ">"
		}
		groups[key] = append(groups[key], subjectLine(v.c))
	}
	names := keys(groups)
	if count {
		slices.SortStableFunc(names, func(a, b string) int { return len(groups[b]) - len(groups[a]) })
	}
	for _, name := range names {
		subjects := groups[name]
		if o.has("-s") || o.has("--summary") {
			fmt.Fprintf(w, "%6d\t%s\n", len(subjects), name)
			continue
		}
		fmt.Fprintf(w, "%s (%d):\n", name, len(subjects))
		slices.Reverse(subjects)
		for _, line := range subjects {
			fmt.Fprintln(w, "      "+line)
		}
		fmt.Fprintln(w)
	}
	return nil
}
func (r *repo) showBranch(a []string, o options, w io.Writer) error {
	head, _, e := r.head()
	if e != nil {
		return e
	}
	if len(a) == 0 || o.has("--all") || o.has("-a") || o.has("--remotes") || o.has("-r") {
		refs, e := r.refs()
		if e != nil {
			return e
		}
		for _, ref := range keys(refs) {
			if strings.HasPrefix(ref, headsPrefix) && !o.has("--remotes") && !o.has("-r") {
				a = append(a, strings.TrimPrefix(ref, headsPrefix))
			}
			if strings.HasPrefix(ref, "refs/remotes/") && len(o) > 0 && (o.has("-r") || o.has("-a") || o.has("--all") || o.has("--remotes")) {
				a = append(a, strings.TrimPrefix(ref, "refs/remotes/"))
			}
		}
	}
	if len(a) == 0 {
		return errors.New("no revisions")
	}
	var ids []string
	var sets []map[string]int
	current := -1
	for i, name := range a {
		id, e := r.commitID(name)
		if e != nil {
			return e
		}
		ids = append(ids, id)
		set, e := r.ancestors(id)
		if e != nil {
			return e
		}
		sets = append(sets, set)
		if strings.TrimPrefix(head, headsPrefix) == name || head == name {
			current = i
		}
	}
	if o.has("--independent") {
		for i, id := range ids {
			keep := true
			for j, s := range sets {
				if _, ok := s[id]; i != j && ok && (ids[j] != id || j < i) {
					keep = false
					break
				}
			}
			if keep {
				fmt.Fprintln(w, id)
			}
		}
		return nil
	}
	revs, e := r.walkHistory(a, options{"--topo-order": ""})
	if e != nil {
		return e
	}
	common := map[string]bool{}
	for _, v := range revs {
		if common[v.id] {
			continue
		}
		all := true
		for _, s := range sets {
			if _, ok := s[v.id]; !ok {
				all = false
				break
			}
		}
		if all {
			older, e := r.ancestors(v.id)
			if e != nil {
				return e
			}
			for id := range older {
				if id != v.id {
					common[id] = true
				}
			}
			if o.has("--merge-base") {
				fmt.Fprintln(w, v.id)
			}
		}
	}
	if o.has("--merge-base") {
		return nil
	}
	if len(a) > 1 || o.has("--list") {
		for i, name := range a {
			c, e := r.getCommit(ids[i])
			if e != nil {
				return e
			}
			line := strings.Repeat(" ", i) + "!"
			if i == current {
				line = strings.Repeat(" ", i) + "*"
			}
			if o.has("--list") {
				line = "  "
				if i == current {
					line = "* "
				}
			}
			fmt.Fprintf(w, "%s [%s] %s\n", line, name, subjectLine(c))
		}
		if o.has("--list") {
			return nil
		}
		fmt.Fprintln(w, strings.Repeat("-", len(a)))
	}
	for _, v := range revs {
		if common[v.id] {
			continue
		}
		name := ""
		var marks strings.Builder
		for i, s := range sets {
			depth, ok := s[v.id]
			if !ok {
				marks.WriteByte(' ')
				continue
			}
			if name == "" || depth == 0 {
				name = a[i]
				if depth == 1 {
					name += "^"
				} else if depth > 1 {
					name += fmt.Sprintf("~%d", depth)
				}
			}
			if len(v.c.parents) > 1 {
				marks.WriteByte('-')
			} else if i == current {
				marks.WriteByte('*')
			} else {
				marks.WriteByte('+')
			}
		}
		if o.has("--sha1-name") {
			name = v.id[:7]
		}
		if len(a) > 1 {
			fmt.Fprint(w, marks.String(), " ")
		}
		fmt.Fprintf(w, "[%s] %s\n", name, subjectLine(v.c))
	}
	return nil
}
