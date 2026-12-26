package vcs

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

const graphPath = "objects/info/commit-graph"
const noParent = 0x70000000
const moreEdges = 0x80000000

type commitGraph struct {
	oidTable
	data, edges, dates, overflow []byte
}
type graphRow struct {
	tree                    string
	parents                 []string
	stamp, level, corrected uint64
}

func (g *commitGraph) row(i int) (graphRow, error) {
	var v graphRow
	p := g.data[i*(g.width+16):]
	v.tree = hex.EncodeToString(p[:g.width])
	p = p[g.width:]
	v.level = be.Uint64(p[8:]) >> 34
	v.stamp = be.Uint64(p[8:]) & ((1 << 34) - 1)
	if g.dates != nil {
		offset := uint64(be.Uint32(g.dates[4*i:]))
		if offset >= moreEdges {
			pos := (offset - moreEdges) * 8
			if pos+8 > uint64(len(g.overflow)) {
				return v, badChunks
			}
			offset = be.Uint64(g.overflow[pos:])
		}
		if offset >= 1<<63 {
			return v, badChunks
		}
		v.corrected = v.stamp + offset
	}
	add := func(a uint32) bool {
		if uint64(a) >= uint64(g.count()) {
			return false
		}
		v.parents = append(v.parents, g.id(int(a)))
		return true
	}
	a, b := be.Uint32(p), be.Uint32(p[4:])
	if a == noParent {
		if b != noParent {
			return v, badChunks
		}
		return v, nil
	}
	if !add(a) {
		return v, badChunks
	}
	if b&moreEdges == 0 {
		if b != noParent && !add(b) {
			return v, badChunks
		}
		return v, nil
	}
	for j := uint64(b&^moreEdges) * 4; j+4 <= uint64(len(g.edges)); j += 4 {
		val := be.Uint32(g.edges[j:])
		if !add(val &^ moreEdges) {
			return v, badChunks
		}
		if val&moreEdges != 0 {
			return v, nil
		}
	}
	return v, badChunks
}
func (r *repo) readGraph() (*commitGraph, error) {
	b, e := os.ReadFile(r.file(graphPath))
	if e != nil {
		return nil, e
	}
	c, e := r.parseChunks(b, "CGPH")
	if e != nil {
		return nil, e
	}
	t, e := r.oidTable(c)
	if e != nil {
		return nil, e
	}
	g := &commitGraph{t, c["CDAT"], c["EDGE"], c["GDA2"], c["GDO2"]}
	if len(g.overflow)%8 != 0 || len(g.data) != g.count()*(g.width+16) || len(g.edges)%4 != 0 || c["GDA2"] != nil && len(c["GDA2"]) != 4*g.count() {
		return nil, badChunks
	}
	return g, nil
}
func (r *repo) parentsOf(id string) ([]string, error) {
	if !r.graphChecked {
		r.graphChecked = true
		if len(r.shallow) == 0 && r.boolean("core", "commitgraph", true) {
			r.graph, _ = r.readGraph()
		}
	}
	if g := r.graph; g != nil {
		key, _ := hex.DecodeString(id)
		if i := g.search(key); i >= 0 {
			if row, e := g.row(i); e == nil {
				return row.parents, nil
			}
		}
	}
	c, e := r.getCommit(id)
	return c.parents, e
}
func (r *repo) verifyGraph() error {
	g, e := r.readGraph()
	if e != nil {
		return e
	}
	for i := 0; i < g.count(); i++ {
		id := g.id(i)
		v, e := g.row(i)
		if e != nil {
			return e
		}
		c, e := r.getCommit(id)
		if e != nil {
			return e
		}
		level := uint64(1)
		corrected := v.stamp
		for _, p := range v.parents {
			key, _ := hex.DecodeString(p)
			j := g.search(key)
			if j < 0 {
				return badChunks
			}
			pv, e := g.row(j)
			if e != nil {
				return e
			}
			level = max(level, pv.level+1)
			corrected = max(corrected, pv.corrected+1)
		}
		if g.dates != nil && v.corrected != corrected || c.tree != v.tree || !slices.Equal(c.parents, v.parents) || v.stamp != uint64(parseIdentity(c.committer).date.Unix()) || v.level != min(level, 0x3fffffff) {
			return fmt.Errorf("commit graph disagrees with %s", id)
		}
	}
	return nil
}
func (r *repo) writeGraph(opt options) error {
	if len(r.shallow) > 0 || exists(r.file("objects/info/commit-graphs/commit-graph-chain")) {
		return errors.New("cannot replace a split graph or write a graph with shallow boundaries")
	}
	var todo []string
	if opt.has("--stdin-commits") {
		s := bufio.NewScanner(os.Stdin)
		for s.Scan() {
			id := strings.TrimSpace(s.Text())
			if !r.validID(id) {
				return errors.New("expected full commit ID")
			}
			todo = append(todo, id)
		}
		if e := s.Err(); e != nil {
			return e
		}
	} else {
		var e error
		todo, _, _, e = r.revSet(nil, options{"--all": ""})
		if e != nil {
			return e
		}
	}
	rows := map[string]graphRow{}
	if opt.has("--append") && exists(r.file(graphPath)) {
		old, e := r.readGraph()
		if e != nil {
			return e
		}
		for i := 0; i < old.count(); i++ {
			row, e := old.row(i)
			if e != nil {
				return e
			}
			if old.dates == nil {
				row.level = 0
			}
			id := old.id(i)
			if row.level != 0 {
				rows[id] = row
			}
			if row.level == 0 {
				todo = append(todo, id)
			}
		}
	}
	// Iterative postorder avoids consuming the goroutine stack on deep histories.
	for len(todo) > 0 {
		id := todo[len(todo)-1]
		v, found := rows[id]
		if !found {
			c, e := r.getCommit(id)
			if e != nil {
				return e
			}
			v = graphRow{c.tree, c.parents, uint64(parseIdentity(c.committer).date.Unix()), 0, 0}
			if v.stamp >= 1<<34 || !r.validID(v.tree) {
				return errors.New("commit cannot be represented in graph")
			}
			rows[id] = v
		}
		if v.level == 0 {
			level := uint64(1)
			corrected := v.stamp
			pending := false
			for _, p := range v.parents {
				pv, ok := rows[p]
				if !ok {
					todo = append(todo, p)
					pending = true
					break
				}
				if pv.level == 0 {
					return errors.New("commit graph cycle")
				}
				level = max(level, pv.level+1)
				corrected = max(corrected, pv.corrected+1)
			}
			if pending {
				continue
			}
			v.level = min(level, 0x3fffffff)
			v.corrected = corrected
			rows[id] = v
		}
		todo = todo[:len(todo)-1]
	}
	ids := keys(rows)
	if len(ids) >= noParent {
		return badChunks
	}
	pos := map[string]uint32{}
	for i, id := range ids {
		pos[id] = uint32(i)
	}
	list := lookupChunks(ids)
	var data, edges, dates, overflow []byte
	for _, id := range ids {
		v := rows[id]
		tree, _ := hex.DecodeString(v.tree)
		data = append(data, tree...)
		a, b := uint32(noParent), uint32(noParent)
		if len(v.parents) > 0 {
			a = pos[v.parents[0]]
		}
		if len(v.parents) == 2 {
			b = pos[v.parents[1]]
		} else if len(v.parents) > 2 {
			b = moreEdges | uint32(len(edges)/4)
			for j, p := range v.parents[1:] {
				k := pos[p]
				if j == len(v.parents)-2 {
					k |= moreEdges
				}
				edges = be.AppendUint32(edges, k)
			}
		}
		data = be.AppendUint32(be.AppendUint32(data, a), b)
		data = be.AppendUint64(data, v.level<<34|v.stamp)
		off := v.corrected - v.stamp
		if off >= moreEdges {
			overflow = be.AppendUint64(overflow, off)
			off = moreEdges + uint64(len(overflow)/8-1)
		}
		dates = be.AppendUint32(dates, uint32(off))
	}
	list = append(list, chunk{"CDAT", data}, chunk{"GDA2", dates})
	if len(overflow) > 0 {
		list = append(list, chunk{"GDO2", overflow})
	}
	if len(edges) > 0 {
		list = append(list, chunk{"EDGE", edges})
	}
	r.graph = nil
	r.graphChecked = false
	return publishIndex(r.file(graphPath), r.chunkFile("CGPH", 0, list))
}
