package vcs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Resolve actual directory spelling (including Windows 8.3 names), but never
// dereference a symlink passed as the final component of an rm operation.
func (r *repo) relative(name string) (string, error) {
	p, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	if lexical, err := filepath.Rel(r.root, p); err == nil && filepath.IsLocal(lexical) && lexical != "." {
		rel := filepath.ToSlash(lexical)
		if err = r.checkPath(rel); err != nil {
			return "", err
		}
		if !exists(p) {
			p = r.work(rel)
		}
	}
	if st, err := os.Lstat(p); err == nil && st.Mode()&os.ModeSymlink == 0 {
		p, err = canonical(p)
		if err != nil {
			return "", err
		}
	} else {
		// Missing ancestors are normal when restoring a deleted directory.
		parent, suffix := filepath.Dir(p), filepath.Base(p)
		for {
			real, err := canonical(parent)
			if err == nil {
				p = filepath.Join(real, suffix)
				break
			}
			if !errors.Is(err, os.ErrNotExist) || parent == filepath.Dir(parent) {
				return "", err
			}
			suffix = filepath.Join(filepath.Base(parent), suffix)
			parent = filepath.Dir(parent)
		}
	}
	rel, err := filepath.Rel(r.root, p)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("outside of worktree: %s", name)
	}
	if rel == "." {
		return "", nil
	}
	rel = filepath.ToSlash(rel)
	return rel, r.validatePath(rel)
}

func (r *repo) checkPath(name string) error {
	if err := r.validatePath(name); err != nil {
		return err
	}
	file, err := r.resolveWork(name)
	if err != nil {
		return err
	}
	for p := filepath.Dir(file); p != r.root; p = filepath.Dir(p) {
		if p == filepath.Dir(p) {
			return errors.New("invalid worktree path")
		}
		st, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || exists(filepath.Join(p, ".git")) || exists(filepath.Join(p, metadata)) {
			return fmt.Errorf("unsafe parent: %s", p)
		}
	}
	return nil
}

func (r *repo) readWork(name string, prior entry, renormalize, check bool) (entry, []byte, error) {
	if err := r.checkPath(name); err != nil {
		return entry{}, nil, err
	}
	file := r.work(name)
	st, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return entry{}, nil, nil
	}
	if err != nil {
		return entry{}, nil, err
	}
	mode := uint32(0100644)
	var data []byte
	switch {
	case prior.mode == 0160000 && st.IsDir():
		if !exists(filepath.Join(file, ".git")) && !exists(filepath.Join(file, metadata)) {
			return prior, gitlinkText(prior), nil
		}
		child, err := r.moduleRepo(name)
		if err != nil {
			return entry{}, nil, err
		}
		_, tip, err := child.head()
		if err != nil || tip == "" {
			return entry{}, nil, fmt.Errorf("no submodule commit at %s", name)
		}
		e := entry{0160000, tip}
		return e, gitlinkText(e), nil
	case st.Mode().IsRegular() && prior.mode == 0120000 && !r.symlinks():
		mode = 0120000
		data, err = os.ReadFile(file)
	case st.Mode().IsRegular():
		if r.paths().fileMode && st.Mode()&0111 != 0 || !r.paths().fileMode && prior.mode == 0100755 {
			mode = 0100755
		}
		attrs, err := r.workAttrs()
		if err != nil {
			return entry{}, nil, err
		}
		a, err := attrs.collect(name)
		if err != nil {
			return entry{}, nil, err
		}
		if a.value("filter") == "lfs" && !isAttrPath(name) {
			f, err := os.Open(file)
			if err != nil {
				return entry{}, nil, err
			}
			defer f.Close()
			data, err = r.lfsClean(f, st.Size(), check)
		} else {
			data, err = os.ReadFile(file)
			if err == nil {
				data, err = r.clean(name, data, prior, renormalize, check)
			}
		}
		if err != nil {
			return entry{}, nil, err
		}
	case st.Mode()&os.ModeSymlink != 0:
		mode = 0120000
		var dest string
		dest, err = os.Readlink(file)
		data = []byte(dest)
	default:
		return entry{}, nil, fmt.Errorf("not a regular file: %s", name)
	}
	if err != nil {
		return entry{}, nil, err
	}
	return entry{mode, r.oid(object{"blob", data})}, data, nil
}
func (r *repo) disk(name string, prior entry) (entry, error) {
	e, _, err := r.readWork(name, prior, false, false)
	return e, err
}

type ignoreRules map[string][]string

func (r *repo) ignored(name string, cache ignoreRules) bool {
	parts := strings.Split(name, "/")
	match := false
	for i := 0; i < len(parts); i++ {
		base := strings.Join(parts[:i], "/")
		rules, ok := cache[base]
		if !ok {
			var b []byte
			if i == 0 {
				b, _ = os.ReadFile(r.file("info/exclude"))
			}
			file := r.work(path.Join(base, ".gitignore"))
			if st, err := os.Lstat(file); err == nil && st.Mode().IsRegular() {
				more, _ := os.ReadFile(file)
				b = append(append(b, '\n'), more...)
			}
			rules = strings.Split(string(b), "\n")
			cache[base] = rules
		}
		for _, raw := range rules {
			p := strings.TrimSpace(raw)
			if p == "" || p[0] == '#' {
				continue
			}
			neg := p[0] == '!'
			p = strings.TrimPrefix(p, "!")
			dir := strings.HasSuffix(p, "/")
			p = strings.TrimSuffix(p, "/")
			anchored := strings.Contains(p, "/")
			p = strings.TrimPrefix(p, "/")
			for end := i; end < len(parts); end++ {
				if dir && end == len(parts)-1 {
					break
				}
				candidate := parts[end]
				if anchored {
					candidate = strings.Join(parts[i:end+1], "/")
				}
				if ok, _ := path.Match(r.pathKey(p), r.pathKey(candidate)); ok {
					match = !neg
					break
				}
			}
		}
	}
	return match
}

func nestedRepo(p string) bool {
	return exists(filepath.Join(p, ".git")) || exists(filepath.Join(p, metadata)) ||
		exists(filepath.Join(p, "HEAD")) && isDir(filepath.Join(p, "objects")) && isDir(filepath.Join(p, "refs"))
}
func (r *repo) walk(dir string, visit func(string) error) error {
	root := r.work(dir)
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		if d.IsDir() {
			if reserved(d.Name()) || nestedRepo(p) {
				return filepath.SkipDir
			}
			return nil
		}
		if reserved(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(r.root, p)
		if err != nil {
			return err
		}
		return visit(filepath.ToSlash(rel))
	})
}

func (r *repo) add(args []string, opt options) error {
	force := opt.has("-f") || opt.has("--force")
	intent := opt.has("-N") || opt.has("--intent-to-add")
	renormalize := opt.has("--renormalize")
	if renormalize && intent {
		return errors.New("cannot combine --renormalize and --intent-to-add")
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	sparse, err := r.sparseRules()
	if err != nil {
		return err
	}
	known := map[string]string{}
	for name := range idx.entries {
		known[r.pathKey(name)] = name
	}
	chosen := map[string]string{}
	seen := newPathSet()
	cache := ignoreRules{}
	choose := func(name string, explicit bool) error {
		k := r.pathKey(name)
		orig := known[k]
		rec := idx.normal(orig)
		outside := rec.skip || orig == "" && sparse.excluded(name)
		if rec.assume || outside && !opt.has("--sparse") {
			if explicit && outside {
				return fmt.Errorf("outside sparse checkout: %s (use --sparse)", name)
			}
			return nil
		}
		if renormalize && orig == "" || intent && orig != "" {
			return nil
		}
		if !force && orig == "" && r.ignored(name, cache) {
			if explicit {
				return fmt.Errorf("ignored file %s (use -f)", name)
			}
			return nil
		}
		if err := seen.add(r, name); err != nil {
			return err
		}
		if orig != "" && orig != name {
			left, e1 := os.Lstat(r.work(orig))
			right, e2 := os.Lstat(r.work(name))
			if e1 == nil && e2 == nil && !os.SameFile(left, right) {
				return fmt.Errorf("path collision: %s and %s", orig, name)
			}
		}
		chosen[k] = name
		return nil
	}
	for _, arg := range args {
		name, err := r.relative(arg)
		if err != nil {
			return err
		}
		st, statErr := os.Lstat(r.work(name))
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		if statErr == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			if idx.normal(known[r.pathKey(name)]).mode == 0160000 {
				if err = choose(name, true); err != nil {
					return err
				}
				continue
			}
			if name != "" && (exists(r.work(name+"/.git")) || exists(r.work(name+"/"+metadata))) {
				return fmt.Errorf("nested repository: %s", name)
			}
			prefix := r.pathKey(name)
			for k, orig := range known {
				if name != "" && k != prefix && !strings.HasPrefix(k, prefix+"/") {
					continue
				}
				rec := idx.normal(orig)
				if rec.mode == 0160000 && !intent && !rec.skip {
					chosen[k] = orig
					continue
				}
				if rec.skip || rec.assume || intent {
					continue
				}
				if _, found := chosen[k]; !found {
					chosen[k] = ""
				}
			}
			if err = r.walk(name, func(p string) error { return choose(p, false) }); err != nil {
				return err
			}
		} else {
			if statErr != nil {
				orig := known[r.pathKey(name)]
				if orig == "" {
					return fmt.Errorf("path not found: %s", name)
				}
				name = orig
			}
			if err = choose(name, true); err != nil {
				return err
			}
		}
	}
	for _, k := range keys(chosen) {
		diskName, original := chosen[k], known[k]
		prior := idx.normal(original).entry
		if list := idx.entries[original]; len(list) > 0 && prior.id == "" {
			prior = list[0].entry
		}
		idx.resolve(original)
		if diskName == "" {
			// A directory scan also skips nested repositories. Do not silently
			// unstage tracked children when their parent became unsafe.
			if err := r.checkPath(original); err != nil {
				return err
			}
			continue
		}
		e, data, err := r.readWork(diskName, prior, renormalize, !intent)
		if err != nil {
			return err
		}
		if e.id == "" {
			continue
		}
		if intent {
			data = []byte{}
		}
		if e.mode != 0160000 {
			e.id, err = r.put(object{"blob", data})
			if err != nil {
				return err
			}
		}
		name := diskName
		if r.paths().compose {
			name = norm.NFC.String(name)
		}
		if original != "" && r.paths().fold {
			name = original
		}
		rec := r.record(diskName, e)
		if intent {
			rec = record{entry: e, intent: true}
		}
		idx.entries[name] = []record{rec}
	}
	if err := r.recordRR(idx, false); err != nil {
		return err
	}
	return r.saveIndex(idx)
}

func (r *repo) remove(args []string, cached, recursive, force bool) error {
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	selected := map[string]bool{}
	for _, p := range args {
		rel, err := r.relative(p)
		if err != nil {
			return err
		}
		found := false
		for name := range idx.entries {
			if r.pathKey(name) == r.pathKey(rel) || recursive && (rel == "" || strings.HasPrefix(r.pathKey(name), r.pathKey(rel)+"/")) {
				found = true
				selected[name] = true
			}
		}
		if !found {
			return fmt.Errorf("not in the index: %s", p)
		}
	}
	_, tip, err := r.head()
	if err != nil {
		return err
	}
	head, err := r.files(tip)
	if err != nil {
		return err
	}
	for name := range selected {
		records := idx.entries[name]
		if idx.normal(name).skip {
			return fmt.Errorf("refusing to remove skip-worktree path %s", name)
		}
		prior := records[0].entry
		if err = r.checkPath(name); err != nil {
			return err
		}
		if !force && len(records) == 1 && records[0].stage == 0 {
			disk, err := r.disk(name, prior)
			if err != nil {
				return err
			}
			if cached && prior != head[name] && prior != disk {
				return fmt.Errorf("staged changes in %s differ from both HEAD and the worktree", name)
			}
			if !cached && (disk.id != "" && disk != prior || head[name] != prior) {
				return fmt.Errorf("local changes in %s", name)
			}
		}
		idx.resolve(name)
	}
	if err = r.saveIndex(idx); err != nil {
		return err
	}
	if !cached {
		for name := range selected {
			if err := r.setWork(name, nil, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func difference(a, b entry) byte {
	switch {
	case a == b:
		return ' '
	case a.id == "":
		return 'A'
	case b.id == "":
		return 'D'
	default:
		return 'M'
	}
}

func matchListedPath(name string, o options) bool {
	if !o.has("paths") {
		return true
	}
	for _, pattern := range strings.Split(o["paths"], "\x00") {
		prefix := strings.TrimSuffix(pattern, "/")
		if prefix == "" || name == prefix || strings.HasPrefix(name, prefix+"/") {
			return true
		}
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}
func (r *repo) status(out io.Writer, opt options) error {
	machine := opt.has("--porcelain") || opt.has("-z") || opt.has("--branch") || opt.has("-b") || opt.has("--ignored")
	short := opt.has("-s") || opt.has("--short") || machine
	branch, tip, err := r.head()
	if err != nil {
		return err
	}
	before, err := r.files(tip)
	if err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	monitor := r.statusMonitor()
	original, diskState := snapshot{}, snapshot{}
	sub := map[string]string{}
	changes := map[string]string{}
	additions := snapshot{}
	tracked := map[string]bool{}
	for name, list := range idx.entries {
		tracked[r.pathKey(name)] = true
		if len(list) > 1 || list[0].stage != 0 {
			if machine {
				if st, e := os.Lstat(r.work(name)); e == nil {
					mode := uint32(0100644)
					if st.Mode()&os.ModeSymlink != 0 {
						mode = 0120000
					} else if st.Mode()&0111 != 0 && r.boolean("core", "filemode", true) {
						mode = 0100755
					}
					diskState[name] = entry{mode: mode}
				}
			}
			changes[name] = conflictCode(list)
			delete(before, name)
			continue
		}
		e := list[0].entry
		disk := e
		if !list[0].skip && !list[0].assume {
			disk, err = monitor.disk(r, name, e)
			if err != nil {
				return err
			}
		}
		x, y := difference(before[name], e), difference(e, disk)
		if e.mode == 0160000 {
			sub[name] = "S..."
			if y == 'M' {
				sub[name] = "SC.."
			}
		}
		if e.mode == 0160000 && !list[0].skip && (exists(r.work(name+"/.git")) || exists(r.work(name+"/"+metadata))) {
			child, err := r.moduleRepo(name)
			if err != nil {
				return err
			}
			var changes strings.Builder
			level, _ := strconv.Atoi(opt["module-level"])
			if level > 16 {
				return errors.New("submodule recursion limit exceeded")
			}
			if err = child.status(&changes, options{"-s": "", "module-level": strconv.Itoa(level + 1)}); err != nil {
				return err
			}
			if changes.Len() > 0 {
				flags := []byte(sub[name])
				for _, row := range strings.Split(strings.TrimSpace(changes.String()), "\n") {
					if strings.HasPrefix(row, "??") {
						flags[3] = 'U'
					} else {
						flags[2] = 'M'
					}
				}
				sub[name] = string(flags)
				y = 'M'
			}
		}
		if list[0].intent {
			x = ' '
			y = 'A'
			if disk.id == "" {
				y = 'D'
			}
		}
		if x == 'A' {
			additions[name] = e
		}
		if x != ' ' || y != ' ' {
			if machine {
				original[name] = before[name]
				diskState[name] = disk
			}
			changes[name] = string([]byte{x, y})
		}
		delete(before, name)
	}
	for name := range before {
		if machine {
			original[name] = before[name]
		}
		changes[name] = "D "
	}
	threshold, err := r.renameThreshold("status", opt)
	if err != nil {
		return err
	}
	moves, err := r.renames(before, additions, threshold, "diff")
	if err != nil {
		return err
	}
	namesFor := map[string]string{}
	for src, m := range moves {
		delete(changes, src)
		changes[m.to] = "R" + changes[m.to][1:]
		namesFor[m.to] = src + " -> " + m.to
	}
	display := func(p string) string {
		if s := namesFor[p]; s != "" {
			return s
		}
		return p
	}
	if opt["--untracked-files"] != "no" || opt.has("--ignored") {
		rules := ignoreRules{}
		dirs := map[string]bool{}
		if machine && opt["--untracked-files"] != "all" && !opt.has("paths") {
			for p := range idx.entries {
				for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
					dirs[r.pathKey(dir)] = true
				}
			}
		}
		err = r.walk("", func(name string) error {
			if tracked[r.pathKey(name)] {
				return nil
			}
			code := "??"
			if r.ignored(name, rules) {
				if !opt.has("--ignored") {
					return nil
				}
				code = "!!"
			} else if opt["--untracked-files"] == "no" {
				return nil
			}
			if machine && opt["--untracked-files"] != "all" && !opt.has("paths") {
				for dir := path.Dir(name); dir != "." && !dirs[r.pathKey(dir)]; dir = path.Dir(dir) {
					name = dir + "/"
				}
			}
			if changes[name] != "??" {
				changes[name] = code
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if monitor != nil && (monitor.next.Token != monitor.previous.Token || len(monitor.next.Files) != monitor.hits || len(monitor.previous.Files) != monitor.hits) {
		_ = writeCache(r.servicePath(monitorName, "clean"), monitor.next)
	}
	if opt.has("paths") {
		for p := range changes {
			if !matchListedPath(r.pathKey(p), opt) {
				delete(changes, p)
			}
		}
	}
	if machine {
		return r.porcelain(out, opt, branch, tip, original, diskState, idx, changes, moves, sub)
	}
	names := keys(changes)
	if short {
		// Git prints tracked entries (including conflicts) before untracked paths.
		for _, untracked := range []bool{false, true} {
			for _, n := range names {
				if (changes[n] == "??") == untracked {
					fmt.Fprintf(out, "%s %s\n", changes[n], display(n))
				}
			}
		}
		return nil
	}
	if branch == "HEAD" {
		fmt.Fprintln(out, "HEAD detached at", tip[:7])
	} else {
		fmt.Fprintf(out, "On branch %s\n", strings.TrimPrefix(branch, "refs/heads/"))
	}
	if exists(r.file(sequenceFile)) {
		if raw, e := os.ReadFile(r.file(sequenceFile)); e == nil {
			var s seqState
			if json.Unmarshal(raw, &s) == nil {
				fmt.Fprintf(out, "%s in progress, %d remaining. Use --continue, --skip or --abort.\n", s.Command, len(s.Todo))
			}
		}
	}
	if err := r.rebaseStatus(out); err != nil {
		return err
	}
	if tip == "" {
		fmt.Fprintln(out, "No commits yet")
	}
	types := map[byte]string{'R': "renamed", 'A': "new file", 'D': "deleted", 'M': "modified", 'U': "unmerged"}
	for i, label := range []string{"Changes to be committed", "Changes not staged for commit", "Untracked files"} {
		shown := false
		for _, n := range names {
			xy := changes[n]
			if (xy == "??") != (i == 2) || i < 2 && xy[i] == ' ' || i == 1 && idx.normal(n).id == "" && len(idx.entries[n]) != 0 {
				continue
			}
			if !shown {
				fmt.Fprintf(out, "\n%s:\n", label)
				shown = true
			}
			if i == 2 {
				fmt.Fprintln(out, " ", n)
			} else if list := idx.entries[n]; len(list) > 0 && list[0].stage != 0 {
				fmt.Fprintf(out, "  unmerged (%s): %s\n", xy, n)
			} else {
				fmt.Fprintf(out, "  %s: %s\n", types[xy[i]], display(n))
			}
		}
	}
	if len(changes) == 0 {
		fmt.Fprintln(out, "nothing to commit, working tree clean")
	}
	return nil
}

func (r *repo) diff(w io.Writer, opt options, args []string) error {
	var paths []string
	if opt.has("--") {
		i, _ := strconv.Atoi(opt["--"])
		paths, args = args[i:], args[:i]
	} else if opt.has("--ours") || opt.has("--theirs") || opt.has("--base") {
		paths, args = args, nil
	}
	for i, arg := range paths {
		rel, err := r.relative(arg)
		if err != nil {
			return err
		}
		paths[i] = r.pathKey(rel)
	}
	if opt.has("--check") && (opt.has("--name-only") || opt.has("--name-status")) {
		return errors.New("choose one diff output format")
	}
	if len(args) == 1 && strings.Contains(args[0], "..") {
		l, h, three, err := r.revPair(args[0])
		if err != nil {
			return err
		}
		if three {
			l, err = r.base(l, h)
			if err != nil {
				return err
			}
			if l == "" {
				return errors.New("no merge base")
			}
		}
		args = []string{l, h}
	}
	cached := opt.has("--cached") || opt.has("--staged")
	if len(args) > 2 || cached && len(args) > 1 || opt.has("--name-only") && opt.has("--name-status") {
		return errors.New("invalid diff arguments")
	}
	var stage int
	for n, flag := range []string{"--base", "--ours", "--theirs"} {
		if opt.has(flag) {
			if stage != 0 || cached || len(args) != 0 {
				return errors.New("choose a single conflict stage for the worktree diff")
			}
			stage = n + 1
		}
	}
	snapshotOf := func(name string) (snapshot, error) {
		id, err := r.resolve(name)
		if err != nil {
			return nil, err
		}
		return r.files(id)
	}
	var a, b snapshot
	var err error
	if len(args) > 0 {
		a, err = snapshotOf(args[0])
	} else if cached {
		_, tip, e := r.head()
		if e != nil {
			return e
		}
		a, err = r.files(tip)
	}
	if err != nil {
		return err
	}
	if len(args) == 2 {
		b, err = snapshotOf(args[1])
		if err != nil {
			return err
		}
		return r.diffTrees(w, opt, a, b, nil, nil, paths...)
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	b = snapshot{}
	unmerged := map[string]bool{}
	for p, list := range idx.entries {
		rec := idx.normal(p)
		if rec.id != "" && !rec.intent {
			b[p] = rec.entry
		}
		if list[0].stage > 0 {
			unmerged[p] = true
			if !cached {
				side := stage
				if side == 0 {
					side = 2
				}
				if e := indexStages(list)[side-1]; e.id != "" {
					b[p] = e
				}
			}
		}
	}
	if a == nil {
		a = b
	}
	if cached {
		return r.diffTrees(w, opt, a, b, nil, unmerged, paths...)
	}
	return r.diffTrees(w, opt, a, b, idx, unmerged, paths...)
}

func (r *repo) diffTrees(w io.Writer, opt options, before, after snapshot, idx *index, unmerged map[string]bool, paths ...string) error {
	if !opt.has("--diff-algorithm") && r.setting("diff", "algorithm") != "" {
		if opt == nil {
			opt = options{}
		}
		opt["--diff-algorithm"] = r.setting("diff", "algorithm")
	}
	context, err := diffSetup(opt)
	if err != nil {
		return err
	}
	var stats diffSummary
	show := opt.has("-p") || opt.has("--patch") || !(opt.has("--stat") || opt.has("--shortstat") || opt.has("--numstat"))
	if opt.has("--quiet") {
		w = io.Discard
	}
	different := false
	threshold, err := r.renameThreshold("diff", opt)
	if err != nil {
		return err
	}
	var source *attributeSource
	seen := map[string]bool{}
	for p := range before {
		seen[p] = true
	}
	for p := range after {
		seen[p] = true
	}
	for p := range unmerged {
		seen[p] = true
	}
	if idx != nil {
		for p := range idx.entries {
			seen[p] = true
		}
		source = r.attributesFor(idx.attrSource(), fromWork)
	} else {
		source = r.attributesFor(after, fromTree)
	}
	r.attr = source
	copies := map[string]bool{}
	renamed := map[string]rename{}
	if idx == nil {
		deleted, added := snapshot{}, snapshot{}
		for name := range seen {
			if unmerged[name] {
				continue
			}
			if after[name].id == "" {
				deleted[name] = before[name]
			} else if before[name].id == "" {
				added[name] = after[name]
			}
		}
		pairs, err := r.renames(deleted, added, threshold, "diff")
		if err != nil {
			return err
		}
		for src, m := range pairs {
			delete(seen, src)
			renamed[m.to] = m
		}
		if opt.has("--find-copies") || opt.has("--find-copies-harder") {
			limit, e := r.renameThreshold("diff", options{"--find-renames": opt["--find-copies"]})
			if e != nil {
				return e
			}
			candidates := snapshot{}
			byID := map[string]string{}
			for _, p := range keys(before) {
				if before[p] != after[p] || opt.has("--find-copies-harder") {
					candidates[p] = before[p]
					byID[before[p].id] = p
				}
			}
			for _, p := range keys(added) {
				if renamed[p].to != "" {
					continue
				}
				if src := byID[added[p].id]; src != "" && (before[src].mode == added[p].mode || regular(before[src]) && regular(added[p])) {
					renamed[p] = rename{src, p, 100}
					copies[p] = true
					continue
				}
				if len(candidates) > 50000/len(added) {
					continue
				}
				matched, e := r.renames(candidates, snapshot{p: added[p]}, limit, "diff")
				if e != nil {
					return e
				}
				for _, m := range matched {
					renamed[p] = m
					copies[p] = true
				}
			}
		}
	}
	match := func(name string) bool {
		if len(paths) == 0 {
			return true
		}
		key := r.pathKey(name)
		for _, prefix := range paths {
			if glob, _ := path.Match(prefix, key); glob || prefix == "" || prefix == key || strings.HasPrefix(key, prefix+"/") {
				return true
			}
		}
		return false
	}
	problems := false
	for _, p := range keys(seen) {
		src := p
		move, renaming := renamed[p]
		if renaming {
			src = move.from
		}
		if !match(src) && !match(p) {
			continue
		}
		a, b := before[src], after[p]
		var left, right []byte
		if idx != nil {
			rec := idx.normal(p)
			if rec.skip || rec.assume {
				if b == a {
					continue
				}
				if b.id != "" {
					obj, err := r.read(b.id)
					if err != nil {
						return err
					}
					right = obj.data
				}
			} else if len(idx.entries[p]) > 0 {
				b, right, err = r.readWork(p, b, false, false)
				if err != nil {
					return err
				}
			}
		}
		// Plumbing reports paths with uninitialized stat fields after
		// read-tree, until update-index --refresh validates the worktree.
		statDirty := false
		if idx != nil && a == b && b.id != "" && opt.has("stat-only") {
			rec := idx.normal(p)
			statDirty = !rec.skip && !rec.assume && rec.stat[2] == 0 && rec.stat[3] == 0 && rec.stat[9] == 0 && len(right) > 0
		}
		if a == b && !renaming && !unmerged[p] && !statDirty {
			continue
		}
		if opt.has("--name-only") || opt.has("--name-status") || opt.has("--raw") {
			different = true
			z := opt.has("-z")
			sep, end := "\t", "\n"
			if z {
				sep = "\x00"
				end = sep
			}
			if !opt.has("--name-only") {
				code := string(difference(a, b))
				if statDirty {
					code = "M"
				}
				if unmerged[p] {
					code = "U"
				} else if renaming {
					code = fmt.Sprintf("R%03d", move.score)
					if copies[p] {
						code = "C" + code[1:]
					}
				}
				if opt.has("--raw") {
					hash := b.id
					if idx != nil && (b != after[p] || statDirty) {
						hash = ""
					}
					fmt.Fprintf(w, ":%06o %06o %s %s ", a.mode, b.mode, r.logOID(a.id), r.logOID(hash))
				}
				fmt.Fprint(w, code, sep)
				if renaming {
					fmt.Fprint(w, r.machinePath(src, z), sep)
				}
			}
			fmt.Fprint(w, r.machinePath(p, z), end)
			continue
		}
		if unmerged[p] {
			if !opt.has("--check") {
				fmt.Fprintln(w, "* Unmerged path", p)
			}
			if idx == nil || a == b {
				continue
			}
		}
		if a.mode == 0160000 {
			left = gitlinkText(a)
		} else if a.id != "" {
			o, err := r.read(a.id)
			if err != nil {
				return err
			}
			left = o.data
		}
		if b.mode == 0160000 {
			right = gitlinkText(b)
		} else if b.id != "" && idx == nil {
			o, err := r.read(b.id)
			if err != nil {
				return err
			}
			right = o.data
		}
		if opt.has("difftool") {
			if err := r.diffTool(opt, p, left, right, w); err != nil {
				return err
			}
			continue
		}
		attrs, err := source.collect(p)
		if err != nil {
			return err
		}
		binary := attrs["diff"] == "-" || attrs["diff"] != "+" && (bytes.IndexByte(left, 0) >= 0 || bytes.IndexByte(right, 0) >= 0)
		if opt.has("--check") {
			if !binary && checkPatch(w, p, left, right, attrs) {
				problems = true
			}
			continue
		}
		var edits []lineEdit
		var old []string
		if !binary && a.id != b.id {
			old = lines(left)
			edits = changes(old, lines(right), opt)
		}
		if len(edits) == 0 && !binary && !renaming && a.mode == b.mode {
			continue
		}
		different = true
		add, del := 0, 0
		for _, e := range edits {
			add += len(e.replacement)
			del += e.end - e.start
		}
		name := p
		if renaming {
			name = src + " => " + p
		}
		stats.file(w, name, add, del, binary, opt)
		if !show {
			continue
		}
		from, to := quotePatch("a/"+src), quotePatch("b/"+p)
		fmt.Fprintln(w, paint("diff --git "+from+" "+to, "1", opt))
		switch {
		case a.id == "":
			fmt.Fprintf(w, "new file mode %o\n", b.mode)
			from = "/dev/null"
		case b.id == "":
			fmt.Fprintf(w, "deleted file mode %o\n", a.mode)
			to = "/dev/null"
		case a.mode != b.mode:
			fmt.Fprintf(w, "old mode %o\nnew mode %o\n", a.mode, b.mode)
		}
		if renaming {
			kind := "rename"
			if copies[p] {
				kind = "copy"
			}
			fmt.Fprintf(w, "similarity index %d%%\n%s from %s\n%s to %s\n", move.score, kind, quotePatch(src), kind, quotePatch(p))
		}
		if a.id == b.id {
			continue
		}
		id := func(e entry) string {
			s := e.id
			if s == "" {
				s = r.zero()
			}
			if opt.has("--binary") || opt.has("--full-index") {
				return s
			}
			return s[:7]
		}
		fmt.Fprintf(w, "index %s..%s", id(a), id(b))
		if a.mode == b.mode {
			fmt.Fprintf(w, " %o", a.mode)
		}
		fmt.Fprintln(w)
		if binary {
			if opt.has("--binary") {
				if err := binaryPatch(w, left, right); err != nil {
					return err
				}
			} else {
				fmt.Fprintf(w, "Binary files %s and %s differ\n", from, to)
			}
			continue
		}
		if len(edits) > 0 {
			fmt.Fprintln(w, paint("--- "+from, "1", opt))
			fmt.Fprintln(w, paint("+++ "+to, "1", opt))
			for _, h := range hunks(len(old), edits, context) {
				h.print(w, old, opt)
			}
		}
	}
	stats.total(w, opt)
	if different && (opt.has("--exit-code") || opt.has("--quiet")) {
		return ErrNoMatch
	}
	if problems {
		return errors.New("patch check failed")
	}
	return nil
}

// Report only new problem lines. Existing whitespace and old conflict-like
// examples in the common text should not block reviewing a resolution.
func checkPatch(w io.Writer, name string, old, next []byte, attrs attributes) bool {
	size := 7
	if n, err := strconv.Atoi(strings.TrimPrefix(attrs["conflict-marker-size"], "=")); err == nil && n > 0 && n <= 1024 {
		size = n
	}
	bad, offset := false, 0
	for _, edit := range lineEdits(lines(old), lines(next)) {
		for i, line := range edit.replacement {
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			problem := ""
			if strings.HasSuffix(line, " ") || strings.HasSuffix(line, "\t") {
				problem = "trailing whitespace"
			}
			if len(line) >= size && strings.ContainsRune("<=>|", rune(line[0])) && strings.Count(line[:size], line[:1]) == size && (len(line) == size || line[size] == ' ' || line[size] == '\t') {
				problem = "leftover conflict marker"
			}
			if problem != "" {
				bad = true
				fmt.Fprintf(w, "%s:%d: %s\n", name, edit.start+offset+i+1, problem)
			}
		}
		offset += len(edit.replacement) - (edit.end - edit.start)
	}
	return bad
}

func lines(data []byte) []string {
	parts := strings.SplitAfter(string(data), "\n")
	if parts[len(parts)-1] == "" {
		return parts[:len(parts)-1]
	}
	return parts
}
