package vcs

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

var be = binary.BigEndian

type record struct {
	entry
	stage                int
	stat                 [10]uint32
	assume, skip, intent bool
}
type namedRecord struct {
	name string
	record
}

type index struct {
	split        bool
	shared       []byte
	replacements bool
	width        int
	sparse       bool
	compact      bool
	sparseTrees  []string
	raw          []byte
	version      uint32
	entries      map[string][]record
	undo         map[string][]record
	// Opaque optional data survives a rewrite. Cache extensions with
	// offsets, file stats, or entry numbers become stale.
	extra []byte
}

func (idx *index) state() (snapshot, error) {
	files := snapshot{}
	for name, list := range idx.entries {
		if len(list) != 1 || list[0].stage != 0 {
			return nil, fmt.Errorf("unmerged path: %s", name)
		}
		if !list[0].intent {
			files[name] = list[0].entry
		}
	}
	return files, nil
}

func (idx *index) attrSource() snapshot {
	files := snapshot{}
	for name, list := range idx.entries {
		if filepath.Base(name) != ".gitattributes" {
			continue
		}
		for _, rec := range list {
			if !rec.intent && (rec.stage == 0 || rec.stage == 2) {
				files[name] = rec.entry
				break
			}
		}
	}
	return files
}
func (idx *index) normal(name string) record {
	if list := idx.entries[name]; len(list) == 1 && list[0].stage == 0 {
		return list[0]
	}
	return record{}
}

func (r *repo) readIndex() (*index, error) {
	if r.tx != nil {
		if _, err := r.watch("index", false); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(r.file("index"))
	if errors.Is(err, os.ErrNotExist) {
		value := os.Getenv("GIT_INDEX_VERSION")
		if value == "" {
			value = r.setting("index", "version")
		}
		if value == "" {
			value = "2"
		}
		n, e := strconv.Atoi(value)
		if e != nil || n < 2 || n > 4 {
			return nil, fmt.Errorf("unsupported index version: %s", value)
		}
		return &index{split: r.boolean("core", "splitindex", false), width: r.hashSize(), sparse: r.boolean("index", "sparse", false), version: uint32(n), entries: map[string][]record{}}, nil
	}
	if err != nil {
		return nil, err
	}
	return r.decodeIndex(data)
}

// Version 4 stores a remove-count followed by a suffix. Its integer is
// the same biased big-endian encoding as an OFS_DELTA distance.
func readPrefix(data []byte, limit int) (int, int, error) {
	n := 0
	for i, b := range data {
		if i >= 9 || n > limit>>7 {
			return 0, 0, errors.New("invalid index prefix length")
		}
		n = (n << 7) | int(b&127)
		if n > limit {
			return 0, 0, errors.New("index prefix exceeds previous path")
		}
		if b&128 == 0 {
			return n, i + 1, nil
		}
		n++
	}
	return 0, 0, errors.New("truncated index prefix")
}
func appendPrefix(dst []byte, n int) []byte {
	var buf [10]byte
	i := len(buf) - 1
	buf[i] = byte(n & 127)
	for n >>= 7; n != 0; n >>= 7 {
		i--
		n--
		buf[i] = byte(n&127) | 128
	}
	return append(dst, buf[i:]...)
}
func parseRecord(buf []byte, version uint32, prev string, width int) (namedRecord, int, error) {
	var item namedRecord
	bad := errors.New("invalid or truncated index entry")
	if len(buf) < 42+width {
		return item, 0, bad
	}
	for i := range item.stat {
		item.stat[i] = be.Uint32(buf[4*i:])
	}
	item.mode = item.stat[6]
	item.id = hex.EncodeToString(buf[40 : 40+width])
	flags := be.Uint16(buf[40+width:])
	item.stage = int(flags >> 12 & 3)
	item.assume = flags&0x8000 != 0
	p := 42 + width
	if flags&0x4000 != 0 {
		if version < 3 || len(buf) < p+2 {
			return item, 0, bad
		}
		ext := be.Uint16(buf[p:])
		if ext&^0x6000 != 0 {
			return item, 0, errors.New("unknown extended index flags")
		}
		item.skip = ext&0x4000 != 0
		item.intent = ext&0x2000 != 0
		p += 2
	}
	prefix := ""
	if version == 4 {
		remove, n, err := readPrefix(buf[p:], len(prev))
		if err != nil {
			return item, 0, err
		}
		prefix = prev[:len(prev)-remove]
		p += n
	}
	length := bytes.IndexByte(buf[p:], 0)
	if length < 0 {
		return item, 0, bad
	}
	item.name = prefix + string(buf[p:p+length])
	if min(len(item.name), 4095) != int(flags&4095) {
		return item, 0, bad
	}
	p += length + 1
	if version < 4 {
		end := (p + 7) &^ 7
		if end > len(buf) || len(bytes.Trim(buf[p:end], "\x00")) != 0 {
			return item, 0, bad
		}
		p = end
	}
	return item, p, nil
}

type indexParts struct {
	records []namedRecord
	version uint32
	link    []byte
	sparse  bool
	extra   []byte
	undo    map[string][]record
}

func parseIndex(data []byte, legacy, skipHash bool) (indexParts, error) {
	return parseIndexSize(data, legacy, skipHash, 20)
}
func parseIndexSize(data []byte, legacy, skipHash bool, width int) (indexParts, error) {
	var parts indexParts
	if len(data) < 12 || string(data[:4]) != "DIRC" {
		return parts, errors.New("invalid Git index header")
	}
	v := be.Uint32(data[4:])
	if v < 2 || v > 4 {
		return parts, fmt.Errorf("unsupported Git index version %d", v)
	}
	parts.version = v
	n := be.Uint32(data[8:])
	pos, prev := 12, ""
	for i := uint32(0); i < n; i++ {
		item, size, err := parseRecord(data[pos:], v, prev, width)
		if err != nil {
			return parts, fmt.Errorf("index entry %d: %w", i, err)
		}
		parts.records = append(parts.records, item)
		pos += size
		prev = item.name
	}
	if pos == len(data) && legacy && v == 2 {
		return parts, nil
	}
	end := len(data) - width
	if pos > end {
		return parts, errors.New("index checksum missing")
	}
	sum := checksum(width, data[:end])
	if !bytes.Equal(sum[:], data[end:]) && !(skipHash && bytes.Equal(data[end:], make([]byte, width))) {
		return parts, errors.New("index checksum mismatch")
	}
	seen := map[string]bool{}
	for pos < end {
		if end-pos < 8 {
			return parts, errors.New("truncated index extension")
		}
		sig := string(data[pos : pos+4])
		size := uint64(be.Uint32(data[pos+4:]))
		if size > uint64(end-pos-8) || seen[sig] {
			return parts, fmt.Errorf("invalid index extension %q", sig)
		}
		seen[sig] = true
		stop := pos + 8 + int(size)
		switch sig {
		case "link":
			if size < uint64(width) {
				return parts, errors.New("invalid split index link")
			}
			parts.link = data[pos+8 : stop]
		case "sdir":
			if size != 0 {
				return parts, errors.New("invalid sparse index extension")
			}
			parts.sparse = true
		case "REUC":
			var err error
			parts.undo, err = readResolveUndo(data[pos+8:stop], width)
			if err != nil {
				return parts, err
			}
		case "TREE", "EOIE", "IEOT", "UNTR", "FSMN":
			// Git can regenerate these caches from the new entries.
		default:
			if sig[0] < 'A' || sig[0] > 'Z' {
				return parts, fmt.Errorf("unsupported mandatory index extension %q", sig)
			}
			parts.extra = append(parts.extra, data[pos:stop]...)
		}
		pos = stop
	}
	return parts, nil
}

func checkRecord(e record) error {
	if e.stage < 0 || e.stage > 3 || e.stage != 0 && (e.skip || e.intent) || e.skip && e.intent {
		return errors.New("invalid index stage or flags")
	}
	switch e.mode {
	case 0100644, 0100755, 0120000, 0160000:
	default:
		return fmt.Errorf("invalid index mode %06o", e.mode)
	}
	if !validOID(e.id) || isZero(e.id) {
		return errors.New("invalid index object")
	}
	return nil
}

func (r *repo) decodeIndex(data []byte) (*index, error) {
	parts, err := parseIndexSize(data, filepath.Base(r.dir) == metadata, r.boolean("index", "skiphash", false), r.hashSize())
	if err != nil {
		return nil, err
	}
	if parts.link != nil {
		parts.records, err = r.mergeShared(parts.link, parts.records)
		if err != nil {
			return nil, err
		}
	}
	idx := &index{split: parts.link != nil || r.boolean("core", "splitindex", false), width: r.hashSize(), sparse: parts.sparse || r.boolean("index", "sparse", false), raw: data, version: parts.version, entries: map[string][]record{}, extra: parts.extra, undo: parts.undo}
	if parts.link != nil {
		idx.shared = parts.link[:r.hashSize()]
	}
	last := ""
	for _, item := range parts.records {
		name := item.name
		if name < last {
			return nil, errors.New("unsorted index")
		}
		last = name
		if item.mode == 040000 {
			if !parts.sparse || !item.skip || item.stage != 0 || !strings.HasSuffix(name, "/") || safeName(strings.TrimSuffix(name, "/")) != nil {
				return nil, errors.New("invalid sparse directory")
			}
			idx.sparseTrees = append(idx.sparseTrees, item.id)
			tree, err := r.files(item.id)
			if err != nil {
				return nil, err
			}
			for path, e := range tree {
				if _, exists := idx.entries[name+path]; exists {
					return nil, errors.New("overlapping sparse index")
				}
				idx.entries[name+path] = []record{{entry: e, skip: true}}
			}
			continue
		}
		if err := safeName(name); err != nil {
			return nil, err
		}
		if err := checkRecord(item.record); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		list := idx.entries[name]
		if len(list) > 0 && (list[0].stage == 0 || item.stage <= list[len(list)-1].stage) {
			return nil, fmt.Errorf("duplicate index entry: %s", name)
		}
		idx.entries[name] = append(list, item.record)
	}
	if err := r.checkIndexPaths(idx); err != nil {
		return nil, err
	}
	return idx, nil
}

func (idx *index) encode() ([]byte, error) {
	width := idx.width
	if width == 0 {
		width = 20
	}
	v := idx.version
	if v == 0 {
		v = 2
	}
	if v < 2 || v > 4 {
		return nil, errors.New("invalid index version")
	}
	n := 0
	for _, list := range idx.entries {
		n += len(list)
		for _, e := range list {
			if e.skip || e.intent {
				v = max(v, 3)
			}
		}
	}
	data := be.AppendUint32([]byte("DIRC"), v)
	data = be.AppendUint32(data, uint32(n))
	prev := ""
	for _, path := range keys(idx.entries) {
		records := idx.entries[path]
		dir := idx.compact && len(records) == 1 && records[0].mode == 040000 && records[0].skip && strings.HasSuffix(path, "/")
		checked := path
		if dir {
			checked = strings.TrimSuffix(path, "/")
		}
		replacement := idx.replacements && path == ""
		if err := safeName(checked); err != nil && !replacement {
			return nil, err
		}
		if !replacement {
			sort.Slice(records, func(i, j int) bool { return records[i].stage < records[j].stage })
		}
		for i, item := range records {
			if len(item.id) != 2*width || !validOID(item.id) || isZero(item.id) {
				return nil, errors.New("wrong index object format")
			}
			if err := checkRecord(item); err != nil && !dir {
				return nil, err
			}
			if !replacement && i > 0 && (records[0].stage == 0 || records[i-1].stage == item.stage) {
				return nil, errors.New("duplicate index stage")
			}
			start := len(data)
			item.stat[6] = item.mode
			for _, value := range item.stat {
				data = be.AppendUint32(data, value)
			}
			id, _ := hex.DecodeString(item.id)
			data = append(data, id...)
			flags := uint16(min(len(path), 4095)) | uint16(item.stage<<12)
			if item.assume {
				flags |= 0x8000
			}
			if item.intent || item.skip {
				flags |= 0x4000
			}
			data = be.AppendUint16(data, flags)
			if item.intent {
				data = be.AppendUint16(data, 0x2000)
			}
			if item.skip {
				data = be.AppendUint16(data, 0x4000)
			}
			if v == 4 {
				common := 0
				for common < len(prev) && common < len(path) && prev[common] == path[common] {
					common++
				}
				data = appendPrefix(data, len(prev)-common)
				data = append(data, path[common:]...)
				data = append(data, 0)
				prev = path
			} else {
				data = append(data, path...)
				data = append(data, make([]byte, 8-(len(data)-start)%8)...)
			}
		}
	}
	data = idx.appendResolveUndo(data)
	data = append(data, idx.extra...)
	if idx.compact {
		data = append(data, "sdir\x00\x00\x00\x00"...)
	}
	sum := checksum(width, data)
	return append(data, sum[:]...), nil
}
func (r *repo) saveIndex(idx *index) error {
	if err := r.checkIndexPaths(idx); err != nil {
		return err
	}
	// Worktree writes are pending until the journal commits. The output
	// size is known already, but its filesystem timestamp is not. Preserve
	// that distinction from read-tree, which does not update the worktree.
	if r.tx != nil {
		for _, c := range r.tx.Changes {
			if !c.Work || c.After.Hash == "" || c.After.equal(c.Before) {
				continue
			}
			if records := idx.entries[c.Name]; len(records) == 1 && records[0].stage == 0 && !records[0].skip && records[0].mode != 0160000 {
				records[0].stat = [10]uint32{9: uint32(len(c.After.data))}
			}
		}
	}
	idx.width = r.hashSize()
	disk, err := r.compactIndex(idx)
	if err != nil {
		return err
	}
	if disk.compact {
		if err = r.sparseCache(disk); err != nil {
			return err
		}
	}
	var raw []byte
	if idx.split {
		raw, err = r.encodeSplit(disk)
	} else {
		raw, err = disk.encode()
	}
	if err != nil {
		return err
	}
	if err = r.expect("index", idx.raw); err != nil {
		return err
	}
	return r.setMeta("index", raw)
}

func (r *repo) record(name string, e entry) record {
	rec := record{entry: e}
	if info, err := os.Lstat(r.work(name)); err == nil {
		m := info.ModTime()
		rec.stat[2], rec.stat[3] = uint32(m.Unix()), uint32(m.Nanosecond())
		rec.stat[9] = uint32(info.Size())
	}
	return rec
}
