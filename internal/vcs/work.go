package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Resolve actual directory spelling (including Windows 8.3 names), but never
// dereference a symlink passed as the final component of an rm operation.
func (r *repo) relative(name string) (string, error) {
	p, err := filepath.Abs(name)
	if err != nil {
		return "", err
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
	return rel, safeName(rel)
}

func (r *repo) checkPath(name string) error {
	if err := safeName(name); err != nil {
		return err
	}
	for p := filepath.Dir(r.work(name)); p != r.root; p = filepath.Dir(p) {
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
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe parent: %s", p)
		}
	}
	return nil
}

func (r *repo) disk(name string, prior entry, save bool) (entry, error) {
	if err := r.checkPath(name); err != nil {
		return entry{}, err
	}
	file := r.work(name)
	st, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return entry{}, nil
	}
	if err != nil {
		return entry{}, err
	}
	var data []byte
	mode := uint32(0100644)
	switch {
	case st.Mode().IsRegular():
		if runtime.GOOS == "windows" || r.config("core", "filemode") == "false" {
			if prior.mode == 0100755 {
				mode = prior.mode
			}
		} else if st.Mode()&0111 != 0 {
			mode = 0100755
		}
		data, err = os.ReadFile(file)
	case st.Mode()&os.ModeSymlink != 0:
		mode = 0120000
		var target string
		target, err = os.Readlink(file)
		data = []byte(target)
	default:
		return entry{}, fmt.Errorf("not a regular file: %s", name)
	}
	if err != nil {
		return entry{}, err
	}
	// Preserve stored CRLF and binary content. For an existing Windows Git
	// checkout the system configuration may have expanded a known LF blob.
	if mode != 0120000 && bytes.Contains(data, []byte("\r\n")) && bytes.IndexByte(data, 0) < 0 {
		setting := strings.ToLower(r.setting("core", "autocrlf"))
		lf := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		knownLF := setting == "" && runtime.GOOS == "windows" && filepath.Base(r.dir) == ".git" && (object{"blob", lf}).id() == prior.id
		if knownLF || setting == "true" || setting == "input" {
			if prior.id != "" && !knownLF {
				prev, err := r.read(prior.id)
				if err != nil {
					return entry{}, err
				}
				if !bytes.Contains(prev.data, []byte("\r\n")) {
					data = lf
				}
			} else {
				data = lf
			}
		}
	}
	o := object{"blob", data}
	if save {
		id, err := r.put(o)
		return entry{mode, id}, err
	}
	return entry{mode, o.id()}, nil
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
				if ok, _ := path.Match(p, candidate); ok {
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

func (r *repo) add(args []string, force bool) error {
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	known := map[string]string{}
	for n := range idx.entries {
		known[key(n)] = n
	}
	chosen := map[string]string{}
	cache := ignoreRules{}
	for _, arg := range args {
		name, err := r.relative(arg)
		if err != nil {
			return err
		}
		if st, e := os.Lstat(r.work(name)); e == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			if name != "" && (exists(r.work(name+"/.git")) || exists(r.work(name+"/"+metadata))) {
				return fmt.Errorf("nested repository: %s", name)
			}
			for k := range known {
				if name == "" || k == key(name) || strings.HasPrefix(k, key(name)+"/") {
					chosen[k] = ""
				}
			}
			err = r.walk(name, func(p string) error {
				if force || known[key(p)] != "" || !r.ignored(p, cache) {
					chosen[key(p)] = p
				}
				return nil
			})
			if err != nil {
				return err
			}
		} else {
			if !exists(r.work(name)) && known[key(name)] == "" {
				return fmt.Errorf("path not found: %s", name)
			}
			if !force && known[key(name)] == "" && r.ignored(name, cache) {
				return fmt.Errorf("ignored file %s (use -f)", name)
			}
			chosen[key(name)] = name
		}
	}
	for k, name := range chosen {
		original := known[k]
		var prior entry
		if list := idx.entries[original]; len(list) > 0 {
			prior = list[0].entry
		}
		delete(idx.entries, original)
		if name == "" {
			continue
		}
		e, err := r.disk(name, prior, true)
		if err != nil {
			return err
		}
		if e.id != "" {
			idx.entries[name] = []record{r.record(name, e)}
		}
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
			if key(name) == key(rel) || recursive && (rel == "" || strings.HasPrefix(key(name), key(rel)+"/")) {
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
		prior := records[0].entry
		if err = r.checkPath(name); err != nil {
			return err
		}
		if !force && len(records) == 1 && records[0].stage == 0 {
			disk, err := r.disk(name, prior, false)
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
		delete(idx.entries, name)
	}
	if err = r.saveIndex(idx); err != nil {
		return err
	}
	if !cached {
		for name := range selected {
			if err := os.Remove(r.work(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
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
	changes := map[string]string{}
	tracked := map[string]bool{}
	for name, list := range idx.entries {
		tracked[key(name)] = true
		if len(list) > 1 || list[0].stage != 0 {
			changes[name] = "UU"
			delete(before, name)
			continue
		}
		e := list[0].entry
		disk, err := r.disk(name, e, false)
		if err != nil {
			return err
		}
		x, y := difference(before[name], e), difference(e, disk)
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
		if !tracked[key(name)] && !r.ignored(name, rules) {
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
			if (xy == "??") != (i == 2) || i < 2 && xy[i] == ' ' || i == 1 && xy == "UU" {
				continue
			}
			if !shown {
				fmt.Fprintf(out, "\n%s:\n", label)
				shown = true
			}
			if i == 2 {
				fmt.Fprintln(out, " ", n)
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
	for _, p := range keys(seen) {
		a, b := before[p], staged[p]
		if !cached {
			b, err = r.disk(p, a, false)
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
		var left, right []byte
		if a.id != "" {
			o, err := r.read(a.id)
			if err != nil {
				return err
			}
			left = o.data
		}
		if b.id != "" {
			if cached {
				o, err := r.read(b.id)
				if err != nil {
					return err
				}
				right = o.data
			} else {
				if b.mode == 0120000 {
					var link string
					link, err = os.Readlink(r.work(p))
					right = []byte(link)
				} else {
					right, err = os.ReadFile(r.work(p))
				}
				if err != nil {
					return err
				}
			}
		}
		fmt.Fprintf(w, "diff --git a/%s b/%s\n", p, p)
		if bytes.IndexByte(left, 0) >= 0 || bytes.IndexByte(right, 0) >= 0 {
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
