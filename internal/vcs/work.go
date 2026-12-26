package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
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
	case st.Mode().IsRegular():
		if r.paths().fileMode && st.Mode()&0111 != 0 || !r.paths().fileMode && prior.mode == 0100755 {
			mode = 0100755
		}
		data, err = os.ReadFile(file)
		if err == nil {
			data, err = r.clean(name, data, prior, renormalize, check)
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
	return entry{mode, (object{"blob", data}).id()}, data, nil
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
			if reserved(d.Name()) || exists(filepath.Join(p, ".git")) || exists(filepath.Join(p, metadata)) {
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
			if name != "" && (exists(r.work(name+"/.git")) || exists(r.work(name+"/"+metadata))) {
				return fmt.Errorf("nested repository: %s", name)
			}
			prefix := r.pathKey(name)
			for k, orig := range known {
				if name != "" && k != prefix && !strings.HasPrefix(k, prefix+"/") {
					continue
				}
				rec := idx.normal(orig)
				if rec.skip || rec.assume || intent || rec.mode == 0160000 {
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
		e.id, err = r.put(object{"blob", data})
		if err != nil {
			return err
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

func (r *repo) status(out io.Writer, short bool) error {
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
	changes := map[string]string{}
	tracked := map[string]bool{}
	for name, list := range idx.entries {
		tracked[r.pathKey(name)] = true
		if len(list) > 1 || list[0].stage != 0 {
			changes[name] = conflictCode(list)
			delete(before, name)
			continue
		}
		e := list[0].entry
		disk := e
		if !list[0].skip && !list[0].assume {
			disk, err = r.disk(name, e)
			if err != nil {
				return err
			}
		}
		x, y := difference(before[name], e), difference(e, disk)
		if list[0].intent {
			x = ' '
			y = 'A'
			if disk.id == "" {
				y = 'D'
			}
		}
		if x != ' ' || y != ' ' {
			changes[name] = string([]byte{x, y})
		}
		delete(before, name)
	}
	for name := range before {
		changes[name] = "D "
	}
	rules := ignoreRules{}
	err = r.walk("", func(name string) error {
		if !tracked[r.pathKey(name)] && !r.ignored(name, rules) {
			changes[name] = "??"
		}
		return nil
	})
	if err != nil {
		return err
	}
	names := keys(changes)
	if short {
		for _, n := range names {
			fmt.Fprintf(out, "%s %s\n", changes[n], n)
		}
		return nil
	}
	if branch == "HEAD" {
		fmt.Fprintln(out, "HEAD detached at", tip[:7])
	} else {
		fmt.Fprintf(out, "On branch %s\n", strings.TrimPrefix(branch, "refs/heads/"))
	}
	if tip == "" {
		fmt.Fprintln(out, "No commits yet")
	}
	types := map[byte]string{'A': "new file", 'D': "deleted", 'M': "modified", 'U': "unmerged"}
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
				fmt.Fprintf(out, "  %s: %s\n", types[xy[i]], n)
			}
		}
	}
	if len(changes) == 0 {
		fmt.Fprintln(out, "nothing to commit, working tree clean")
	}
	return nil
}

func (r *repo) diff(w io.Writer, cached, namesOnly bool) error {
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	staged, err := idx.state()
	if err != nil {
		return err
	}
	before := staged
	if cached {
		_, tip, err := r.head()
		if err != nil {
			return err
		}
		before, err = r.files(tip)
		if err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for p := range staged {
		seen[p] = true
	}
	for p := range before {
		seen[p] = true
	}
	if !cached {
		for p := range idx.entries {
			if idx.normal(p).intent {
				seen[p] = true
			}
		}
	}
	source := r.attributesFor(idx.attrSource(), fromWork)
	r.attr = source
	for _, p := range keys(seen) {
		a, b := before[p], staged[p]
		var left, right []byte
		if !cached {
			rec := idx.normal(p)
			if rec.skip || rec.assume {
				continue
			}
			b, right, err = r.readWork(p, a, false, false)
			if err != nil {
				return err
			}
		}
		if a == b {
			continue
		}
		if namesOnly {
			fmt.Fprintln(w, p)
			continue
		}
		if a.id != "" {
			o, err := r.read(a.id)
			if err != nil {
				return err
			}
			left = o.data
		}
		if b.id != "" && cached {
			o, err := r.read(b.id)
			if err != nil {
				return err
			}
			right = o.data
		}
		attrs, err := source.collect(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "diff --git a/%s b/%s\n", p, p)
		if attrs["diff"] == "-" || attrs["diff"] != "+" && (bytes.IndexByte(left, 0) >= 0 || bytes.IndexByte(right, 0) >= 0) {
			fmt.Fprintln(w, "Binary files differ")
			continue
		}
		from, to := "a/"+p, "b/"+p
		if a.id == "" {
			from = "/dev/null"
		}
		if b.id == "" {
			to = "/dev/null"
		}
		old, new := lines(left), lines(right)
		start, end := 0, 0
		for start < len(old) && start < len(new) && old[start] == new[start] {
			start++
		}
		for end < len(old)-start && end < len(new)-start && old[len(old)-1-end] == new[len(new)-1-end] {
			end++
		}
		lead, tail := min(3, start), min(3, end)
		a0, b0 := start-lead+1, start-lead+1
		if len(old) == 0 {
			a0 = 0
		}
		if len(new) == 0 {
			b0 = 0
		}
		fmt.Fprintf(w, "--- %s\n+++ %s\n@@ -%d,%d +%d,%d @@\n", from, to, a0, len(old)-start-end+lead+tail, b0, len(new)-start-end+lead+tail)
		printLines := func(prefix string, ll []string) {
			for _, s := range ll {
				fmt.Fprint(w, prefix, s)
				if !strings.HasSuffix(s, "\n") {
					fmt.Fprint(w, "\n\\ No newline at end of file\n")
				}
			}
		}
		printLines(" ", old[start-lead:start])
		printLines("-", old[start:len(old)-end])
		printLines("+", new[start:len(new)-end])
		printLines(" ", old[len(old)-end:len(old)-end+tail])
	}
	return nil
}

func lines(data []byte) []string {
	parts := strings.SplitAfter(string(data), "\n")
	if parts[len(parts)-1] == "" {
		return parts[:len(parts)-1]
	}
	return parts
}
