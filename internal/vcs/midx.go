package vcs

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const midxPath = "objects/pack/multi-pack-index"

type multiIndex struct {
	oidTable
	packs                           []*packIndex
	offsets, large, reverse, digest []byte
}

func (m *multiIndex) loc(i int) (*packIndex, int64) {
	b := m.offsets[i*8:]
	pid, off := be.Uint32(b), be.Uint32(b[4:])
	if uint64(pid) >= uint64(len(m.packs)) {
		return nil, 0
	}
	if len(m.large) != 0 && off >= 1<<31 {
		at := uint64(off&0x7fffffff) * 8
		if at+8 > uint64(len(m.large)) {
			return nil, 0
		}
		return m.packs[pid], int64(be.Uint64(m.large[at:]))
	}
	return m.packs[pid], int64(off)
}
func packName(p *packIndex) string {
	return strings.TrimSuffix(filepath.Base(p.path), ".pack") + ".idx"
}
func (r *repo) readMulti() (*multiIndex, error) {
	b, e := os.ReadFile(r.file(midxPath))
	if e != nil {
		return nil, e
	}
	c, e := r.parseChunks(b, "MIDX")
	if e != nil {
		return nil, e
	}
	t, e := r.oidTable(c)
	if e != nil {
		return nil, e
	}
	m := &multiIndex{oidTable: t, offsets: c["OOFF"], large: c["LOFF"], reverse: c["RIDX"], digest: b[len(b)-t.width:]}
	if len(m.offsets) != 8*t.count() || len(m.large)%8 != 0 || m.reverse != nil && len(m.reverse) != 4*t.count() {
		return nil, badChunks
	}
	packs := map[string]*packIndex{}
	for _, p := range r.packs {
		packs[packName(p)] = p
	}
	names := c["PNAM"]
	prev := ""
	for range be.Uint32(b[8:]) {
		name, tail, ok := bytes.Cut(names, []byte{0})
		s := string(name)
		p := packs[s]
		if !ok || p == nil || b[4] == 1 && s <= prev {
			return nil, badChunks
		}
		m.packs = append(m.packs, p)
		names = tail
		prev = s
		delete(packs, s)
	}
	if len(names) > 3 || len(bytes.Trim(names, "\x00")) != 0 {
		return nil, badChunks
	}
	return m, nil
}
func (r *repo) verifyMulti() error {
	if err := r.loadPacks(); err != nil {
		return err
	}
	m, err := r.readMulti()
	if err != nil {
		return err
	}
	seen := make([]bool, m.count())
	for i := 0; i < m.count(); i++ {
		p, off := m.loc(i)
		if p == nil || off <= 0 || p.find(m.key(i)) != off {
			return badChunks
		}
		if m.reverse != nil {
			v := be.Uint32(m.reverse[4*i:])
			if uint64(v) >= uint64(len(seen)) || seen[v] {
				return badChunks
			}
			seen[v] = true
		}
	}
	for _, p := range m.packs {
		for i := 0; i < p.n; i++ {
			if m.search(p.oid(i)) < 0 {
				return badChunks
			}
		}
	}
	return nil
}

type packLocation struct {
	num    int
	offset int64
}

func (r *repo) writeMulti() error { return r.writeMultiPreferred("") }
func (r *repo) writeMultiPreferred(preferred string) error {
	if exists(r.file(midxPath + ".d")) {
		return errors.New("split multi-pack index present")
	}
	if e := r.loadPacks(); e != nil {
		return e
	}
	locs := map[string]packLocation{}
	var names []byte
	for k, p := range r.packs {
		names = append(append(names, packName(p)...), 0)
		for j := 0; j < p.n; j++ {
			id := hex.EncodeToString(p.oid(j))
			if _, ok := locs[id]; !ok || packName(p) == preferred {
				locs[id] = packLocation{k, p.offset(j)}
			}
		}
	}
	for len(names)%4 != 0 {
		names = append(names, 0)
	}
	ids := keys(locs)
	order := make([]int, len(ids))
	var offsets, large, rev []byte
	for j, id := range ids {
		order[j] = j
		loc := locs[id]
		off := uint32(loc.offset)
		if loc.offset >= 1<<31 {
			off = 1<<31 | uint32(len(large)/8)
			large = be.AppendUint64(large, uint64(loc.offset))
		}
		offsets = be.AppendUint32(be.AppendUint32(offsets, uint32(loc.num)), off)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := locs[ids[order[i]]], locs[ids[order[j]]]
		if a.num != b.num {
			return a.num < b.num
		}
		return a.offset < b.offset
	})
	for _, i := range order {
		rev = be.AppendUint32(rev, uint32(i))
	}
	list := append([]chunk{{"PNAM", names}}, lookupChunks(ids)...)
	list = append(list, chunk{"OOFF", offsets})
	if len(large) > 0 {
		list = append(list, chunk{"LOFF", large})
	}
	list = append(list, chunk{"RIDX", rev})
	if err := publishIndex(r.file(midxPath), r.chunkFile("MIDX", len(r.packs), list)); err != nil {
		return err
	}
	var err error
	r.multi, err = r.readMulti()
	return err
}

// Remove only packs whose every object has an independently verified copy.
// First publish the surviving indexes. Interrupted cleanup leaves duplicates.
func (r *repo) expirePacks() error {
	if e := r.maintenanceSafe(); e != nil {
		return e
	}
	if e := r.verifyMulti(); e != nil {
		return e
	}
	m, e := r.readMulti()
	if e != nil {
		return e
	}
	used := map[*packIndex]bool{}
	for i := 0; i < m.count(); i++ {
		p, _ := m.loc(i)
		used[p] = true
	}
	var keep []*packIndex
	var remove []retiredPack
	for _, p := range r.packs {
		base := strings.TrimSuffix(p.path, ".pack")
		if used[p] || packProtected(base) || exists(base+".mtimes") {
			keep = append(keep, p)
			continue
		}
		covered := true
		for j := 0; j < p.n; j++ {
			if m.search(p.oid(j)) < 0 {
				covered = false
				break
			}
		}
		if !covered {
			keep = append(keep, p)
			continue
		}
		st, e := os.Lstat(p.path)
		if e != nil {
			return e
		}
		ix, e := os.Lstat(base + ".idx")
		if e != nil {
			return e
		}
		remove = append(remove, retiredPack{base, st, ix, nil})
	}
	if len(remove) == 0 {
		return nil
	}
	for _, p := range keep {
		if e := p.verify(); e != nil {
			return e
		}
	}
	r.packs = keep
	r.multi = nil
	defer r.clearPacks()
	if e = r.writeMulti(); e != nil {
		return e
	}
	if e = r.verifyMulti(); e != nil {
		return e
	}
	for _, p := range remove {
		if e = p.retire(); e != nil {
			return e
		}
	}
	return nil
}
func (r *repo) storageIndex(cmd, sub string, opt options, w io.Writer) error {
	if opt.has("--batch-size") && sub != "repack" || opt.has("--bitmap") && sub != "write" {
		return errors.New("invalid index options")
	}
	if sub != "verify" {
		guard, err := r.guard()
		if err != nil {
			return err
		}
		defer guard.Close()
		if err = r.finishPrevious(); err != nil {
			return err
		}
	}
	switch cmd + " " + sub {
	case "commit-graph write":
		return r.writeGraph(opt)
	case "commit-graph verify":
		return r.verifyGraph()
	case "bitmap write":
		return r.writeBitmap(false)
	case "bitmap verify":
		return r.verifyBitmaps(true)
	case "multi-pack-index write":
		if e := r.writeMulti(); e != nil {
			return e
		}
		if opt.has("--bitmap") {
			return r.writeBitmap(true)
		}
		return nil
	case "multi-pack-index verify":
		return r.verifyMulti()
	case "multi-pack-index repack":
		n, e := batchSize(opt["--batch-size"])
		if e != nil {
			return e
		}
		return r.repackBatch(n, w)
	case "multi-pack-index expire":
		return r.expirePacks()
	}
	return fmt.Errorf("invalid %s operation %q", cmd, sub)
}
