package vcs

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
)

// restore only changes the selected paths. By default the index is the
// source for worktree files, and HEAD is the source for the index.
func (r *repo) restore(args []string, source string, staged, worktree bool) error {
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	var files snapshot
	if source != "" || staged {
		var id string
		if source != "" {
			id, err = r.resolve(source)
		} else {
			_, id, err = r.head()
		}
		if err != nil {
			return err
		}
		files, err = r.files(id)
		if err != nil {
			return err
		}
	} else {
		files = snapshot{}
		for name, list := range idx.entries {
			if len(list) == 1 && list[0].stage == 0 {
				files[name] = list[0].entry
			}
		}
	}
	all := maps.Clone(files)
	for name, list := range idx.entries {
		all[name] = list[0].entry
	}
	selected := map[string]bool{}
	for _, arg := range args {
		rel, err := r.relative(arg)
		if err != nil {
			return err
		}
		found := false
		for name := range all {
			if idx.normal(name).skip {
				continue
			}
			if rel == "" || r.pathKey(name) == r.pathKey(rel) || strings.HasPrefix(r.pathKey(name), r.pathKey(rel)+"/") {
				selected[name] = true
				found = true
			}
		}
		if !found {
			return fmt.Errorf("no tracked paths matching %s", arg)
		}
	}
	from, to := snapshot{}, snapshot{}
	for name := range selected {
		if err := r.checkPath(name); err != nil {
			return err
		}
		if list := idx.entries[name]; len(list) > 0 {
			if !staged && source == "" && (len(list) != 1 || list[0].stage != 0) {
				return fmt.Errorf("unmerged path: %s", name)
			}
			from[name] = list[0].entry
		}
		e, ok := files[name]
		if ok {
			to[name] = e
		}
		if staged {
			idx.resolve(name)
			if ok {
				idx.entries[name] = []record{{entry: e}}
			}
		}
	}
	finish := func() error {
		if staged {
			return r.saveIndex(idx)
		}
		return nil
	}
	if !worktree {
		return finish()
	}
	return r.applyFiles(from, to, files, selected, finish)
}

func (r *repo) reset(revision string, soft, hard bool) error {
	if exists(r.file("MERGE_HEAD")) {
		return errors.New("merge in progress; use merge --abort")
	}
	ref, tip, err := r.head()
	if err != nil {
		return err
	}
	id, err := r.resolve(revision)
	if err != nil {
		return err
	}
	target, err := r.peel(id, "commit")
	if err != nil {
		return err
	}
	finish := func() error {
		if tip != "" && tip != target {
			if err := r.setMeta("ORIG_HEAD", []byte(tip+"\n")); err != nil {
				return err
			}
		}
		return r.update(ref, tip, target, "reset: moving to "+revision)
	}
	if soft {
		return finish()
	}
	files, err := r.files(target)
	if err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	if hard {
		from, err := idx.state()
		if err != nil {
			return err
		}
		return r.transition(from, files, nil, true, finish)
	}
	idx.undo = nil
	sparse, err := r.sparseRules()
	if err != nil {
		return err
	}
	old := idx.entries
	idx.entries = map[string][]record{}
	for name, e := range files {
		rec := record{entry: e, skip: sparse.excluded(name)}
		if list := old[name]; len(list) == 1 {
			rec.skip = list[0].skip
			rec.assume = list[0].assume && list[0].entry == e
		}
		idx.entries[name] = []record{rec}
	}
	return r.replaceIndex(idx, finish)
}

func (r *repo) replaceIndex(idx *index, finish func() error) error {
	if err := r.saveIndex(idx); err != nil {
		return err
	}
	return finish()
}

// Replay a single patch over a snapshot. A conflict leaves the current
// branch and index intact. Newly written objects are still unreachable.
func (r *repo) applyCommit(onto snapshot, parent, id string, reverse bool) (snapshot, string, error) {
	c, err := r.getCommit(id)
	if err != nil {
		return nil, "", err
	}
	if len(c.parents) > 1 {
		return nil, "", errors.New("cannot replay a merge commit")
	}
	base := ""
	if len(c.parents) == 1 {
		base = c.parents[0]
	}
	before, err := r.files(base)
	if err != nil {
		return nil, "", err
	}
	after, err := r.files(id)
	if err != nil {
		return nil, "", err
	}
	message, author := c.message, c.author
	if reverse {
		before, after = after, before
		author = ""
		message = fmt.Sprintf("Revert %q\n\nThis reverts commit %s.", strings.Split(c.message, "\n")[0], id)
	}
	merged, conflicts, err := r.mergeSnapshots(before, onto, after, id)
	if err != nil {
		return nil, "", err
	}
	if len(conflicts) > 0 {
		return nil, "", fmt.Errorf("conflict applying %s in %s; branch unchanged", id[:7], strings.Join(keys(conflicts), ", "))
	}
	if maps.Equal(merged, onto) {
		return onto, parent, nil
	}
	next, err := r.commitAs(merged, []string{parent}, message, author)
	return merged, next, err
}

func (r *repo) replay(cmd, rev string, w io.Writer) error {
	ref, tip, err := r.head()
	if err != nil {
		return err
	}
	if tip == "" {
		return errors.New("no commits yet")
	}
	id, err := r.resolve(rev)
	if err != nil {
		return err
	}
	id, err = r.peel(id, "commit")
	if err != nil {
		return err
	}
	before, err := r.files(tip)
	if err != nil {
		return err
	}
	next, current := tip, before
	if cmd == "rebase" {
		base, err := r.base(tip, id)
		if err != nil {
			return err
		}
		if base == "" {
			return errors.New("unrelated histories")
		}
		if base == id {
			fmt.Fprintln(w, "Already up to date.")
			return nil
		}
		var commits []string
		for p := tip; p != base; {
			c, err := r.getCommit(p)
			if err != nil {
				return err
			}
			if len(c.parents) != 1 {
				return errors.New("rebase requires a linear branch")
			}
			commits = append(commits, p)
			p = c.parents[0]
		}
		if err = r.appendLog("HEAD", tip, id, "rebase (start): checkout "+rev, false); err != nil {
			return err
		}
		next = id
		current, err = r.files(id)
		if err != nil {
			return err
		}
		for i := len(commits) - 1; i >= 0; i-- {
			prior := next
			current, next, err = r.applyCommit(current, next, commits[i], false)
			if err == nil && prior != next {
				c, e := r.getCommit(next)
				if e != nil {
					return e
				}
				err = r.appendLog("HEAD", prior, next, "rebase (pick): "+strings.Split(c.message, "\n")[0], false)
			}
			if err != nil {
				return err
			}
		}
	} else {
		current, next, err = r.applyCommit(current, tip, id, cmd == "revert")
		if err != nil {
			return err
		}
		if next == tip {
			return errors.New("nothing to apply")
		}
	}
	err = r.transition(before, current, nil, false, func() error {
		if cmd == "rebase" {
			if err := r.setMeta("ORIG_HEAD", []byte(tip+"\n")); err != nil {
				return err
			}
			if ref != "HEAD" {
				if err := r.moveRef(ref, tip, next, "rebase (finish): "+ref+" onto "+id, false); err != nil {
					return err
				}
				return r.appendLog("HEAD", next, next, "rebase (finish): returning to "+ref, false)
			}
			return r.setMeta("HEAD", []byte(next+"\n"))
		}
		c, err := r.getCommit(next)
		if err != nil {
			return err
		}
		return r.update(ref, tip, next, cmd+": "+strings.Split(c.message, "\n")[0])
	})
	if err == nil {
		fmt.Fprintf(w, "%s %s -> %s\n", cmd, tip[:7], next[:7])
	}
	return err
}
