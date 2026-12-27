package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func checkoutMode(mode uint32) bool {
	return mode == 0100644 || mode == 0100755 || mode == 0120000 || mode == 0160000
}
func (r *repo) symlinks() bool { return r.boolean("core", "symlinks", runtime.GOOS != "windows") }
func regularText(file string) (string, error) {
	st, err := os.Lstat(file)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return "", fmt.Errorf("expected regular file %s", file)
	}
	b, err := os.ReadFile(file)
	return strings.TrimRight(string(b), "\r\n"), err
}
func linkTarget(file, rel string) (string, error) {
	if rel == "" || unsafeText(rel) {
		return "", errors.New("invalid gitdir path")
	}
	if !filepath.IsAbs(rel) {
		rel = filepath.Join(filepath.Dir(file), rel)
	}
	return canonical(rel)
}
func followGitfile(file string) (string, string, error) {
	line, err := regularText(file)
	if err != nil {
		return "", "", err
	}
	p, ok := strings.CutPrefix(line, "gitdir: ")
	if !ok {
		return "", "", errors.New("invalid gitfile")
	}
	dir, err := linkTarget(file, p)
	if err != nil {
		return "", "", err
	}
	c := filepath.Join(dir, "commondir")
	if !exists(c) {
		return dir, "", nil
	}
	raw, err := regularText(c)
	if err != nil {
		return "", "", err
	}
	common, err := linkTarget(c, raw)
	if err != nil {
		return "", "", err
	}
	backlink := filepath.Join(dir, "gitdir")
	raw, err = regularText(backlink)
	if err != nil {
		return "", "", err
	}
	target, err := linkTarget(backlink, raw)
	if err != nil || key(target) != key(file) || key(filepath.Dir(dir)) != key(filepath.Join(common, "worktrees")) {
		return "", "", errors.New("inconsistent worktree pointers")
	}
	return dir, common, nil
}

type worktreeInfo struct {
	dir, root, head, branch string
	locked, missing         bool
}

func (r *repo) worktreeList() ([]worktreeInfo, error) {
	common := r.commonDir()
	dirs := []string{common}
	if st, e := os.Lstat(r.file("worktrees")); e == nil && (!st.IsDir() || st.Mode()&os.ModeSymlink != 0) {
		return nil, errors.New("unsafe worktrees directory")
	}
	links, err := os.ReadDir(r.file("worktrees"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, l := range links {
		if !l.IsDir() {
			return nil, errors.New("invalid worktree registration")
		}
		dirs = append(dirs, r.file("worktrees/"+l.Name()))
	}
	var list []worktreeInfo
	for i, d := range dirs {
		wt := worktreeInfo{dir: d, root: filepath.Dir(common)}
		if i == 0 && configValue(filepath.Join(common, "config"), "core", "bare") == "true" {
			wt.root = common
		}
		if i > 0 {
			marker, err := regularText(filepath.Join(d, "gitdir"))
			if err != nil {
				return nil, err
			}
			if !filepath.IsAbs(marker) || (filepath.Base(marker) != ".git" && filepath.Base(marker) != metadata) {
				return nil, errors.New("invalid worktree path")
			}
			wt.root = filepath.Dir(marker)
			_, err = os.Lstat(marker)
			wt.missing = os.IsNotExist(err)
			wt.locked = exists(filepath.Join(d, "locked"))
		}
		view := &repo{tables: r.tables, sha256: r.sha256, root: wt.root, dir: d, common: common}
		wt.branch, wt.head, err = view.head()
		if err != nil {
			return nil, err
		}
		list = append(list, wt)
	}
	return list, nil
}
func (r *repo) branchAvailable(ref string) error {
	if ref == "HEAD" || !exists(r.file("worktrees")) {
		return nil
	}
	list, err := r.worktreeList()
	if err != nil {
		return err
	}
	for _, wt := range list {
		if key(wt.dir) != key(r.dir) && wt.branch == ref && key(wt.root) != key(r.commonDir()) {
			return fmt.Errorf("branch checked out at %s", wt.root)
		}
	}
	return nil
}
func (r *repo) addWorktree(dest, start string, opt options) error {
	branch := opt["-b"]
	if opt.has("--detach") && opt.has("-b") {
		return errors.New("cannot create a branch when detaching")
	}
	if start == "" {
		start = "HEAD"
		if branch == "" && !opt.has("--detach") {
			branch = filepath.Base(filepath.Clean(dest))
			if id, _ := r.ref(headsPrefix + branch); id != "" {
				start = branch
				branch = ""
			}
		}
	}
	id, err := r.commitID(start)
	if err != nil {
		return err
	}
	ref := "HEAD"
	if branch != "" {
		ref, err = branchRef(branch)
		if err != nil {
			return err
		}
		old, err := r.ref(ref)
		if err != nil || old != "" {
			return errors.New("branch already exists")
		}
	} else if !opt.has("--detach") {
		target := headsPrefix + strings.TrimPrefix(start, headsPrefix)
		if oid, _ := r.ref(target); oid == id {
			ref = target
		}
	}
	if ref != "HEAD" {
		h, _, err := r.head()
		if err != nil {
			return err
		}
		if h == ref && !r.bare {
			return errors.New("branch already checked out")
		}
		if err = r.branchAvailable(ref); err != nil {
			return err
		}
	}
	if err = os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	root, err := canonical(dest)
	if err != nil || unsafeText(root) {
		return errors.New("invalid worktree path")
	}
	children, err := os.ReadDir(root)
	if err != nil || len(children) > 0 {
		return errors.New("worktree destination must be empty")
	}
	if rel, _ := filepath.Rel(r.commonDir(), root); filepath.IsLocal(rel) {
		return errors.New("cannot create worktree inside metadata")
	}
	common := r.commonDir()
	if err = mkdirDurable(r.file("worktrees")); err != nil {
		return err
	}
	admin, err := os.MkdirTemp(r.file("worktrees"), "wt-")
	if err != nil {
		return err
	}
	marker := filepath.Join(root, ".git")
	if filepath.Base(common) == metadata {
		marker = filepath.Join(root, metadata)
	}
	success := false
	defer func() {
		if !success && !exists(filepath.Join(admin, journalDir)) {
			if text, e := regularText(marker); e == nil && text == "gitdir: "+filepath.ToSlash(admin) {
				os.Remove(marker)
			}
			os.RemoveAll(admin)
		}
	}()
	child := &repo{tables: r.tables, sha256: r.sha256, dir: admin, root: root, common: common, shallow: r.shallow, promisor: r.promisor, filter: r.filter}
	for n, s := range map[string]string{"gitdir": filepath.ToSlash(marker), "commondir": "../..", "HEAD": id} {
		if err = write(child.file(n), s+"\n"); err != nil {
			return err
		}
	}
	if r.tables {
		local := &repo{dir: admin, sha256: r.sha256}
		if err = local.initTable(headsPrefix + "revfloe-unborn"); err != nil {
			return err
		}
	}
	if opt.has("--lock") {
		if err = write(child.file("locked"), opt["--reason"]+"\n"); err != nil {
			return err
		}
	}
	if err = writeSynced(marker, []byte("gitdir: "+filepath.ToSlash(admin)+"\n"), 0644); err != nil {
		return err
	}
	files, err := child.files(id)
	if err != nil {
		return err
	}
	err = child.mutate("worktree add", func() error {
		if err := child.branchAvailable(ref); err != nil {
			return err
		}
		return child.transition(snapshot{}, files, nil, false, func() error {
			if branch != "" {
				if err := child.moveRef(ref, "", id, "branch: Created from "+start, false); err != nil {
					return err
				}
			}
			return child.setHead(ref, id, id, "worktree: created from "+start)
		})
	})
	success = err == nil
	return err
}

func (r *repo) worktreeCommand(a []string, opt options, w io.Writer) error {
	if len(a) == 0 {
		a = []string{"list"}
	}
	if a[0] == "add" && (len(a) == 2 || len(a) == 3) {
		start := ""
		if len(a) > 2 {
			start = a[2]
		}
		return r.addWorktree(a[1], start, opt)
	}
	list, err := r.worktreeList()
	if err != nil {
		return err
	}
	for i, t := range list {
		if a[0] == "list" {
			label := "branch " + t.branch
			if t.branch == "HEAD" {
				label = "detached"
			}
			if opt.has("--porcelain") {
				fmt.Fprintf(w, "worktree %s\nHEAD %s\n%s\n", filepath.ToSlash(t.root), r.logOID(t.head), label)
				if t.locked {
					fmt.Fprintln(w, "locked")
				}
				if t.missing {
					fmt.Fprintln(w, "prunable")
				}
				fmt.Fprintln(w)
			} else {
				fmt.Fprintf(w, "%s  %.10s [%s]", t.root, t.head, strings.TrimPrefix(label, "branch refs/heads/"))
				if t.locked {
					fmt.Fprint(w, " locked")
				}
				fmt.Fprintln(w)
			}
			continue
		}
		if i == 0 {
			continue
		}
		if a[0] == "prune" {
			if t.missing && !t.locked && !exists(filepath.Join(t.dir, journalDir)) {
				fmt.Fprintln(w, "Pruning", t.root)
				if !opt.has("--dry-run") && !opt.has("-n") {
					if err = os.RemoveAll(t.dir); err != nil {
						return err
					}
				}
			}
			continue
		}
		if len(a) != 2 {
			break
		}
		root, err := canonical(a[1])
		if err != nil || key(root) != key(t.root) {
			continue
		}
		child, err := openRepo(root, false)
		if err != nil || key(child.dir) != key(t.dir) {
			return errors.New("invalid worktree link")
		}
		switch a[0] {
		case "lock":
			return writeSynced(child.file("locked"), []byte(opt["--reason"]+"\n"), 0644)
		case "unlock":
			return os.Remove(child.file("locked"))
		case "remove":
			if t.locked || key(t.dir) == key(r.dir) {
				return errors.New("cannot remove locked or current worktree")
			}
			files, err := child.files(t.head)
			if err != nil {
				return err
			}
			// Never recursively delete user directories. Only remove verified tracked files.
			marker := ".git"
			if filepath.Base(r.commonDir()) == metadata {
				marker = metadata
			}
			dirs := []string{}
			err = filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
				if e != nil {
					return e
				}
				if root == p {
					return nil
				}
				rel, err := filepath.Rel(root, p)
				if err != nil {
					return err
				}
				if d.IsDir() {
					dirs = append(dirs, p)
					return nil
				}
				if rel != marker && files[filepath.ToSlash(rel)].id == "" {
					return fmt.Errorf("untracked path: %s", rel)
				}
				return nil
			})
			if err != nil {
				return err
			}
			if err = child.mutate("worktree remove", func() error { return child.transition(files, snapshot{}, nil, false, func() error { return nil }) }); err != nil {
				return err
			}
			if err = os.Remove(filepath.Join(root, marker)); err != nil {
				return err
			}
			for j := len(dirs) - 1; j >= 0; j-- {
				_ = os.Remove(dirs[j])
			}
			if err = os.RemoveAll(t.dir); err != nil {
				return err
			}
			_ = os.Remove(r.file("worktrees"))
			return os.Remove(root)
		}
	}
	if a[0] == "list" || a[0] == "prune" {
		return nil
	}
	return errors.New("expected worktree add, list, lock, unlock, remove or prune with a valid path")
}
