package vcs

import (
	"encoding/binary"
	"math/bits"
	"strings"
	"unicode/utf8"
)

// MurmurHash3 x86_32, as used by the Git changed-path chunks.
func bloomHash(p string, h uint32) uint32 {
	const c1 = 0xcc9e2d51
	const c2 = 0x1b873593
	hlen := uint32(len(p))
	for len(p) >= 4 {
		k := binary.LittleEndian.Uint32([]byte(p[:4]))
		p = p[4:]
		h ^= bits.RotateLeft32(k*c1, 15) * c2
		h = bits.RotateLeft32(h, 13)*5 + 0xe6546b64
	}
	var tail uint32
	for i := 0; i < len(p); i++ {
		tail |= uint32(p[i]) << (8 * i)
	}
	h ^= bits.RotateLeft32(tail*c1, 15) * c2
	h ^= hlen
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	return h ^ (h >> 16)
}
func pathBits(filter []byte, p string, k uint32, add bool) bool {
	a, b := bloomHash(p, 0x293ae76f), bloomHash(p, 0x7e646e2c)
	for i := uint32(0); i < k; i++ {
		bit := (a + i*b) % uint32(len(filter)*8)
		mask := byte(1 << (bit % 8))
		if add {
			filter[bit/8] |= mask
		} else if filter[bit/8]&mask == 0 {
			return false
		}
	}
	return true
}
func (r *repo) bloomExcludes(id, p string) bool {
	if p == "" || strings.ContainsAny(p, "*?[") || r.paths().fold || r.paths().compose || len(r.replacements) > 0 || len(r.shallow) > 0 {
		return false
	}
	if !r.graphChecked {
		r.graphChecked = true
		if r.boolean("core", "commitgraph", true) {
			r.graph, _ = r.readGraph()
		}
	}
	g := r.graph
	i := g.position(id)
	if i < 0 {
		return false
	}
	for i < g.base {
		g = g.previous
	}
	i -= g.base
	if g.filters == nil {
		return false
	}
	version, k := be.Uint32(g.filters), be.Uint32(g.filters[4:])
	if k == 0 || k > 32 || version != 1 && version != 2 || version == 1 && utf8.RuneCountInString(p) != len(p) {
		return false
	}
	start := 0
	if i > 0 {
		start = int(be.Uint32(g.bloomIndex[4*i-4:]))
	}
	stop := int(be.Uint32(g.bloomIndex[4*i:]))
	if start == stop || stop-start > 1<<20 {
		return false
	}
	return !pathBits(g.filters[12+start:12+stop], p, k, false)
}

// Walk only changed subtrees. Include every directory prefix as well
// as leaves. Large changes use Git's conservative all-ones sentinel.
func (r *repo) bloomPaths(a, b, prefix string, paths map[string]bool, depth int) error {
	if a == b || len(paths) > 512 {
		return nil
	}
	if depth > 256 {
		return badChunks
	}
	read := func(id string) (snapshot, error) {
		if id == "" {
			return nil, nil
		}
		obj, e := r.read(id)
		if e != nil {
			return nil, e
		}
		if obj.kind != "tree" {
			return nil, badChunks
		}
		return r.decodeTree(obj.data)
	}
	left, e := read(a)
	if e != nil {
		return e
	}
	right, e := read(b)
	if e != nil {
		return e
	}
	visit := func(n string, x, y entry) error {
		if x == y || len(paths) > 512 {
			return nil
		}
		p := prefix + n
		paths[p] = true
		if x.mode != 040000 {
			x.id = ""
		}
		if y.mode != 040000 {
			y.id = ""
		}
		return r.bloomPaths(x.id, y.id, p+"/", paths, depth+1)
	}
	for n, x := range left {
		if e = visit(n, x, right[n]); e != nil {
			return e
		}
	}
	for n, y := range right {
		if _, ok := left[n]; !ok {
			if e = visit(n, entry{}, y); e != nil {
				return e
			}
		}
	}
	return nil
}
func (r *repo) bloomChunks(ids []string, rows map[string]graphRow) ([]byte, []byte, error) {
	version := uint32(1)
	if r.setting("commitgraph", "changedpathsversion") == "2" {
		version = 2
	}
	b := be.AppendUint32(nil, version)
	b = be.AppendUint32(b, 7)
	b = be.AppendUint32(b, 10)
	var index []byte
	for _, id := range ids {
		v := rows[id]
		parent := ""
		if len(v.parents) > 0 {
			parent = rows[v.parents[0]].tree
			if parent == "" {
				c, e := r.getCommit(v.parents[0])
				if e != nil {
					return nil, nil, e
				}
				parent = c.tree
			}
		}
		paths := map[string]bool{}
		if e := r.bloomPaths(parent, v.tree, "", paths, 0); e != nil {
			return nil, nil, e
		}
		f := make([]byte, max(1, (len(paths)*10+7)/8))
		if len(paths) > 512 {
			f = []byte{255}
		} else {
			for p := range paths {
				if version == 1 && utf8.RuneCountInString(p) != len(p) {
					f = []byte{255}
					break
				}
				pathBits(f, p, 7, true)
			}
		}
		b = append(b, f...)
		index = be.AppendUint32(index, uint32(len(b)-12))
	}
	return index, b, nil
}
