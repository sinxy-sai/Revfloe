package vcs

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// Stage tracked paths in the same transaction as the commit. A failed
// commit must leave the on-disk index (including partial staging) intact.
func (r *repo) commitStage() (*index, error) {
	idx, err := r.readIndex()
	if err != nil || !(r.runOpts.has("-a") || r.runOpts.has("--all")) {
		return idx, err
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	for _, p := range keys(idx.entries) {
		rec := idx.normal(p)
		if rec.skip || rec.assume {
			continue
		}
		if len(idx.entries[p]) != 1 || rec.stage != 0 {
			return nil, fmt.Errorf("unmerged path %s", p)
		}
		if rec.mode != 0160000 {
			if _, err = r.watch(p, true); err != nil {
				return nil, err
			}
		}
		e, b, err := r.readWork(p, rec.entry, false, true)
		if err != nil {
			return nil, err
		}
		if e == rec.entry && !rec.intent {
			continue
		}
		idx.resolve(p)
		if e.id != "" {
			if e.mode != 0160000 {
				if _, err = r.put(object{"blob", b}); err != nil {
					return nil, err
				}
			}
			idx.entries[p] = []record{r.record(p, e)}
		}
	}
	if err = r.saveIndex(idx); err != nil {
		return nil, err
	}
	if r.runOpts.has("--no-verify") || r.runOpts.has("-n") || r.hookPath("pre-commit") == "" {
		return idx, nil
	}
	if err = r.hook("pre-commit", nil, nil); err != nil {
		return nil, err
	}
	c, err := r.watch("index", false)
	if err != nil {
		return nil, err
	}
	return r.decodeIndex(c.After.data)
}

func (r *repo) resetBranch(name, start string) error {
	ref, err := branchRef(name)
	if err != nil {
		return err
	}
	h, _, err := r.head()
	if err != nil {
		return err
	}
	if ref == h {
		return errors.New("cannot force-update the current branch")
	}
	old, err := r.ref(ref)
	if err != nil {
		return err
	}
	id, err := r.commitID(start)
	if err != nil {
		return err
	}
	return r.update(ref, old, id, "branch: Reset to "+start)
}

func (r *repo) removeNamed(names []string, prefix string, force bool, w io.Writer) error {
	refs := map[string]string{}
	for _, n := range names {
		ref := prefix + n
		if err := validRef(ref); err != nil {
			return err
		}
		id, err := r.ref(ref)
		if err != nil {
			return err
		}
		if id == "" {
			return fmt.Errorf("unknown ref: %s", ref)
		}
		if prefix == headsPrefix && !force {
			_, tip, e := r.head()
			if e != nil {
				return e
			}
			if tip == "" {
				return errors.New("no current commit")
			}
			reachable, e := r.ancestors(tip)
			if e != nil {
				return e
			}
			if _, ok := reachable[id]; !ok {
				return fmt.Errorf("branch %s is not fully merged", n)
			}
		}
		refs[ref] = id
	}
	if err := r.deleteRefs(refs); err != nil {
		return err
	}
	if prefix == headsPrefix {
		if err := r.editConfig(func(s, k, v, row string) string {
			for _, n := range names {
				if s == fmt.Sprintf("branch %q", n) {
					return ""
				}
			}
			return row
		}, ""); err != nil {
			return err
		}
	}
	for _, n := range names {
		fmt.Fprintf(w, "Deleted %s (was %s)\n", n, refs[prefix+n][:7])
	}
	return nil
}

func (r *repo) renameBranch(old, next string, force bool) error {
	src, err := branchRef(old)
	if err != nil {
		return err
	}
	dst, err := branchRef(next)
	if err != nil {
		return err
	}
	head, _, err := r.head()
	if err != nil {
		return err
	}
	id, err := r.ref(src)
	if err != nil {
		return err
	}
	if id == "" && head != src {
		return fmt.Errorf("unknown branch %s", old)
	}
	if src == dst {
		return nil
	}
	if head == dst {
		return errors.New("cannot overwrite current branch")
	}
	if r.pathKey(src) == r.pathKey(dst) {
		return errors.New("use an intermediate branch for a case-only rename")
	}
	prev, err := r.ref(dst)
	if err != nil {
		return err
	}
	if prev != "" && (!force || id == "") {
		return errors.New("target branch exists")
	}
	if err = r.expectRef(dst, prev); err != nil {
		return err
	}
	msg := "Branch: renamed " + src + " to " + dst
	if id != "" {
		log, e := r.watch("logs/"+src, false)
		if e != nil {
			return e
		}
		history := log.After.data
		if err = r.dropRefs(map[string]string{src: id}, src); err != nil {
			return err
		}
		if err = r.setMeta(dst, []byte(id+"\n")); err != nil {
			return err
		}
		if err = r.setMeta("logs/"+dst, history); err != nil {
			return err
		}
		if err = r.appendLog(dst, id, id, msg, len(history) > 0); err != nil {
			return err
		}
	}
	if head == src {
		if err = r.setHead(dst, id, id, msg); err != nil {
			return err
		}
	}
	return r.editConfig(func(section, k, v, row string) string {
		if section == fmt.Sprintf("branch %q", next) {
			return ""
		}
		if section == fmt.Sprintf("branch %q", old) && strings.HasPrefix(strings.TrimSpace(row), "[") {
			return fmt.Sprintf("[branch %q]\n", next)
		}
		return row
	}, "")
}
