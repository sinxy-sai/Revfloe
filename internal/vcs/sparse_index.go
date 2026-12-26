package vcs

import (
	"encoding/hex"
	"fmt"
	"path"
	"strings"
)

// Keep the logical index expanded for path operations. On disk, only fold
// complete, excluded subtrees. Pins, conflicts and intent entries stay visible.
func (r *repo) compactIndex(idx *index) (*index, error) {
	if !idx.sparse {
		return idx, nil
	}
	expanded := map[string]bool{}
	for p, list := range idx.entries {
		if len(list) == 1 && list[0].skip && list[0].stage == 0 && !list[0].assume && !list[0].intent && list[0].mode != 0160000 {
			continue
		}
		for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
			expanded[dir] = true
		}
	}
	disk := *idx
	disk.compact = true
	disk.entries = map[string][]record{}
	groups := map[string]snapshot{}
	for p, list := range idx.entries {
		dir := ""
		for i, c := range p {
			if c == '/' && !expanded[p[:i]] {
				dir = p[:i+1]
				break
			}
		}
		if dir == "" {
			disk.entries[p] = list
			continue
		}
		if groups[dir] == nil {
			groups[dir] = snapshot{}
		}
		groups[dir][strings.TrimPrefix(p, dir)] = list[0].entry
	}
	for dir, files := range groups {
		id, e := r.writeTree(files)
		if e != nil {
			return nil, e
		}
		disk.entries[dir] = []record{{entry: entry{040000, id}, skip: true}}
	}
	return &disk, nil
}

// Git uses the cache tree to avoid expanding sparse directories during
// index validation. Entry counts refer to the collapsed on-disk index.
func (r *repo) sparseCache(idx *index) error {
	files := snapshot{}
	for name, l := range idx.entries {
		if len(l) != 1 || l[0].intent || l[0].stage != 0 {
			return nil
		}
		files[strings.TrimSuffix(name, "/")] = l[0].entry
	}
	root, err := r.writeTree(files)
	if err != nil {
		return err
	}
	var data []byte
	var visit func(string, string, snapshot) error
	visit = func(name, id string, entries snapshot) error {
		dirs := map[string]snapshot{}
		for p, e := range entries {
			d, s, ok := strings.Cut(p, "/")
			if ok {
				if dirs[d] == nil {
					dirs[d] = snapshot{}
				}
				dirs[d][s] = e
			} else if e.mode == 040000 {
				dirs[d] = snapshot{p: e}
			}
		}
		data = fmt.Appendf(data, "%s\x00%d %d\n", name, len(entries), len(dirs))
		raw, _ := hex.DecodeString(id)
		data = append(data, raw...)
		if len(dirs) == 0 {
			return nil
		}
		o, e := r.read(id)
		if e != nil {
			return e
		}
		tree, e := r.decodeTree(o.data)
		if e != nil {
			return e
		}
		for _, d := range keys(dirs) {
			if leaf, ok := entries[d]; ok {
				data = fmt.Appendf(data, "%s\x001 0\n", d)
				raw, _ := hex.DecodeString(leaf.id)
				data = append(data, raw...)
				continue
			}
			if err := visit(d, tree[d].id, dirs[d]); err != nil {
				return err
			}
		}
		return nil
	}
	if err = visit("", root, files); err != nil {
		return err
	}
	idx.extra = append(append([]byte(nil), idx.extra...), "TREE"...)
	idx.extra = be.AppendUint32(idx.extra, uint32(len(data)))
	idx.extra = append(idx.extra, data...)
	return nil
}
