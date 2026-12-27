package vcs

import (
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
		parents, err := r.parentsOf(id)
		if err != nil {
			return nil, err
		}
		for _, parent := range parents {
			if _, ok := result[parent]; !ok {
				result[parent] = result[id] + 1
				pending = append(pending, parent)
			}
		}
	}
	return result, nil
}

func (r *repo) base(a, b string) (string, error) {
	bases, err := r.bestBases([]string{a}, b)
	if err != nil || len(bases) == 0 {
		return "", err
	}
	return bases[0], nil
}

func (r *repo) bestBases(tips []string, b string) ([]string, error) {
	left := map[string]int{}
	for _, tip := range tips {
		set, err := r.ancestors(tip)
		if err != nil {
			return nil, err
		}
		maps.Copy(left, set)
	}
	right, err := r.ancestors(b)
	if err != nil {
		return nil, err
	}
	if _, ok := left[b]; ok {
		return []string{b}, nil
	}
	if len(tips) == 1 {
		if _, ok := right[tips[0]]; ok {
			return tips, nil
		}
	}
	// Every parent of a common ancestor is also common. Exclude all
	// dominated candidates before selecting a merge base.
	older := map[string]bool{}
	for id := range left {
		if _, ok := right[id]; !ok {
			continue
		}
		parents, err := r.parentsOf(id)
		if err != nil {
			return nil, err
		}
		for _, p := range parents {
			older[p] = true
		}
	}
	best := map[string]bool{}
	for id := range left {
		if _, ok := right[id]; ok && !older[id] {
			best[id] = true
		}
	}
	return keys(best), nil
}

func (r *repo) commitIndex(message string, w io.Writer) error {
	ref, tip, err := r.head()
	if err != nil {
		return err
	}
	idx, err := r.commitStage()
	if err != nil {
		return err
	}
	files, err := idx.state()
	if err != nil {
		return err
	}
	if err = r.recordRR(idx, false); err != nil {
		return err
	}
	before, err := r.files(tip)
	if err != nil {
		return err
	}
	parents := []string{tip}
	merging := exists(r.file("MERGE_HEAD"))
	if merging {
		if exists(r.file("REVFLOE_MERGE")) {
			c, err := r.watch("REVFLOE_MERGE", false)
			if err != nil {
				return err
			}
			expected, _, _ := strings.Cut(string(c.Before.data), "\n")
			if expected != tip {
				return errors.New("HEAD changed during merge")
			}
		}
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
	} else if maps.Equal(files, before) && !r.runOpts.has("--allow-empty") {
		return errors.New("nothing to commit")
	}
	message, err = r.hookMessage(message)
	if err != nil {
		return err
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
	for _, name := range []string{"MERGE_HEAD", "MERGE_MSG", "REVFLOE_MERGE", "MERGE_RR"} {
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
	if len(conflicts) > 0 {
		conflicts, err = r.reuseRR(to, conflicts)
		if err != nil {
			return err
		}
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
		if !checkoutMode(e.mode) {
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
		if e.mode == 0160000 {
			if next := to[name]; next.id != "" && next.mode != 0160000 {
				return fmt.Errorf("submodule in the way: %s", name)
			}
			continue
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
				if list[0].entry == e {
					rec.stat = list[0].stat
				}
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
	if err := r.prefetchFiles(to, changed); err != nil {
		return err
	}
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
		if e, ok := to[name]; ok && !checkoutMode(e.mode) {
			return fmt.Errorf("unsupported checkout mode %o: %s", e.mode, name)
		}
	}
	for _, name := range keys(changed) {
		if to[name].mode == 0160000 {
			if err := r.moduleDirectory(name); err != nil {
				return err
			}
			continue
		}
		if from[name].mode == 0160000 && to[name].id == "" {
			continue
		}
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
		if e.mode == 0120000 {
			if len(obj.data) == 0 || len(obj.data) > 4096 || strings.ContainsRune(string(obj.data), 0) {
				return fmt.Errorf("invalid symlink: %s", name)
			}
			mode := os.ModeSymlink
			if !r.symlinks() {
				mode = 0644
			}
			c.After = imageOf(obj.data, mode)
			continue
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
	if !detach && ref != oldRef {
		if err = r.branchAvailable(ref); err != nil {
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

func (r *repo) branch(name, start string) error {
	ref, err := branchRef(name)
	if err != nil {
		return err
	}
	_, tip, err := r.head()
	if err != nil {
		return err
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

func (r *repo) merge(other, label string, opt options, w io.Writer) error {
	if exists(r.file("MERGE_HEAD")) {
		return errors.New("merge already in progress")
	}
	message, ffOnly := opt.get("-m", opt["--message"]), opt.has("--ff-only")
	if ffOnly && opt.has("--no-ff") {
		return errors.New("incompatible fast-forward options")
	}
	cfg, err := r.mergeSettings(label, opt)
	if err != nil {
		return err
	}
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
	bases, err := r.bestBases([]string{tip}, other)
	if err != nil {
		return err
	}
	base := ""
	if len(bases) > 0 {
		base = bases[0]
	}
	if base == other {
		fmt.Fprintln(w, "Already up to date.")
		return nil
	}
	if base == tip && opt.has("--squash") {
		return r.transition(original, target, nil, false, func() error { return nil })
	}
	if base == tip && (tip == "" || !opt.has("--no-ff")) {
		err = r.transition(original, target, nil, false, func() error { return r.mergeTip(ref, tip, other, "merge "+label+": Fast-forward") })
		if err == nil {
			fmt.Fprintln(w, "Fast-forward")
		}
		return err
	}
	if base == "" && !opt.has("--allow-unrelated-histories") {
		return errors.New("unrelated histories")
	}
	if ffOnly {
		return errors.New("not a fast-forward")
	}
	common, err := r.mergeAncestor(bases, 0)
	if err != nil {
		return err
	}
	if len(bases) > 1 && opt.get("-s", opt["--strategy"]) == "resolve" {
		return errors.New("resolve strategy requires one merge base")
	}
	shift := opt.get("-X", opt["--strategy-option"])
	if opt.get("-s", opt["--strategy"]) == "subtree" || shift == "subtree" || strings.HasPrefix(shift, "subtree=") {
		prefix, provided := strings.CutPrefix(shift, "subtree=")
		if provided && (prefix == "" || safeName(prefix) != nil) {
			return errors.New("invalid subtree prefix")
		}
		common, target, err = shiftSubtree(original, common, target, prefix)
		if err != nil {
			return err
		}
	}
	files, conflicts, err := r.combine(common, original, target, cfg)
	if err != nil {
		return err
	}
	if message == "" {
		message = "Merge " + label
	}
	return r.finishMerge(ref, tip, []string{other}, label, message, original, files, conflicts, opt, w)
}
func (r *repo) finishMerge(ref, tip string, others []string, label, message string, original, files snapshot, conflicts map[string][]record, opt options, w io.Writer) error {
	var err error
	if opt.has("--squash") {
		err = r.transition(original, files, conflicts, false, func() error { return nil })
		if err != nil {
			return err
		}
		if len(conflicts) > 0 {
			return mergeConflict{errors.New("squash conflicts, resolve and commit the index")}
		}
		fmt.Fprintln(w, "Squash prepared. Commit the index to record the result.")
		return nil
	}
	if len(conflicts) > 0 || opt.has("--no-commit") {
		err = r.transition(original, files, conflicts, false, func() error {
			var state strings.Builder
			fmt.Fprintln(&state, tip)
			paths := maps.Clone(original)
			maps.Copy(paths, files)
			for name := range conflicts {
				paths[name] = entry{}
			}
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
			return r.setMeta("MERGE_HEAD", []byte(strings.Join(others, "\n")+"\n"))
		})
		if err != nil {
			return err
		}
		if len(conflicts) == 0 {
			fmt.Fprintln(w, "Merge prepared. Run merge --continue or merge --abort.")
			return nil
		}
		return mergeConflict{fmt.Errorf("merge conflicts in %s. Resolve with add or rm, then run merge --continue or merge --abort", strings.Join(keys(conflicts), ", "))}
	}
	if !opt.has("--no-verify") {
		if e := r.hook("pre-merge-commit", nil, nil); e != nil {
			return e
		}
	}
	message, err = r.hookMessage(message)
	if err != nil {
		return err
	}
	id, err := r.newCommit(files, append([]string{tip}, others...), message)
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
	if state[0] != tip {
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
		delete(idx.undo, name)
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
