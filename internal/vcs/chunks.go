package vcs

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
)

// Commit graphs and multi-pack indexes share the same chunk lookup table.
type chunk struct {
	tag  string
	data []byte
}
type chunks map[string][]byte

var badChunks = errors.New("invalid chunk index or checksum")

func (r *repo) chunkFile(magic string, packs int, list []chunk) []byte {
	b := append([]byte(magic), 1, hashVersion(r.hashSize()), byte(len(list)), 0)
	if magic == "MIDX" {
		b = be.AppendUint32(b, uint32(packs))
	}
	offset := len(b) + 12*(len(list)+1)
	for _, c := range list {
		b = append(b, c.tag...)
		b = be.AppendUint64(b, uint64(offset))
		offset += len(c.data)
	}
	b = be.AppendUint64(be.AppendUint32(b, 0), uint64(offset))
	for _, c := range list {
		b = append(b, c.data...)
	}
	return append(b, checksum(r.hashSize(), b)...)
}
func (r *repo) parseChunks(b []byte, magic string) (chunks, error) {
	h := 8
	if magic == "MIDX" {
		h = 12
	}
	end := len(b) - r.hashSize()
	if end < h+12 || string(b[:4]) != magic || b[4] != 1 && !(magic == "MIDX" && b[4] == 2) || b[5] != hashVersion(r.hashSize()) || magic != "CGPH" && b[7] != 0 || !bytes.Equal(checksum(r.hashSize(), b[:end]), b[end:]) {
		return nil, badChunks
	}
	n := int(b[6])
	first := h + 12*(n+1)
	if first > end || be.Uint64(b[h+4:]) != uint64(first) {
		return nil, badChunks
	}
	out := chunks{}
	for i := 0; i < n; i++ {
		p := h + 12*i
		tag := string(b[p : p+4])
		lo, hi := be.Uint64(b[p+4:]), be.Uint64(b[p+16:])
		if tag == "\x00\x00\x00\x00" || out[tag] != nil || hi < lo || hi > uint64(end) {
			return nil, badChunks
		}
		out[tag] = b[lo:hi]
	}
	if be.Uint32(b[first-12:]) != 0 || be.Uint64(b[first-8:]) != uint64(end) {
		return nil, badChunks
	}
	return out, nil
}

type oidTable struct {
	fan, ids []byte
	width    int
}

func (t oidTable) count() int       { return len(t.ids) / t.width }
func (t oidTable) key(i int) []byte { return t.ids[i*t.width : (i+1)*t.width] }
func (t oidTable) id(i int) string  { return hex.EncodeToString(t.key(i)) }
func (t oidTable) search(raw []byte) int {
	if len(raw) != t.width {
		return -1
	}
	p := 4 * int(raw[0])
	l, h := 0, int(be.Uint32(t.fan[p:]))
	if p > 0 {
		l = int(be.Uint32(t.fan[p-4:]))
	}
	i := l + sort.Search(h-l, func(j int) bool { return bytes.Compare(t.key(l+j), raw) >= 0 })
	if i == h || !bytes.Equal(t.key(i), raw) {
		return -1
	}
	return i
}
func (r *repo) oidTable(c chunks) (oidTable, error) {
	t := oidTable{c["OIDF"], c["OIDL"], r.hashSize()}
	if len(t.fan) != 1024 || t.ids == nil || len(t.ids)%t.width != 0 {
		return t, badChunks
	}
	p := 0
	for i := 0; i < 256; i++ {
		for p < t.count() && int(t.key(p)[0]) == i {
			if p > 0 && bytes.Compare(t.key(p-1), t.key(p)) >= 0 {
				return t, badChunks
			}
			p++
		}
		if uint32(p) != be.Uint32(t.fan[i*4:]) {
			return t, badChunks
		}
	}
	if p != t.count() {
		return t, badChunks
	}
	return t, nil
}
func lookupChunks(ids []string) []chunk {
	var counts [256]uint32
	var fan, oids []byte
	for _, s := range ids {
		raw, _ := hex.DecodeString(s)
		counts[raw[0]]++
		oids = append(oids, raw...)
	}
	total := uint32(0)
	for _, n := range counts {
		total += n
		fan = be.AppendUint32(fan, total)
	}
	return []chunk{{"OIDF", fan}, {"OIDL", oids}}
}

// Coordinate publication with Git writers too. Keep the old index readable
// until all bytes and the trailing digest have reached disk.
func publishIndex(path string, data []byte) error {
	if err := mkdirDurable(filepath.Dir(path)); err != nil {
		return err
	}
	lock := path + ".lock"
	f, e := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if e != nil {
		return e
	}
	defer func() {
		if f != nil {
			f.Close()
			os.Remove(lock)
		}
	}()
	if _, e = f.Write(data); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	// Git marks accelerator files read-only on Windows. MoveFileExW
	// cannot replace a read-only destination. Set the final attributes on
	// our complete replacement first, and restore the old one on failure.
	old, statErr := os.Lstat(path)
	if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if old != nil && !old.Mode().IsRegular() {
		return fmt.Errorf("unsafe index destination %s", path)
	}
	readonly := runtime.GOOS == "windows" && old != nil && old.Mode().Perm()&0200 == 0
	if readonly {
		if e = os.Chmod(lock, old.Mode().Perm()); e != nil {
			return e
		}
		if e = os.Chmod(path, old.Mode().Perm()|0200); e != nil {
			return e
		}
	}
	if e = durableRename(lock, path); e != nil {
		if readonly {
			if now, err := os.Lstat(path); err == nil && os.SameFile(old, now) {
				e = errors.Join(e, os.Chmod(path, old.Mode().Perm()))
			}
		}
		return fmt.Errorf("publish %s: %w", path, e)
	}
	f = nil
	return nil
}
