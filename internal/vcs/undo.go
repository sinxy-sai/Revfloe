package vcs

import (
	"errors"
	"fmt"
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
		from := snapshot{}
		for p, list := range idx.entries {
			if len(list) > 0 {
				from[p] = list[0].entry
			}
		}
		if exists(r.file("MERGE_RR")) {
			if e := r.setMeta("MERGE_RR", nil); e != nil {
				return e
			}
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
