package vcs

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"slices"
	"sort"
	"strings"
)

// Bits are in pack offset order. Entry headers, by contrast, use sorted
// object-name positions. For a MIDX the RIDX chunk supplies this mapping.
type bitmapOrder struct {
	oidTable
	order, bit []int
	path       string
	digest     []byte
}

func (r *repo) bitmapOrder(multi, write bool) (*bitmapOrder, error) {
	if e := r.loadPacks(); e != nil {
		return nil, e
	}
	var t bitmapOrder
	if multi {
		m, e := r.readMulti()
		if e != nil {
			return nil, e
		}
		if m.reverse == nil {
			return nil, errors.New("multi-pack bitmap requires a reverse index")
		}
		t.oidTable = m.oidTable
		t.digest = m.digest
		t.path = r.file(midxPath + "-" + hex.EncodeToString(t.digest) + ".bitmap")
		for i := 0; i < t.count(); i++ {
			t.order = append(t.order, int(be.Uint32(m.reverse[4*i:])))
		}
	} else {
		var p *packIndex
		for _, q := range r.packs {
			base := strings.TrimSuffix(q.path, ".pack")
			if write && exists(base+".mtimes") || !write && !exists(base+".bitmap") {
				continue
			}
			if p != nil {
				return nil, errors.New("multiple packs: use multi-pack-index write --bitmap")
			}
			p = q
		}
		if p == nil {
			return nil, os.ErrNotExist
		}
		t.path = strings.TrimSuffix(p.path, ".pack") + ".bitmap"
		t.oidTable = oidTable{p.data[8:idxNames], p.data[idxNames : idxNames+p.width*p.n], p.width}
		t.digest = p.data[len(p.data)-2*p.width : len(p.data)-p.width]
		t.order = make([]int, p.n)
		for i := range t.order {
			t.order[i] = i
		}
		sort.Slice(t.order, func(i, j int) bool { return p.offset(t.order[i]) < p.offset(t.order[j]) })
	}
	t.bit = make([]int, t.count())
	for i, v := range t.order {
		if v < 0 || v >= len(t.bit) {
			return nil, badChunks
		}
		t.bit[v] = i
	}
	for i, v := range t.order {
		if t.bit[v] != i {
			return nil, badChunks
		}
	}
	return &t, nil
}

type bitset []uint64

func newBits(n int) bitset      { return make(bitset, (n+63)/64) }
func (b bitset) add(i int)      { b[i/64] |= 1 << (i % 64) }
func (b bitset) has(i int) bool { return b[i/64]&(1<<(i%64)) != 0 }
func (b bitset) count() int {
	n := 0
	for _, v := range b {
		n += bits.OnesCount64(v)
	}
	return n
}
func (b bitset) encode(out []byte, n int) []byte {
	out = be.AppendUint32(out, uint32(n))
	at := len(out)
	out = be.AppendUint32(out, 0)
	last := 0
	for i := 0; i < len(b) || i == 0; {
		last = (len(out) - at - 4) / 8
		var flag, fill uint64
		if i < len(b) && (b[i] == 0 || b[i] == ^uint64(0)) {
			v := b[i]
			flag = v & 1
			for i < len(b) && b[i] == v {
				i++
				fill++
			}
		}
		start := i
		for i < len(b) && b[i] != 0 && b[i] != ^uint64(0) {
			i++
		}
		out = be.AppendUint64(out, flag|fill<<1|uint64(i-start)<<33)
		for _, v := range b[start:i] {
			out = be.AppendUint64(out, v)
		}
		if i == len(b) {
			break
		}
	}
	be.PutUint32(out[at:], uint32((len(out)-at-4)/8))
	return be.AppendUint32(out, uint32(last))
}

var badBitmap = errors.New("invalid reachability bitmap")

func readBits(src *[]byte, n int) (bitset, error) {
	b := *src
	if len(b) < 12 {
		return nil, badBitmap
	}
	size, words := uint64(be.Uint32(b)), uint64(be.Uint32(b[4:]))
	if words == 0 || words > uint64((len(b)-12)/8) || size > uint64((n+63)/64)*64 {
		return nil, badBitmap
	}
	out := newBits(n)
	p, at, last := uint64(0), uint64(0), uint64(0)
	for p < words {
		last = p
		v := be.Uint64(b[8+p*8:])
		p++
		fill, lits := (v>>1)&0xffffffff, v>>33
		if at+fill+lits > (size+63)/64 || p+lits > words {
			return nil, badBitmap
		}
		if v&1 != 0 {
			for j := at; j < at+fill; j++ {
				out[j] = ^uint64(0)
			}
		}
		at += fill
		for ; lits > 0; lits-- {
			out[at] = be.Uint64(b[8+p*8:])
			at++
			p++
		}
	}
	if at != (size+63)/64 || last != uint64(be.Uint32(b[8+words*8:])) {
		return nil, badBitmap
	}
	if size%64 != 0 && out[at-1]>>(size%64) != 0 || n%64 != 0 && out[len(out)-1]>>(n%64) != 0 {
		return nil, badBitmap
	}
	*src = b[12+words*8:]
	return out, nil
}

type bitmapDAG struct {
	types [4]bitset
	links [][]int
}

func (r *repo) bitmapDAG(t *bitmapOrder) (*bitmapDAG, error) {
	g := &bitmapDAG{links: make([][]int, t.count())}
	for i := range g.types {
		g.types[i] = newBits(t.count())
	}
	for i, j := range t.order {
		o, e := r.readLocal(t.id(j))
		if e != nil {
			return nil, e
		}
		kind := slices.Index(kinds, o.kind)
		if kind <= 0 {
			return nil, errPack
		}
		g.types[kind-1].add(i)
		var children []string
		switch o.kind {
		case "commit":
			c, e := decodeCommit(o)
			if e != nil {
				return nil, e
			}
			children = append(c.parents, c.tree)
		case "tree":
			files, e := r.decodeTree(o.data)
			if e != nil {
				return nil, e
			}
			for _, v := range files {
				if v.mode != 0160000 {
					children = append(children, v.id)
				}
			}
		case "tag":
			children = []string{field(o.data, "object")}
		}
		for _, id := range children {
			key, _ := hex.DecodeString(id)
			k := t.search(key)
			if k < 0 {
				return nil, fmt.Errorf("bitmap requires complete closure, missing %s", id)
			}
			g.links[i] = append(g.links[i], t.bit[k])
		}
	}
	return g, nil
}
func (g *bitmapDAG) reach(tip int) bitset {
	seen := newBits(len(g.links))
	todo := []int{tip}
	for len(todo) > 0 {
		j := len(todo) - 1
		i := todo[j]
		todo = todo[:j]
		if !seen.has(i) {
			seen.add(i)
			todo = append(todo, g.links[i]...)
		}
	}
	return seen
}
func (r *repo) writeBitmap(multi bool) error {
	if len(r.shallow) > 0 || r.promisor != "" {
		return errors.New("bitmaps require a complete repository")
	}
	t, e := r.bitmapOrder(multi, true)
	if e != nil {
		return e
	}
	g, e := r.bitmapDAG(t)
	if e != nil {
		return e
	}
	tips, _, _, e := r.revSet(nil, options{"--all": ""})
	if e != nil {
		return e
	}
	selected := map[string]int{}
	for _, id := range tips {
		raw, _ := hex.DecodeString(id)
		i := t.search(raw)
		if i < 0 {
			return errors.New("repack all tips before writing a bitmap")
		}
		selected[id] = i
		if len(selected) >= 64 {
			break
		}
	}
	out := be.AppendUint32([]byte("BITM\x00\x01\x00\x01"), uint32(len(selected)))
	out = append(out, t.digest...)
	for _, v := range g.types {
		out = v.encode(out, t.count())
	}
	for _, id := range keys(selected) {
		i := selected[id]
		out = append(be.AppendUint32(out, uint32(i)), 0, 0)
		out = g.reach(t.bit[i]).encode(out, t.count())
	}
	return publishIndex(t.path, append(out, checksum(t.width, out)...))
}

// Keep only the bounded Git XOR window. A normal query never inflates blobs.
func (r *repo) scanBitmap(t *bitmapOrder, want string, verify bool) (bitset, bitset, error) {
	data, e := os.ReadFile(t.path)
	if e != nil {
		return nil, nil, e
	}
	end := len(data) - t.width
	if end < 12+t.width || string(data[:6]) != "BITM\x00\x01" || !bytes.Equal(data[12:12+t.width], t.digest) || !bytes.Equal(data[end:], checksum(t.width, data[:end])) {
		return nil, nil, badBitmap
	}
	flags, n := be.Uint16(data[6:]), int(be.Uint32(data[8:]))
	if flags&1 == 0 || flags&^0x15 != 0 || n < 0 || n > t.count() {
		return nil, nil, badBitmap
	}
	if flags&4 != 0 {
		end -= 4 * t.count()
	}
	if flags&16 != 0 {
		end -= 16 * n
	}
	if end < 12+t.width {
		return nil, nil, badBitmap
	}
	src := data[12+t.width : end]
	var g *bitmapDAG
	if verify {
		g, e = r.bitmapDAG(t)
		if e != nil {
			return nil, nil, e
		}
	}
	var commits, found bitset
	mask := newBits(t.count())
	for i := 0; i < 4; i++ {
		v, e := readBits(&src, t.count())
		if e != nil || verify && !slices.Equal(v, g.types[i]) {
			return nil, nil, badBitmap
		}
		for j, x := range v {
			if mask[j]&x != 0 {
				return nil, nil, badBitmap
			}
			mask[j] |= x
		}
		if i == 0 {
			commits = v
		}
	}
	if mask.count() != t.count() {
		return nil, nil, badBitmap
	}
	var ring [160]bitset
	seen := newBits(t.count())
	for j := 0; j < n; j++ {
		if len(src) < 6 {
			return nil, nil, badBitmap
		}
		i, x := int(be.Uint32(src)), int(src[4])
		src = src[6:]
		if i < 0 || i >= t.count() || seen.has(i) || !commits.has(t.bit[i]) || x > min(j, len(ring)) {
			return nil, nil, badBitmap
		}
		seen.add(i)
		v, e := readBits(&src, t.count())
		if e != nil {
			return nil, nil, e
		}
		if x != 0 {
			for k, word := range ring[(j-x)%len(ring)] {
				v[k] ^= word
			}
		}
		ring[j%len(ring)] = v
		if !v.has(t.bit[i]) || verify && !slices.Equal(v, g.reach(t.bit[i])) {
			return nil, nil, badBitmap
		}
		if want != "" && want == t.id(i) {
			found = v
			if !verify {
				return commits, v, nil
			}
		}
	}
	if len(src) != 0 {
		return nil, nil, badBitmap
	}
	return commits, found, nil
}
func (r *repo) verifyBitmaps(required bool) error {
	any := false
	for _, multi := range []bool{true, false} {
		if multi && !exists(r.file(midxPath)) {
			continue
		}
		t, e := r.bitmapOrder(multi, false)
		if e != nil {
			if errors.Is(e, os.ErrNotExist) || multi {
				continue
			}
			return e
		}
		if !exists(t.path) {
			continue
		}
		if _, _, e = r.scanBitmap(t, "", true); e != nil {
			return e
		}
		any = true
	}
	if required && !any {
		return errors.New("no bitmap found")
	}
	return nil
}
func (r *repo) bitmapHistory(args []string, o options, w io.Writer) (bool, error) {
	test := o.has("--test-bitmap")
	if len(args) != 1 || strings.HasPrefix(args[0], "^") || strings.Contains(args[0], "..") {
		if test {
			return true, badBitmap
		}
		return false, nil
	}
	for k := range o {
		switch k {
		case "--use-bitmap-index", "--test-bitmap", "--count", "--objects":
		default:
			return false, nil
		}
	}
	if !test && !o.has("--count") && !o.has("--objects") {
		return false, nil
	}
	id, e := r.commitID(args[0])
	if e != nil {
		return true, e
	}
	if (test || o.has("--use-bitmap-index")) && len(r.shallow) == 0 {
		for _, multi := range []bool{true, false} {
			t, e := r.bitmapOrder(multi, false)
			if e != nil || !exists(t.path) {
				continue
			}
			commits, v, e := r.scanBitmap(t, id, test)
			if e != nil && test {
				return true, e
			}
			if e != nil || v == nil {
				continue
			}
			if test {
				fmt.Fprintln(w, "Verified bitmap for", id)
				return true, nil
			}
			if !o.has("--objects") {
				for i := range v {
					v[i] &= commits[i]
				}
			}
			if o.has("--count") {
				fmt.Fprintln(w, v.count())
			} else {
				for k, j := range t.order {
					if v.has(k) {
						fmt.Fprintln(w, t.id(j))
					}
				}
			}
			return true, nil
		}
	}
	if test {
		return true, errors.New("no bitmap for commit")
	}
	if o.has("--count") && o.has("--objects") {
		ids, e := r.walkObjects([]string{id}, nil, nil, false)
		if e == nil {
			fmt.Fprintln(w, len(ids))
		}
		return true, e
	}
	return false, nil
}
