package vcs

import (
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
)

// A directory move is inferred only if the source vanished and all of its
// moved children agree. Never replace an independent file at the destination.
func moveAdditions(base, moving, other snapshot, moves, opposite map[string]rename, forced map[string]bool, ask bool) {
	destinations := map[string]string{}
	renamed := map[string]bool{}
	for _, m := range opposite {
		renamed[m.to] = true
	}
	for _, m := range moves {
		src, dst := path.Dir(m.from), path.Dir(m.to)
		for src != "." && dst != "." && src != dst {
			if old, ok := destinations[src]; ok && old != dst {
				destinations[src] = ""
			} else {
				destinations[src] = dst
			}
			if path.Base(src) != path.Base(dst) {
				break
			}
			src, dst = path.Dir(src), path.Dir(dst)
		}
	}
	for p := range moving {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			delete(destinations, d)
		}
	}
	for _, p := range keys(other) {
		if renamed[p] || base[p].id != "" {
			continue
		}
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dst, ok := destinations[d]
			if !ok {
				continue
			}
			q := dst + p[len(d):]
			if dst == "" || moving[q].id != "" || other[q].id != "" || base[q].id != "" {
				forced[p] = true
				break
			}
			other[q] = other[p]
			delete(other, p)
			if ask {
				forced[q] = true
			}
			break
		}
	}
}
func (r *repo) mergeMany(args []string, o options, w io.Writer) error {
	strategy := o.get("-s", o["--strategy"])
	switch strategy {
	case "resolve", "subtree":
		if len(args) != 1 {
			return errors.New("two-head merge strategy requires a single other head")
		}
	case "", "ort", "recursive", "ours", "octopus":
	default:
		return errors.New("unknown merge strategy")
	}
	if o.has("--squash") && o.has("--no-ff") {
		return errors.New("--squash and --no-ff are incompatible")
	}
	if len(args) == 1 && strategy != "ours" {
		id, e := r.commitID(args[0])
		if e != nil {
			return e
		}
		return r.merge(id, args[0], o, w)
	}
	if exists(r.file("MERGE_HEAD")) || o.has("--ff-only") {
		return errors.New("cannot start a multi-parent merge")
	}
	ref, tip, e := r.head()
	if e != nil {
		return e
	}
	if tip == "" {
		return errors.New("expected a current commit")
	}
	orig, e := r.files(tip)
	if e != nil {
		return e
	}
	var ids []string
	for _, arg := range args {
		id, e := r.commitID(arg)
		if e != nil {
			return e
		}
		if id != tip && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	// Remove redundant heads independently of argument order.
	redundant := map[string]bool{}
	for _, id := range append([]string{tip}, ids...) {
		ancestors, e := r.ancestors(id)
		if e != nil {
			return e
		}
		for _, x := range ids {
			if _, ok := ancestors[x]; ok && id != x {
				redundant[x] = true
			}
		}
	}
	heads := []string{tip}
	current := orig
	for _, id := range ids {
		if redundant[id] {
			continue
		}
		if strategy != "ours" {
			bases, e := r.bestBases(heads, id)
			if e != nil {
				return e
			}
			if len(bases) == 0 && !o.has("--allow-unrelated-histories") {
				return errors.New("unrelated histories")
			}
			ancestor, e := r.mergeAncestor(bases, 0)
			if e != nil {
				return e
			}
			target, e := r.files(id)
			if e != nil {
				return e
			}
			cfg, e := r.mergeSettings(id[:7], o)
			if e != nil {
				return e
			}
			next, conflicts, e := r.combine(ancestor, current, target, cfg)
			if e != nil {
				return e
			}
			if len(conflicts) > 0 {
				return fmt.Errorf("octopus merge requires manual resolution in %s, no changes made", strings.Join(keys(conflicts), ", "))
			}
			current = next
		}
		heads = append(heads, id)
	}
	if len(heads) == 1 {
		fmt.Fprintln(w, "Already up to date.")
		return nil
	}
	label := strings.Join(args, ", ")
	message := o.get("-m", o.get("--message", "Merge "+label))
	return r.finishMerge(ref, tip, heads[1:], label, message, orig, current, nil, o, w)
}
