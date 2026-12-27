package vcs

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"maps"
	"os"
	"strings"
)

func tableString(b []byte, s string) []byte { return append(appendDistance(b, uint64(len(s))), s...) }
func tableBlock(dst []byte, kind byte, records map[string][]byte, tag map[string]byte, first bool) ([]byte, error) {
	if len(records) == 0 {
		return dst, nil
	}
	bias := 0
	if first {
		bias = len(dst)
	}
	block := make([]byte, 4)
	block[0] = kind
	var restarts []byte
	prev := ""
	for i, k := range keys(records) {
		shared := 0
		if i%16 == 0 {
			restarts = add24(restarts, len(block)+bias)
		} else {
			for shared < len(prev) && shared < len(k) && prev[shared] == k[shared] {
				shared++
			}
		}
		block = appendDistance(block, uint64(shared))
		block = appendDistance(block, uint64(len(k)-shared)<<3|uint64(tag[k]))
		block = append(block, k[shared:]...)
		block = append(block, records[k]...)
		prev = k
	}
	block = append(block, restarts...)
	block = be.AppendUint16(block, uint16(len(restarts)/3))
	if len(block)+bias >= 1<<24 || len(restarts)/3 > 65535 {
		return nil, errors.New("reftable block too large")
	}
	add24(block[:1], len(block)+bias)
	if kind != 'g' {
		return append(dst, block...), nil
	}
	var compressed bytes.Buffer
	z := zlib.NewWriter(&compressed)
	if _, e := z.Write(block[4:]); e != nil {
		return nil, e
	}
	if e := z.Close(); e != nil {
		return nil, e
	}
	return append(append(dst, block[:4]...), compressed.Bytes()...), nil
}

// Use unaligned 64 KiB target blocks. For multiple blocks, the footer
// points at a last-key index with absolute byte offsets (block zero
// includes the file header). A single large record gets its own block.
func tableSection(dst []byte, kind byte, records map[string][]byte, tags map[string]byte, first bool, footer []byte) ([]byte, error) {
	names := keys(records)
	index := map[string][]byte{}
	for len(names) > 0 {
		part := map[string][]byte{}
		size := 0
		last := ""
		for _, name := range names {
			n := len(name) + len(records[name]) + 24
			if size > 0 && size+n > 64<<10 {
				break
			}
			size += n
			last = name
			part[name] = records[name]
		}
		pos := len(dst)
		if first {
			pos = 0
		}
		index[last] = appendDistance(nil, uint64(pos))
		var e error
		dst, e = tableBlock(dst, kind, part, tags, first)
		if e != nil {
			return nil, e
		}
		names = names[len(part):]
		first = false
	}
	if len(index) > 1 {
		be.PutUint64(footer, uint64(len(dst)))
		return tableBlock(dst, 'i', index, nil, false)
	}
	return dst, nil
}
func tableEncode(width int, lo, hi uint64, refs map[string]string, logs map[string]logEntry) ([]byte, error) {
	hdr := append([]byte("REFT"), hashVersion(width), 0, 0, 0)
	hdr = be.AppendUint64(hdr, lo)
	hdr = be.AppendUint64(hdr, hi)
	if width == 32 {
		hdr = append(hdr, "s256"...)
	}
	rows := map[string][]byte{}
	tags := map[string]byte{}
	for k, v := range refs {
		if !validTableRef(k) {
			return nil, errTable
		}
		data := appendDistance(nil, hi-lo)
		if target, ok := strings.CutPrefix(v, "ref: "); ok {
			if validRef(target) != nil {
				return nil, errTable
			}
			tags[k] = 3
			data = tableString(data, target)
		} else if v != "" {
			oid, e := hex.DecodeString(v)
			if e != nil || len(oid) != width {
				return nil, errTable
			}
			tags[k] = 1
			data = append(data, oid...)
		}
		rows[k] = data
	}
	footer := append(bytes.Clone(hdr), make([]byte, 40)...)
	raw, e := tableSection(bytes.Clone(hdr), 'r', rows, tags, true, footer[len(hdr):])
	if e != nil {
		return nil, e
	}

	if len(logs) > 0 {
		if len(refs) > 0 {
			be.PutUint64(footer[len(hdr)+24:], uint64(len(raw)))
		}
		clear(rows)
		clear(tags)
		for k, v := range logs {
			if v.new == "" {
				rows[k] = nil
				continue
			}
			if len(v.old) != width*2 || len(v.new) != width*2 {
				return nil, errTable
			}
			data, e := hex.DecodeString(v.old + v.new)
			if e != nil {
				return nil, e
			}
			who := parseIdentity(v.identity)
			_, offset := who.date.Zone()
			data = tableString(data, who.name)
			data = tableString(data, who.email)
			data = appendDistance(data, uint64(v.stamp))
			data = be.AppendUint16(data, uint16(offset/60))
			rows[k] = tableString(data, v.message)
			tags[k] = 1
		}
		raw, e = tableSection(raw, 'g', rows, tags, len(refs) == 0, footer[len(hdr)+32:])
		if e != nil {
			return nil, e
		}
	}
	return be.AppendUint32(append(raw, footer...), crc32.ChecksumIEEE(footer)), nil
}

func (r *repo) watchTable(name string) (*change, error) {
	key := "table\x00" + name
	if old := r.tx.paths[key]; old != nil {
		return old, nil
	}
	raw, e := r.refBytes(name)
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	im := imageOf(raw, 0644)
	c := &change{name, false, im, im}
	r.tx.paths[key] = c
	return c, nil
}

// Translate logical ref and log changes into one immutable table and one
// manifest switch. The normal journal locks tables.list before publication.
func (r *repo) planTable(compact bool) error {
	if _, err := r.refStack(); err != nil {
		return err
	}
	if err := r.planStack(r.sharedTables, "", compact); err != nil {
		return err
	}
	if r.privateTables != nil {
		return r.planStack(r.privateTables, "worktree-", compact)
	}
	return nil
}
func (r *repo) planStack(t *refStack, prefix string, compact bool) error {
	var e error
	if e = r.expect(prefix+tableList, t.manifest); e != nil {
		return e
	}
	refs := map[string]string{}
	logs := map[string]logEntry{}
	lo, hi := t.max+1, t.max+1
	if lo == 0 {
		return errTable
	}
	for key, c := range r.tx.paths {
		if !strings.HasPrefix(key, "table\x00") || c.Before.equal(c.After) {
			continue
		}
		name, isLog := strings.CutPrefix(c.Name, "logs/")
		if r.privateTables != nil && privateRef(name) != (prefix != "") {
			continue
		}
		if !isLog {
			refs[name] = strings.TrimSpace(string(c.After.data))
			continue
		}
		data := c.After.data
		if bytes.HasPrefix(data, c.Before.data) {
			data = data[len(c.Before.data):]
		} else {
			for k := range t.logs {
				if strings.HasPrefix(k, name+"\x00") {
					logs[k] = logEntry{}
				}
			}
		}
		list, e := parseLog(data)
		if e != nil {
			return e
		}
		for i, item := range list {
			update := lo + uint64(i)
			if update < lo {
				return errTable
			}
			hi = max(hi, update)
			k := string(be.AppendUint64([]byte(name+"\x00"), ^update))
			logs[k] = item
		}
	}
	if !compact && len(refs) == 0 && len(logs) == 0 {
		return nil
	}
	all := maps.Clone(t.refs)
	for k, v := range refs {
		if v == "" {
			delete(all, k)
		} else {
			all[k] = v
		}
	}
	for k := range all {
		for i, c := range k {
			if c == '/' && all[k[:i]] != "" {
				return errors.New("reference directory conflict")
			}
		}
	}
	manifest := bytes.Clone(t.manifest)
	if compact || len(strings.Fields(string(manifest))) >= 32 {
		lo = 1
		refs = all
		merged := maps.Clone(t.logs)
		for k, v := range logs {
			if v.new == "" {
				delete(merged, k)
			} else {
				merged[k] = v
			}
		}
		logs = merged
		manifest = nil
	}
	raw, e := tableEncode(r.hashSize(), lo, hi, refs, logs)
	if e != nil {
		return e
	}
	file := tableName(lo, hi, raw)
	if e = r.expect(prefix+"reftable/"+file, nil); e != nil {
		return e
	}
	if e = r.setMeta(prefix+"reftable/"+file, raw); e != nil {
		return e
	}
	return r.setMeta(prefix+tableList, append(manifest, file+"\n"...))
}
