package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Roots that Git and Revfloe may still use, including staged conflict
// resolutions, detached heads and the previous values in reference logs.
func (r *repo) roots(logs, operationState bool) ([]string, error) {
	refs, err := r.refs()
	if err != nil {
		return nil, err
	}
	_, head, err := r.head()
	if err != nil {
		return nil, err
	}
	roots := map[string]bool{}
	add := func(id string) {
		if id != "" && !isZero(id) {
			roots[strings.ToLower(id)] = true
		}
	}
	add(head)
	for id := range r.shallow {
		add(id)
	}
	for name, id := range refs {
		add(id)
		if key, ok := strings.CutPrefix(name, "refs/replace/"); ok && validOID(key) {
			add(key)
		}
	}
	if exists(r.file("index")) {
		idx, err := r.readIndex()
		if err != nil {
			return nil, err
		}
		for _, list := range []map[string][]record{idx.entries, idx.undo} {
			for _, items := range list {
				for _, item := range items {
					if item.mode != 0160000 {
						if r.promisor != "" && blobMode(item.mode) {
							ok, err := r.hasObject(item.id)
							if err != nil {
								return nil, err
							}
							if !ok && r.promised(item.id) {
								continue
							}
						}
						add(item.id)
					}
				}
			}
		}
		for _, id := range idx.sparseTrees {
			add(id)
		}
	}
	if logs {
		names, err := r.logNames()
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			entries, err := r.readLog(name)
			if err != nil {
				return nil, fmt.Errorf("reflog %s: %w", name, err)
			}
			for _, item := range entries {
				add(item.old)
				add(item.new)
			}
		}
	}
	if operationState {
		for _, name := range []string{"ORIG_HEAD", "MERGE_HEAD", "AUTO_MERGE", "CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD", "BISECT_HEAD", "FETCH_HEAD"} {
			data, err := os.ReadFile(r.file(name))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			for _, line := range strings.Split(string(data), "\n") {
				if line == "" {
					continue
				}
				id, _, _ := strings.Cut(line, "\t")
				if !validOID(id) {
					return nil, fmt.Errorf("invalid %s", name)
				}
				add(id)
			}
		}
	}
	return keys(roots), nil
}

func (r *repo) maintenanceSafe() error {
	if exists(r.file(midxPath)) {
		if e := r.verifyMulti(); e != nil {
			return fmt.Errorf("invalid multi-pack-index: %w", e)
		}
	}
	// Refuse deletion when another workspace, an alternate store, or a
	// foreign maintenance mechanism may know about roots we cannot see.
	for _, name := range []string{sequenceFile, bisectFile, replayFile, "worktrees", "rebase-apply", "rebase-merge", "sequencer", "objects/info/alternates", "objects/pack/multi-pack-index.lock", "objects/pack/multi-pack-index.d", "gc.pid", "index.lock", "HEAD.lock", "packed-refs.lock", "shallow.lock"} {
		if _, err := os.Lstat(r.file(name)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("maintenance blocked by %s", name)
		}
	}
	for _, name := range []string{"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		if os.Getenv(name) != "" {
			return fmt.Errorf("maintenance with %s is unsupported", name)
		}
	}
	if r.setting("gc", "recentobjectshook") != "" {
		return errors.New("gc.recentObjectsHook requires Git maintenance")
	}
	for _, name := range []string{"refs", "logs", "objects", "objects/pack", "objects/info"} {
		dir := r.file(name)
		st, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) && name != "objects" && name != "refs" {
			continue
		}
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe repository directory %s", name)
		}
		if name == "refs" || name == "logs" {
			err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if strings.HasSuffix(p, ".lock") || d.Type()&os.ModeSymlink != 0 {
					return fmt.Errorf("unsafe or locked reference: %s", p)
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

type looseObjects map[string]os.FileInfo

func hexName(s string, n int) bool { return len(s) == n && strings.Trim(s, "0123456789abcdef") == "" }

func (r *repo) looseObjects() (looseObjects, error) {
	root := r.file("objects")
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	loose := looseObjects{}
	for _, d := range dirs {
		if !hexName(d.Name(), 2) {
			continue
		}
		if !d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil, errors.New("unsafe object fan-out directory")
		}
		files, err := os.ReadDir(filepath.Join(root, d.Name()))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if !hexName(f.Name(), 2*r.hashSize()-2) {
				continue
			}
			info, err := f.Info()
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() {
				return nil, errors.New("unexpected object file type")
			}
			loose[d.Name()+f.Name()] = info
		}
	}
	return loose, nil
}

func (r *repo) countObjects(verbose, human bool, w io.Writer) error {
	loose, err := r.looseObjects()
	if err != nil {
		return err
	}
	if err = r.loadPacks(); err != nil {
		return err
	}
	var looseSize, packSize int64
	var inPack, duplicates int
	for id, info := range loose {
		looseSize += info.Size()
		if p, _ := r.findPacked(id); p != nil {
			duplicates++
		}
	}
	for _, p := range r.packs {
		inPack += p.n
		packSize += p.size + int64(len(p.data))
	}
	size := func(n int64) string {
		if !human {
			return fmt.Sprint((n + 1023) / 1024)
		}
		for _, u := range []struct {
			size int64
			name string
		}{{1 << 30, "GiB"}, {1 << 20, "MiB"}, {1024, "KiB"}} {
			if n >= u.size {
				return fmt.Sprintf("%.2f %s", float64(n)/float64(u.size), u.name)
			}
		}
		return fmt.Sprintf("%d bytes", n)
	}
	if !verbose {
		unit := " KiB"
		if human {
			unit = ""
		}
		fmt.Fprintf(w, "%d objects, %s%s\n", len(loose), size(looseSize), unit)
	} else {
		fmt.Fprintf(w, "count: %d\nsize: %s\nin-pack: %d\npacks: %d\nsize-pack: %s\nprune-packable: %d\n", len(loose), size(looseSize), inPack, len(r.packs), size(packSize), duplicates)
	}
	return nil
}
