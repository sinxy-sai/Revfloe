package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

func (r *repo) updateIndex(args []string, opt options, out io.Writer) error {
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	if opt.has("--replace") || opt.has("--index-info") || opt.has("--cacheinfo") || opt.has("--add") || opt.has("--remove") || opt.has("--force-remove") || opt.has("--refresh") || opt.has("--stdin") || len(args) > 0 && len(opt) == 0 {
		return r.updateEntries(idx, args, opt)
	}
	if opt.has("--show-index-version") {
		if len(args) > 0 || len(opt) > 1 {
			return errors.New("unexpected arguments for --show-index-version")
		}
		fmt.Fprintln(out, idx.version)
		return nil
	}
	split := opt.has("--split-index") || opt.has("--no-split-index")
	if split {
		if opt.has("--split-index") && opt.has("--no-split-index") {
			return errors.New("conflicting split index flags")
		}
		idx.split = opt.has("--split-index")
		idx.shared = nil
	}
	if opt.has("--index-version") {
		v, err := strconv.Atoi(opt["--index-version"])
		if err != nil || v < 2 || v > 4 {
			return errors.New("index version must be 2, 3 or 4")
		}
		idx.version = uint32(v)
	}
	changeFlags := opt.has("--assume-unchanged") || opt.has("--no-assume-unchanged") || opt.has("--skip-worktree") || opt.has("--no-skip-worktree") || opt.has("--chmod")
	if (len(args) > 0) != changeFlags || !changeFlags && !split && !opt.has("--index-version") {
		return errors.New("specify an index version or flags and file paths")
	}
	if opt.has("--skip-worktree") && opt.has("--no-skip-worktree") || opt.has("--assume-unchanged") && opt.has("--no-assume-unchanged") {
		return errors.New("conflicting index flags")
	}
	names := map[string]string{}
	for name := range idx.entries {
		names[r.pathKey(name)] = name
	}
	for _, p := range args {
		rel, err := r.relative(p)
		if err != nil {
			return err
		}
		name := names[r.pathKey(rel)]
		item := idx.normal(name)
		if item.id == "" || item.intent {
			return fmt.Errorf("expected a stage-zero tracked file: %s", p)
		}
		// The file may have changed while its stat cache was ignored.
		// Clearing either flag must invalidate even same-size, same-mtime edits.
		if item.skip && opt.has("--no-skip-worktree") || item.assume && opt.has("--no-assume-unchanged") {
			item.stat = [10]uint32{}
		}
		if opt.has("--skip-worktree") || opt.has("--no-skip-worktree") {
			item.skip = opt.has("--skip-worktree")
		}
		if opt.has("--assume-unchanged") || opt.has("--no-assume-unchanged") {
			item.assume = opt.has("--assume-unchanged")
		}
		if opt.has("--chmod") {
			if item.mode != 0100644 && item.mode != 0100755 {
				return errors.New("chmod requires regular files")
			}
			switch opt["--chmod"] {
			case "+x":
				item.mode = 0100755
			case "-x":
				item.mode = 0100644
			default:
				return errors.New("expected --chmod=+x or --chmod=-x")
			}
		}
		idx.entries[name][0] = item
	}
	return r.saveIndex(idx)
}

func (r *repo) listFiles(opt options, args []string, out io.Writer) error {
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	var paths []string
	for _, arg := range args {
		var name string
		if strings.ContainsAny(arg, "*?[") {
			pattern := filepath.ToSlash(arg)
			first := strings.IndexAny(pattern, "*?[")
			cut := strings.LastIndexByte(pattern[:first], '/') + 1
			dir := pattern[:cut]
			if dir == "" {
				dir = "."
			}
			// Resolve only the literal directory. Temporary directories can
			// use a Windows 8.3 alias, and '*' is not a valid disk filename.
			base, e := r.relative(dir)
			if e != nil {
				return e
			}
			name = path.Join(base, pattern[cut:])
			if name == ".." || strings.HasPrefix(name, "../") {
				return fmt.Errorf("invalid pathspec: %s", arg)
			}
		} else {
			name, err = r.relative(arg)
		}
		if err != nil {
			return err
		}
		paths = append(paths, r.pathKey(name))
	}
	matches := func(name string) bool {
		k := r.pathKey(name)
		for _, p := range paths {
			if glob, _ := path.Match(p, k); glob || p == "" || p == k || strings.HasPrefix(k, p+"/") {
				return true
			}
		}
		return len(paths) == 0
	}
	src := r.attributesFor(idx.attrSource(), fromWork)
	terminator := "\n"
	if opt.has("-z") {
		terminator = "\x00"
	}
	if opt.has("--resolve-undo") {
		for _, name := range keys(idx.undo) {
			if matches(name) {
				for _, rec := range idx.undo[name] {
					fmt.Fprintf(out, "%06o %s %d\t%s%s", rec.mode, rec.id, rec.stage, name, terminator)
				}
			}
		}
		return nil
	}
	if opt.has("--sparse") {
		idx, err = r.compactIndex(idx)
		if err != nil {
			return err
		}
	}
	others := opt.has("--others") || opt.has("-o")
	modified := opt.has("--modified") || opt.has("-m")
	deleted := opt.has("--deleted") || opt.has("-d")
	cached := opt.has("--cached") || opt.has("-c") || !others && !modified && !deleted
	if others {
		rules := ignoreRules{}
		var names []string
		tracked := map[string]bool{}
		for p := range idx.entries {
			tracked[r.pathKey(p)] = true
		}
		if err = r.walk("", func(p string) error {
			if matches(p) && !tracked[r.pathKey(p)] && (!opt.has("--exclude-standard") || !r.ignored(p, rules)) {
				names = append(names, p)
			}
			return nil
		}); err != nil {
			return err
		}
		for _, p := range names {
			fmt.Fprint(out, r.machinePath(p, opt.has("-z")), terminator)
		}
	}
	if opt.has("--error-unmatch") {
		for _, p := range paths {
			found := false
			for name := range idx.entries {
				k := r.pathKey(name)
				if glob, _ := path.Match(p, k); glob || p == "" || p == k || strings.HasPrefix(k, p+"/") {
					found = true
					break
				}
			}
			if !found {
				return ErrNoMatch
			}
		}
	}
	if !cached && !modified && !deleted {
		return nil
	}
	unmerged := opt.has("-u") || opt.has("--unmerged")
	for _, name := range keys(idx.entries) {
		if !matches(name) {
			continue
		}
		if !cached {
			rec := idx.normal(name)
			if rec.skip || rec.assume {
				continue
			}
			disk, e := r.disk(name, rec.entry)
			if e != nil {
				return e
			}
			if !(deleted && disk.id == "" || modified && disk != rec.entry) {
				continue
			}
		}
		for _, rec := range idx.entries[name] {
			if unmerged && rec.stage == 0 {
				continue
			}
			if opt.has("-t") || opt.has("-v") {
				flag := "H"
				if rec.skip {
					flag = "S"
				} else if rec.stage != 0 {
					flag = "M"
				}
				if opt.has("-v") && rec.assume {
					flag = strings.ToLower(flag)
				}
				fmt.Fprint(out, flag, " ")
			}
			if opt.has("-s") || opt.has("--stage") || unmerged {
				fmt.Fprintf(out, "%06o %s %d\t", rec.mode, rec.id, rec.stage)
			}
			if opt.has("--eol") {
				input, working := "", ""
				if rec.mode == 0100644 || rec.mode == 0100755 {
					obj, err := r.read(rec.id)
					if err != nil {
						return err
					}
					input = inspectLines(obj.data).String()
					if err = r.checkPath(name); err != nil {
						return err
					}
					p := r.work(name)
					if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
						raw, err := os.ReadFile(p)
						if err != nil {
							return err
						}
						working = inspectLines(raw).String()
					}
				}
				attrs, err := src.collect(name)
				if err != nil {
					return err
				}
				cfg, err := r.conversion(attrs)
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "i/%-5s w/%-5s attr/%-17s\t", input, working, cfg.description)
			}
			fmt.Fprint(out, name, terminator)
		}
	}
	return nil
}

func hashObject(name string, opt options, out io.Writer) error {
	var raw []byte
	var err error
	if opt.has("--stdin") {
		raw, err = readData(os.Stdin)
	} else {
		raw, err = os.ReadFile(name)
	}
	if err != nil {
		return err
	}
	kind := opt.get("-t", "blob")
	switch kind {
	case "blob", "tree", "commit", "tag":
	default:
		return errors.New("invalid object type")
	}
	if opt.has("--no-filters") && opt.has("--path") {
		return errors.New("choose --path or --no-filters")
	}
	r, err := openRepo(".", true)
	if err != nil && (opt.has("-w") || opt.has("--path") || !errors.Is(err, errNoRepo)) {
		return err
	}
	if r != nil && !r.bare && kind == "blob" && !opt.has("--no-filters") && (!opt.has("--stdin") || opt.has("--path")) {
		rel, err := r.relative(opt.get("--path", name))
		if err != nil && opt.has("--path") {
			return err
		}
		if err == nil {
			idx, err := r.readIndex()
			if err != nil {
				return err
			}
			r.attr = r.attributesFor(idx.attrSource(), fromWork)
			raw, err = r.clean(rel, raw, idx.normal(rel).entry, false, opt.has("-w"))
			if err != nil {
				return err
			}
		}
	}
	obj := object{kind, raw}
	id := r.oid(obj)
	if opt.has("-w") {
		id, err = r.put(obj)
		if err != nil {
			return err
		}
	}
	fmt.Fprintln(out, id)
	return nil
}
