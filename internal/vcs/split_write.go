package vcs

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
)

// The base is immutable and must be durable before an index can name it.
// A failed transaction may leave an unreferenced base, never a broken link.
func (r *repo) encodeSplit(idx *index) ([]byte, error) {
	if idx.sparse || idx.compact {
		return nil, errors.New("split and sparse indexes are incompatible")
	}
	width := r.hashSize()
	shared := idx.shared
	local := *idx
	local.entries = map[string][]record{}
	var deleted, replaced bitset
	var n int
	if shared == nil || isZero(hex.EncodeToString(shared)) {
		base := *idx
		base.undo = nil
		base.extra = nil
		raw, err := base.encode()
		if err != nil {
			return nil, err
		}
		shared = raw[len(raw)-width:]
		p := r.file("sharedindex." + hex.EncodeToString(shared))
		if old, e := os.ReadFile(p); errors.Is(e, os.ErrNotExist) {
			if e = atomicFile(p, raw); e != nil {
				return nil, e
			}
		} else if e != nil || !bytes.Equal(raw, old) {
			return nil, errors.New("shared index mismatch")
		}
	} else {
		raw, e := os.ReadFile(r.file("sharedindex." + hex.EncodeToString(shared)))
		if e != nil {
			return nil, e
		}
		parts, e := parseIndexSize(raw, false, false, width)
		if e != nil || parts.link != nil || parts.sparse || !bytes.Equal(raw[len(raw)-width:], shared) {
			return nil, errors.New("invalid shared index")
		}
		n = len(parts.records)
		deleted = newBits(n)
		replaced = newBits(n)
		type position struct {
			name  string
			stage int
		}
		known := map[position]bool{}
		for i, base := range parts.records {
			found := false
			for _, v := range idx.entries[base.name] {
				if v.stage != base.stage {
					continue
				}
				found = true
				known[position{base.name, v.stage}] = true
				if v != base.record {
					replaced.add(i)
					local.entries[""] = append(local.entries[""], v)
					local.replacements = true
				}
				break
			}
			if !found {
				deleted.add(i)
			}
		}
		for p, records := range idx.entries {
			for _, v := range records {
				if !known[position{p, v.stage}] {
					local.entries[p] = append(local.entries[p], v)
				}
			}
		}
	}
	link := deleted.encode(bytes.Clone(shared), n)
	link = replaced.encode(link, n)
	ext := be.AppendUint32([]byte("link"), uint32(len(link)))
	local.extra = append(append(ext, link...), idx.extra...)
	return local.encode()
}
