package vcs

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"strings"
)

const graphDir = "objects/info/commit-graphs/"
const graphChain = graphDir + "commit-graph-chain"

// Parent positions are global in a chain. Each layer has its own sorted
// OID table, so its binary search and Bloom offsets remain layer-local.
func (g *commitGraph) count() int { return g.base + g.oidTable.count() }
func (g *commitGraph) id(i int) string {
	for i < g.base {
		g = g.previous
	}
	return g.oidTable.id(i - g.base)
}
func (g *commitGraph) search(raw []byte) int {
	for ; g != nil; g = g.previous {
		if i := g.oidTable.search(raw); i >= 0 {
			return i + g.base
		}
	}
	return -1
}
func (g *commitGraph) position(id string) int { raw, _ := hex.DecodeString(id); return g.search(raw) }
func (r *repo) readGraph() (*commitGraph, error) {
	if b, e := os.ReadFile(r.file(graphPath)); e == nil {
		return r.readLayer(b, nil, "")
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	b, e := os.ReadFile(r.file(graphChain))
	if e != nil {
		return nil, e
	}
	ids := strings.Fields(string(b))
	if len(ids) == 0 || len(ids) > 256 {
		return nil, badChunks
	}
	var g *commitGraph
	seen := map[string]bool{}
	for _, id := range ids {
		if !r.validID(id) || seen[id] {
			return nil, badChunks
		}
		seen[id] = true
		raw, e := os.ReadFile(r.file(graphDir + "graph-" + id + ".graph"))
		if e != nil {
			return nil, e
		}
		g, e = r.readLayer(raw, g, id)
		if e != nil {
			return nil, e
		}
	}
	return g, nil
}
func (r *repo) readLayer(b []byte, previous *commitGraph, id string) (*commitGraph, error) {
	c, e := r.parseChunks(b, "CGPH")
	if e != nil {
		return nil, e
	}
	t, e := r.oidTable(c)
	if e != nil {
		return nil, e
	}
	g := &commitGraph{oidTable: t, previous: previous, data: c["CDAT"], edges: c["EDGE"], dates: c["GDA2"], overflow: c["GDO2"], bloomIndex: c["BIDX"], filters: c["BDAT"]}
	if previous != nil {
		g.base = previous.count()
		g.hashes = append(g.hashes, previous.hashes...)
	}
	if int(b[7]) != len(g.hashes) || hex.EncodeToString(c["BASE"]) != strings.Join(g.hashes, "") {
		return nil, badChunks
	}
	if id != "" {
		if id != hex.EncodeToString(b[len(b)-t.width:]) {
			return nil, badChunks
		}
		g.hashes = append(g.hashes, id)
	}
	if g.count() >= noParent || len(g.overflow)%8 != 0 || len(g.data) != t.count()*(t.width+16) || len(g.edges)%4 != 0 || g.dates != nil && len(g.dates) != 4*t.count() {
		return nil, badChunks
	}
	if g.filters != nil || g.bloomIndex != nil {
		if len(g.filters) < 12 || len(g.bloomIndex) != 4*t.count() {
			return nil, badChunks
		}
		last := 0
		for i := 0; i < t.count(); i++ {
			end := int(be.Uint32(g.bloomIndex[4*i:]))
			if end < last || end > len(g.filters)-12 {
				return nil, badChunks
			}
			last = end
		}
	}
	return g, nil
}
func (r *repo) publishGraphLayer(base *commitGraph, chunks []chunk) error {
	var hashes []string
	if base != nil {
		hashes = base.hashes
		v, e := hex.DecodeString(strings.Join(hashes, ""))
		if e != nil {
			return e
		}
		chunks = append(chunks, chunk{"BASE", v})
	}
	b := r.chunkFile("CGPH", 0, chunks)
	b[7] = byte(len(hashes))
	end := len(b) - r.hashSize()
	copy(b[end:], checksum(r.hashSize(), b[:end]))
	id := hex.EncodeToString(b[end:])
	p := r.file(graphDir + "graph-" + id + ".graph")
	if old, e := os.ReadFile(p); errors.Is(e, os.ErrNotExist) {
		if e = publishIndex(p, b); e != nil {
			return e
		}
	} else if e != nil || !bytes.Equal(old, b) {
		return badChunks
	}
	next := []byte(strings.Join(append(hashes, id), "\n") + "\n")
	if e := publishIndex(r.file(graphChain), next); e != nil {
		return e
	}
	// A single-file graph takes precedence until the chain is durable.
	if exists(r.file(graphPath)) {
		return os.Remove(r.file(graphPath))
	}
	return nil
}
