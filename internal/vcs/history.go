package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
)

func (r *repo) ancestors(tip string) (map[string]int, error) {
	result := map[string]int{}
	if tip == "" {
		return result, nil
	}
	result[tip] = 0
	pending := []string{tip}
	for len(pending) > 0 {
		id := pending[0]
		pending = pending[1:]
		c, err := r.getCommit(id)
		if err != nil {
			return nil, err
		}
		for _, parent := range c.parents {
			if _, ok := result[parent]; !ok {
				result[parent] = result[id] + 1
				pending = append(pending, parent)
			}
		}
	}
	return result, nil
}

func (r *repo) base(a, b string) (string, error) {
	left, err := r.ancestors(a)
	if err != nil {
		return "", err
	}
	right, err := r.ancestors(b)
	if err != nil {
		return "", err
	}
	if _, ok := left[b]; ok {
		return b, nil
	}
	if _, ok := right[a]; ok {
		return a, nil
	}
	// Every parent of a common ancestor is also common. Exclude all
	// dominated candidates before selecting a merge base.
	older := map[string]bool{}
	for id := range left {
		if _, ok := right[id]; !ok {
			continue
		}
		c, err := r.getCommit(id)
		if err != nil {
			return "", err
		}
		for _, p := range c.parents {
			older[p] = true
		}
	}
	best := ""
	for id := range left {
		if _, ok := right[id]; ok && !older[id] {
			if best != "" {
				return "", errors.New("multiple merge bases; criss-cross merge unsupported")
			}
			best = id
		}
	}
	return best, nil
}

func (r *repo) commitIndex(message string, w io.Writer) error {
	ref, tip, err := r.head()
	if err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	files, err := idx.state()
	if err != nil {
		return err
	}
	before, err := r.files(tip)
	if err != nil {
		return err
	}
	parents := []string{tip}
	merging := exists(r.file("MERGE_HEAD"))
	if merging {
		raw, err := os.ReadFile(r.file("MERGE_HEAD"))
		if err != nil {
			return err
		}
		for _, p := range strings.Fields(string(raw)) {
			if _, err = r.getCommit(p); err != nil {
				return err
			}
			parents = append(parents, p)
		}
		if message == "" {
			data, err := os.ReadFile(r.file("MERGE_MSG"))
			if err != nil {
				return err
			}
			message = string(data)
		}
	} else if maps.Equal(files, before) {
		return errors.New("nothing to commit")
	}
	id, err := r.newCommit(files, parents, message)
	if err != nil {
		return err
	}
	action := "commit"
	if merging {
		action = "commit (merge)"
	} else if tip == "" {
		action = "commit (initial)"
	}
	if err = r.update(ref, tip, id, action+": "+strings.Split(message, "\n")[0]); err != nil {
		return err
	}
	if merging {
		if err = r.clearMerge(); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "[%s %s] %s\n", strings.TrimPrefix(ref, "refs/heads/"), id[:7], strings.Split(message, "\n")[0])
	return nil
}

func (r *repo) clearMerge() error {
	for _, name := range []string{"MERGE_HEAD", "MERGE_MSG", "REVFLOE_MERGE"} {
		if err := r.setMeta(name, nil); err != nil {
			return err
		}
	}
	return nil
}

// Validate and stage the entire checkout before publishing any changes.
func (r *repo) transition(from, to snapshot, conflicts map[string][]record, abort bool, finish func() error) (result error) {
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	if !abort {
		if exists(r.file("MERGE_HEAD")) {
			return errors.New("merge in progress")
		}
		staged, err := idx.state()
		if err != nil {
			return err
		}
		if !maps.Equal(staged, from) {
			return errors.New("staged changes would be overwritten")
		}
	}
	if err = r.checkSnapshot(to); err != nil {
		return err
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	sparse, err := r.sparseRules()
	if err != nil {
		return err
	}
	skipped := func(name string) bool {
		old := idx.normal(name)
		return old.skip || old.id == "" && sparse.excluded(name)
	}
	attributesChanged := false
	for name := range from {
		if isAttrPath(name) && from[name] != to[name] {
			attributesChanged = true
		}
	}
	for name := range to {
		if isAttrPath(name) && from[name] != to[name] {
			attributesChanged = true
		}
	}
	for name := range idx.entries {
		if idx.normal(name).intent {
			return fmt.Errorf("intent-to-add path must be staged or unstaged first: %s", name)
		}
	}
	changed := map[string]bool{}
	for name, e := range to {
		if err = r.checkPath(name); err != nil {
			return err
		}
		if skipped(name) {
			if len(conflicts[name]) > 0 {
				return fmt.Errorf("merge conflict outside sparse checkout: %s", name)
			}
			continue
		}
		if e.mode != 0100644 && e.mode != 0100755 {
			return fmt.Errorf("unsupported checkout mode %o: %s", e.mode, name)
		}
		if from[name] != e || abort || attributesChanged {
			changed[name] = true
		}
	}
	for name, e := range from {
		if idx.normal(name).skip {
			continue
		}
		if err = r.checkPath(name); err != nil {
			return err
		}
		if !abort {
			if changed[name] || e != to[name] {
				if _, err = r.watch(name, true); err != nil {
					return err
				}
			}
			disk, err := r.disk(name, e)
			if err != nil {
				return err
			}
			if e != disk {
				return fmt.Errorf("local changes in %s", name)
			}
		}
		if _, ok := to[name]; !ok {
			changed[name] = true
		}
	}
	return r.applyFiles(from, to, to, changed, func() error {
		idx.undo = nil
		old := idx.entries
		idx.entries = map[string][]record{}
		for name, e := range to {
			rec := record{entry: e, skip: sparse.excluded(name)}
			if list := old[name]; len(list) == 1 && list[0].stage == 0 {
				rec.skip = list[0].skip
				rec.assume = list[0].assume && list[0].entry == e
			}
			idx.entries[name] = []record{rec}
		}
		for name, list := range conflicts {
			idx.entries[name] = list
		}
		return r.replaceIndex(idx, finish)
	})
}

func (r *repo) applyFiles(from, to, attrFiles snapshot, changed map[string]bool, finish func() error) error {
	source := r.attributesFor(attrFiles, fromCheckout)
	if r.attr != nil {
		source.prior = r.attr.source
	}
	seen := map[string]bool{}
	for name := range changed {
		if err := r.checkPath(name); err != nil {
			return err
		}
		if seen[r.pathKey(name)] {
			return fmt.Errorf("overlapping checkout paths: %s", name)
		}
		seen[r.pathKey(name)] = true
		if e, ok := to[name]; ok && e.mode != 0100644 && e.mode != 0100755 {
			return fmt.Errorf("unsupported checkout mode %o: %s", e.mode, name)
		}
	}
	for _, name := range keys(changed) {
		c, err := r.watch(name, true)
		if err != nil {
			return err
		}
		if _, tracked := from[name]; !tracked && c.Before.Hash != "" {
			return fmt.Errorf("untracked file would be overwritten: %s", name)
		}
		e, ok := to[name]
		if !ok {
			c.After = fileImage{}
			continue
		}
		obj, err := r.read(e.id)
		if err != nil {
			return err
		}
		if obj.kind != "blob" {
			return errors.New("expected blob")
		}
		data, err := source.checkout(name, e, obj.data)
		if err != nil {
			return err
		}
		c.After = imageOf(data, os.FileMode(e.mode))
	}
	return finish()
}

func (r *repo) switchBranch(name, start string, create, detach bool) error {
	oldRef, tip, err := r.head()
	if err != nil {
		return err
	}
	before, err := r.files(tip)
	if err != nil {
		return err
	}
	if !create && (name == "-" || strings.HasPrefix(name, "@{-")) {
		if name == "-" {
			name = "@{-1}"
		}
		src, oid, err := r.previousCheckout(name)
		if err != nil {
			return err
		}
		if src != "" && !detach {
			name = src
		} else {
			name = oid
			detach = true
		}
	}
	ref, err := branchRef(name)
	if err != nil && !detach {
		return err
	}
	var target string
	if detach {
		target, err = r.resolve(name)
	} else if create {
		if start == "" {
			target = tip
		} else {
			target, err = r.resolve(start)
		}
		if existing, er := r.ref(ref); er != nil || existing != "" {
			return fmt.Errorf("branch already exists: %s", name)
		}
	} else {
		target, err = r.ref(ref)
		if err == nil && target == "" {
			return fmt.Errorf("unknown branch %s", name)
		}
	}
	if err != nil {
		return err
	}
	if target != "" {
		target, err = r.peel(target, "commit")
		if err != nil {
			return err
		}
	}
	after, err := r.files(target)
	if err != nil {
		return err
	}
	return r.transition(before, after, nil, false, func() error {
		if create && target != "" {
			if err := r.moveRef(ref, "", target, "branch: Created from "+branchSource(start), false); err != nil {
				return err
			}
		}
		oldName := strings.TrimPrefix(oldRef, "refs/heads/")
		if oldRef == "HEAD" {
			oldName = tip
		}
		if detach {
			ref = "HEAD"
		}
		return r.setHead(ref, tip, target, "checkout: moving from "+oldName+" to "+name)
	})
}

func (r *repo) branch(name, start string, remove bool) error {
	ref, err := branchRef(name)
	if err != nil {
		return err
	}
	head, tip, err := r.head()
	if err != nil {
		return err
	}
	if remove {
		if ref == head {
			return errors.New("cannot delete the current branch")
		}
		id, err := r.ref(ref)
		if err != nil {
			return err
		}
		reachable, err := r.ancestors(tip)
		if err != nil {
			return err
		}
		if _, ok := reachable[id]; !ok {
			return errors.New("branch missing or not fully merged")
		}
		packed, err := r.packedRefs()
		if err != nil {
			return err
		}
		if packed[ref] != "" {
			return errors.New("deleting packed refs is not supported")
		}
		if err := r.expectRef(ref, id); err != nil {
			return err
		}
		if err := r.setMeta("logs/"+ref, nil); err != nil {
			return err
		}
		return r.setMeta(ref, nil)
	}
	if start != "" {
		tip, err = r.resolve(start)
		if err != nil {
			return err
		}
	}
	if tip == "" {
		return errors.New("no commits yet")
	}
	id, err := r.peel(tip, "commit")
	if err != nil {
		return err
	}
	return r.update(ref, "", id, "branch: Created from "+branchSource(start))
}

func (r *repo) mergeFile(base, a, b entry, label, driver string) (entry, bool, error) {
	if driver == "-" || driver == "=binary" {
		if a.id == "" {
			return b, false, nil
		}
		return a, false, nil
	}
	var content [3][]byte
	for i, e := range []entry{base, a, b} {
		if e.id == "" {
			continue
		}
		o, err := r.read(e.id)
		if err != nil {
			return entry{}, false, err
		}
		if o.kind != "blob" {
			return entry{}, false, errors.New("unsupported merge entry")
		}
		if bytes.IndexByte(o.data, 0) >= 0 {
			if a.id != "" {
				return a, false, nil
			}
			return b, false, nil
		}
		content[i] = o.data
	}
	merged, ok := mergeLines(content[0], content[1], content[2])
	ok = ok && a.id != "" && b.id != "" && a.mode == b.mode
	if !ok {
		var buf bytes.Buffer
		fmt.Fprintln(&buf, "<<<<<<< HEAD")
		for i, side := range content[1:] {
			if i == 1 {
				fmt.Fprintln(&buf, "=======")
			}
			buf.Write(side)
			if len(side) > 0 && side[len(side)-1] != '\n' {
				buf.WriteByte('\n')
			}
		}
		fmt.Fprintln(&buf, ">>>>>>>", label)
		merged = buf.Bytes()
	}
	id, err := r.put(object{"blob", merged})
	mode := a.mode
	if mode == 0 {
		mode = b.mode
	}
	return entry{mode, id}, ok, err
}

func (r *repo) mergeSnapshots(common, original, target snapshot, label string) (snapshot, map[string][]record, error) {
	var err error
	files := snapshot{}
	conflicts := map[string][]record{}
	source := r.attributesFor(original, fromTree)
	union := maps.Clone(common)
	maps.Copy(union, original)
	maps.Copy(union, target)
	for _, name := range keys(union) {
		x, a, b := common[name], original[name], target[name]
		var e entry
		switch {
		case a == b || x == b:
			e = a
		case x == a:
			e = b
		default:
			var clean bool
			attrs, attrErr := source.collect(name)
			if attrErr != nil {
				return nil, nil, attrErr
			}
			e, clean, err = r.mergeFile(x, a, b, label, attrs["merge"])
			if err != nil {
				return nil, nil, err
			}
			if !clean {
				for i, item := range []entry{x, a, b} {
					if item.id != "" {
						conflicts[name] = append(conflicts[name], record{entry: item, stage: i + 1})
					}
				}
			}
		}
		if e.id != "" {
			files[name] = e
		}
	}
	return files, conflicts, nil
}

func (r *repo) merge(other, label, message string, ffOnly bool, w io.Writer) error {
	ref, tip, err := r.head()
	if err != nil {
		return err
	}
	other, err = r.peel(other, "commit")
	if err != nil {
		return err
	}
	original, err := r.files(tip)
	if err != nil {
		return err
	}
	target, err := r.files(other)
	if err != nil {
		return err
	}
	base, err := r.base(tip, other)
	if err != nil {
		return err
	}
	if base == other {
		fmt.Fprintln(w, "Already up to date.")
		return nil
	}
	if base == tip {
		err = r.transition(original, target, nil, false, func() error { return r.mergeTip(ref, tip, other, "merge "+label+": Fast-forward") })
		if err == nil {
			fmt.Fprintln(w, "Fast-forward")
		}
		return err
	}
	if base == "" {
		return errors.New("unrelated histories")
	}
	if ffOnly {
		return errors.New("not a fast-forward")
	}
	common, err := r.files(base)
	if err != nil {
		return err
	}
	files, conflicts, err := r.mergeSnapshots(common, original, target, label)
	if err != nil {
		return err
	}
	if message == "" {
		message = "Merge " + label
	}
	if len(conflicts) > 0 {
		err = r.transition(original, files, conflicts, false, func() error {
			var state strings.Builder
			fmt.Fprintln(&state, tip)
			paths := maps.Clone(original)
			maps.Copy(paths, files)
			for _, name := range keys(paths) {
				if original[name] != files[name] || len(conflicts[name]) > 0 {
					fmt.Fprintln(&state, name)
				}
			}
			if err := r.setMeta("REVFLOE_MERGE", []byte(state.String())); err != nil {
				return err
			}
			if err := r.setMeta("MERGE_MSG", []byte(message+"\n")); err != nil {
				return err
			}
			if err := r.setMeta("ORIG_HEAD", []byte(tip+"\n")); err != nil {
				return err
			}
			return r.setMeta("MERGE_HEAD", []byte(other+"\n"))
		})
		if err != nil {
			return err
		}
		return mergeConflict{fmt.Errorf("merge conflicts in %s; resolve with add and commit, or merge --abort", strings.Join(keys(conflicts), ", "))}
	}
	id, err := r.newCommit(files, []string{tip, other}, message)
	if err != nil {
		return err
	}
	return r.transition(original, files, nil, false, func() error { return r.mergeTip(ref, tip, id, "merge "+label+": "+message) })
}

func (r *repo) abortMerge() error {
	b, err := os.ReadFile(r.file("REVFLOE_MERGE"))
	if err != nil || !exists(r.file("MERGE_HEAD")) {
		return errors.New("no Revfloe merge in progress")
	}
	_, tip, err := r.head()
	if err != nil {
		return err
	}
	state := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if state[0] != tip || len(state) < 2 {
		return errors.New("HEAD changed during merge")
	}
	original, err := r.files(tip)
	if err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	from, to := snapshot{}, snapshot{}
	changed := map[string]bool{}
	for _, name := range state[1:] {
		if err := r.checkPath(name); err != nil {
			return err
		}
		if list := idx.entries[name]; len(list) > 0 {
			from[name] = list[0].entry
		}
		delete(idx.entries, name)
		if e, ok := original[name]; ok {
			to[name] = e
			idx.entries[name] = []record{{entry: e}}
		}
		changed[name] = true
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	return r.applyFiles(from, to, original, changed, func() error {
		if err := r.saveIndex(idx); err != nil {
			return err
		}
		return r.clearMerge()
	})
}

func branchSource(start string) string {
	if start == "" {
		return "HEAD"
	}
	return start
}
func (r *repo) mergeTip(ref, old, next, msg string) error {
	if old != "" {
		if err := r.setMeta("ORIG_HEAD", []byte(old+"\n")); err != nil {
			return err
		}
	}
	return r.update(ref, old, next, msg)
}
