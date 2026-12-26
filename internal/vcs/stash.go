package vcs

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"strconv"
	"strings"
)

func (r *repo) workSelection(paths []string) (func(string) bool, error) {
	var prefixes []string
	for _, p := range paths {
		name, err := r.relative(p)
		if err != nil {
			return nil, err
		}
		prefixes = append(prefixes, r.pathKey(name))
	}
	return func(name string) bool {
		k := r.pathKey(name)
		for _, p := range prefixes {
			if k == p || p == "" || strings.HasPrefix(k, p+"/") {
				return true
			}
			if ok, _ := path.Match(p, k); ok {
				return true
			}
		}
		return len(prefixes) == 0
	}, nil
}

func (r *repo) untracked(idx *index, all, onlyIgnored, dirs bool, visit func(string) error) error {
	tracked := map[string]bool{}
	parents := map[string]bool{".": true}
	for name := range idx.entries {
		k := r.pathKey(name)
		tracked[k] = true
		for p := path.Dir(k); p != "."; p = path.Dir(p) {
			parents[p] = true
		}
	}
	cache := ignoreRules{}
	return r.walk("", func(name string) error {
		k := r.pathKey(name)
		if tracked[k] || !dirs && !parents[path.Dir(k)] {
			return nil
		}
		if !all && r.ignored(name, cache) != onlyIgnored {
			return nil
		}
		if err := r.checkPath(name); err != nil {
			return err
		}
		return visit(name)
	})
}

func (r *repo) cleanCommand(paths []string, opt options, w io.Writer) error {
	dry := opt.has("-n") || opt.has("--dry-run")
	if !dry && !opt.has("-f") && !opt.has("--force") {
		return errors.New("clean requires --dry-run or --force")
	}
	if opt.has("-x") && opt.has("-X") {
		return errors.New("incompatible ignore options")
	}
	match, err := r.workSelection(paths)
	if err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	return r.untracked(idx, opt.has("-x"), opt.has("-X"), opt.has("-d") || len(paths) > 0, func(name string) error {
		if !match(name) {
			return nil
		}
		verb := "Would remove"
		if !dry {
			if err := r.setWork(name, nil, 0); err != nil {
				return err
			}
			verb = "Removing"
			if opt.has("-d") || len(paths) > 0 {
				for p := path.Dir(name); p != "."; p = path.Dir(p) {
					r.emptyDirs = append(r.emptyDirs, p)
				}
			}
		}
		if !opt.has("-q") && !opt.has("--quiet") {
			fmt.Fprintln(w, verb, name)
		}
		return nil
	})
}

const stashRef = "refs/stash"

func (r *repo) saveStash(opt options, w io.Writer) error {
	ref, head, err := r.head()
	if err != nil {
		return err
	}
	if head == "" {
		return errors.New("stash requires an initial commit")
	}
	base, err := r.files(head)
	if err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	staged, err := idx.state()
	if err != nil {
		return err
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	files := maps.Clone(staged)
	extra := snapshot{}
	capture := func(name string, prior entry, to snapshot) error {
		if _, err := r.watch(name, true); err != nil {
			return err
		}
		e, b, err := r.readWork(name, prior, false, true)
		if err != nil {
			return err
		}
		if e.id == "" {
			delete(to, name)
			return nil
		}
		if _, err = r.put(object{"blob", b}); err != nil {
			return err
		}
		to[name] = e
		return nil
	}
	for name, e := range staged {
		if e.mode != 0160000 && !idx.normal(name).skip {
			if err = capture(name, e, files); err != nil {
				return err
			}
		}
	}
	all := opt.has("-a") || opt.has("--all")
	if all || opt.has("-u") || opt.has("--include-untracked") {
		err = r.untracked(idx, all, false, true, func(name string) error {
			if err := capture(name, entry{}, extra); err != nil {
				return err
			}
			return r.setWork(name, nil, 0)
		})
		if err != nil {
			return err
		}
	}
	if maps.Equal(staged, base) && maps.Equal(files, staged) && len(extra) == 0 {
		fmt.Fprintln(w, "No local changes to save")
		return nil
	}
	subject := opt.get("-m", opt["--message"])
	branch := strings.TrimPrefix(ref, headsPrefix)
	if subject == "" {
		c, err := r.getCommit(head)
		if err != nil {
			return err
		}
		subject = "WIP on " + branch + ": " + head[:7] + " " + strings.Split(c.message, "\n")[0]
	} else {
		subject = "On " + branch + ": " + subject
	}
	indexID, err := r.newCommit(staged, []string{head}, "index on "+branch+": "+head[:7])
	if err != nil {
		return err
	}
	parents := []string{head, indexID}
	if len(extra) > 0 {
		u, err := r.newCommit(extra, nil, "untracked files on "+branch)
		if err != nil {
			return err
		}
		parents = append(parents, u)
	}
	id, err := r.newCommit(files, parents, subject)
	if err != nil {
		return err
	}
	old, err := r.ref(stashRef)
	if err != nil {
		return err
	}
	if err = r.expectRef(stashRef, old); err != nil {
		return err
	}
	if err = r.setMeta(stashRef, []byte(id+"\n")); err != nil {
		return err
	}
	if err = r.appendLog(stashRef, old, id, subject, true); err != nil {
		return err
	}
	target := base
	if opt.has("-k") || opt.has("--keep-index") {
		target = staged
	}
	if err = r.transition(staged, target, nil, true, func() error { return nil }); err != nil {
		return err
	}
	fmt.Fprintln(w, "Saved working directory and index state", subject)
	return nil
}

func (r *repo) stashCommand(a []string, opt options, w io.Writer) error {
	if exists(r.file("MERGE_HEAD")) {
		return errors.New("merge in progress")
	}
	if len(a) == 0 {
		a = []string{"push"}
	}
	op := a[0]
	if op == "push" || op == "save" {
		if len(a) > 1 {
			if op != "save" {
				return errors.New("path-limited stash is not supported")
			}
			opt["-m"] = strings.Join(a[1:], " ")
		}
		return r.saveStash(opt, w)
	}
	if len(a) > 2 {
		return errors.New("expected one stash selector")
	}
	head, err := r.ref(stashRef)
	if err != nil {
		return err
	}
	if head == "" {
		if op == "list" || op == "clear" {
			return nil
		}
		return errors.New("no stash entries")
	}
	log, err := r.readLog(stashRef)
	if err != nil {
		return err
	}
	if len(log) == 0 || log[len(log)-1].new != head {
		return errors.New("inconsistent stash reflog")
	}
	if op == "list" {
		for i := len(log) - 1; i >= 0; i-- {
			fmt.Fprintf(w, "stash@{%d}: %s\n", len(log)-1-i, log[i].message)
		}
		return nil
	}
	if op == "clear" && len(a) == 1 {
		return r.deleteRefs(map[string]string{stashRef: head})
	}
	pos := len(log) - 1
	if len(a) > 1 {
		raw := a[1]
		if strings.HasPrefix(raw, "stash@{") && strings.HasSuffix(raw, "}") {
			raw = raw[7 : len(raw)-1]
		}
		n, e := strconv.Atoi(raw)
		if e != nil || n < 0 || n > pos {
			return errors.New("invalid stash selector")
		}
		pos -= n
	}
	id := log[pos].new
	switch op {
	case "show", "apply", "pop":
		commit, err := r.getCommit(id)
		if err != nil || len(commit.parents) < 2 || len(commit.parents) > 3 {
			return errors.New("invalid stash commit")
		}
		base, err := r.files(commit.parents[0])
		if err != nil {
			return err
		}
		saved, err := r.files(id)
		if err != nil {
			return err
		}
		if op == "show" {
			return r.diffTrees(w, opt, base, saved, nil, nil)
		}
		idx, err := r.readIndex()
		if err != nil {
			return err
		}
		current, err := idx.state()
		if err != nil {
			return err
		}
		result, conflicts, err := r.mergeSnapshots(base, current, saved, "Stashed changes")
		if err != nil {
			return err
		}
		restored := maps.Clone(current)
		if opt.has("--index") {
			orig, err := r.files(commit.parents[1])
			if err != nil {
				return err
			}
			var clash map[string][]record
			restored, clash, err = r.mergeSnapshots(base, current, orig, "stash index")
			if err != nil || len(clash) > 0 {
				return errors.New("stash index conflicts with local changes")
			}
		} else {
			for p, e := range result {
				if _, ok := current[p]; !ok {
					restored[p] = e
				}
			}
		}
		if len(commit.parents) == 3 {
			extra, err := r.files(commit.parents[2])
			if err != nil {
				return err
			}
			changed := map[string]bool{}
			for p, e := range extra {
				if current[p].id != "" || result[p].id != "" || !blobMode(e.mode) {
					return fmt.Errorf("cannot restore untracked %s", p)
				}
				changed[p] = true
			}
			if err = r.applyFiles(snapshot{}, extra, result, changed, func() error { return nil }); err != nil {
				return err
			}
		}
		if err = r.transition(current, result, conflicts, false, func() error { return nil }); err != nil {
			return err
		}
		if len(conflicts) > 0 {
			return mergeConflict{errors.New("stash conflicts, entry retained")}
		}
		for p := range idx.entries {
			if restored[p].id == "" {
				delete(idx.entries, p)
			}
		}
		for p, e := range restored {
			if current[p] != e {
				idx.entries[p] = []record{{entry: e}}
			}
		}
		if err = r.saveIndex(idx); err != nil {
			return err
		}
		if op == "apply" {
			return nil
		}
	case "drop":
	default:
		return errors.New("unknown stash action")
	}
	if len(log) == 1 {
		return r.deleteRefs(map[string]string{stashRef: head})
	}
	log = append(log[:pos], log[pos+1:]...)
	old := r.zero()
	var raw strings.Builder
	for _, e := range log {
		e.old = old
		old = e.new
		raw.WriteString(e.line())
	}
	if err = r.expectRef(stashRef, head); err != nil {
		return err
	}
	if err = r.setMeta(stashRef, []byte(old+"\n")); err != nil {
		return err
	}
	return r.setMeta("logs/"+stashRef, []byte(raw.String()))
}
