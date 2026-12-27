package vcs

import (
	"errors"
	"fmt"
	"strings"
)

func conflictChoice(opt options) bool {
	return opt.has("--ours") || opt.has("--theirs") || opt.has("--merge") || opt.has("-m") || opt.has("--conflict")
}

// Choosing a side only changes the worktree. Recreating a conflict may
// also restore the original stages from Git's resolve-undo extension.
func (r *repo) restoreStages(args []string, opt options) error {
	ours, theirs := opt.has("--ours"), opt.has("--theirs")
	if len(args) == 0 || ours && theirs {
		return errors.New("choose one conflict operation and specify paths")
	}
	for flag := range opt {
		switch flag {
		case "--ours", "--theirs", "-W", "--worktree":
		case "-m", "--merge", "--conflict":
			if ours || theirs {
				return errors.New("cannot combine a side with --merge")
			}
		default:
			return errors.New("conflict sides can only be restored from the index to the worktree")
		}
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	recreate := !ours && !theirs
	cfg, err := r.mergeSettings("theirs", opt)
	if err != nil {
		return err
	}
	cfg.text.ours = "ours"
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	candidates := map[string][]record{}
	if recreate {
		for p, list := range idx.undo {
			candidates[p] = list
		}
	}
	for p, list := range idx.entries {
		if list[0].stage != 0 {
			candidates[p] = list
		}
	}
	selected := map[string]bool{}
	for _, arg := range args {
		rel, err := r.relative(arg)
		if err != nil {
			return err
		}
		key := r.pathKey(rel)
		found := false
		for name := range candidates {
			if key == "" || r.pathKey(name) == key || strings.HasPrefix(r.pathKey(name), key+"/") {
				selected[name], found = true, true
			}
		}
		if !found {
			return fmt.Errorf("no conflict stages for %s", arg)
		}
	}
	from, to := snapshot{}, snapshot{}
	restoreIndex := false
	for _, name := range keys(selected) {
		list := candidates[name]
		if old := idx.entries[name]; len(old) > 0 {
			from[name] = old[0].entry
		}
		s := indexStages(list)
		var e entry
		switch {
		case ours:
			e = s[1]
		case theirs:
			e = s[2]
		default:
			attrs, err := r.attr.collect(name)
			if err != nil {
				return err
			}
			e, _, err = r.mergeFile(s, attrs, cfg.text, name)
			if err != nil {
				return err
			}
			if idx.undo[name] != nil {
				idx.entries[name] = list
				delete(idx.undo, name)
				restoreIndex = true
			}
		}
		if e.id == "" {
			return fmt.Errorf("selected side is absent for %s, use rm to resolve a deletion", name)
		}
		to[name] = e
	}
	return r.applyFiles(from, to, idx.attrSource(), selected, func() error {
		if restoreIndex {
			return r.saveIndex(idx)
		}
		return r.expect("index", idx.raw)
	})
}

func (r *repo) stageID(spec string) (string, error) {
	st, name, ok := strings.Cut(strings.TrimPrefix(spec, ":"), ":")
	if !ok {
		st, name = "0", st
	}
	if len(st) != 1 || st[0] < '0' || st[0] > '3' || r.validatePath(name) != nil {
		return "", errors.New("expected :<stage>:<path>")
	}
	idx, err := r.readIndex()
	if err != nil {
		return "", err
	}
	for _, rec := range idx.entries[name] {
		if rec.stage == int(st[0]-'0') {
			return rec.id, nil
		}
	}
	return "", fmt.Errorf("no stage %s for %s", st, name)
}
