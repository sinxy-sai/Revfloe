package vcs

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const idxMagic = "\xfftOc\x00\x00\x00\x02"
const idxNames = 8 + 256*4

type packRecord struct {
	id     string
	offset int64
	crc    uint32
}

// Keep the compact v2 index. A lookup searches only the fan-out bucket
// of the first byte, without allocating a string and map entry per object.
type packIndex struct {
	path string
	data []byte
	n    int
	size int64
}

func (p *packIndex) oid(i int) []byte {
	at := idxNames + 20*i
	return p.data[at : at+20]
}
func (p *packIndex) offset(i int) int64 {
	at := idxNames + p.n*24 + 4*i
	v := be.Uint32(p.data[at:])
	if v < 1<<31 {
		return int64(v)
	}
	pos := int64(idxNames+p.n*28) + 8*int64(v&0x7fffffff)
	if pos+8 > int64(len(p.data)-40) {
		return -1
	}
	return int64(be.Uint64(p.data[pos:]))
}
func (p *packIndex) crc(i int) uint32 { return be.Uint32(p.data[idxNames+20*p.n+4*i:]) }
func (p *packIndex) bucket(b byte) (int, int) {
	lo := 0
	if b != 0 {
		lo = int(be.Uint32(p.data[4+4*int(b):]))
	}
	return lo, int(be.Uint32(p.data[8+4*int(b):]))
}
func (p *packIndex) find(key []byte) int64 {
	lo, hi := p.bucket(key[0])
	i := lo + sort.Search(hi-lo, func(i int) bool { return bytes.Compare(p.oid(lo+i), key) >= 0 })
	if i == hi || !bytes.Equal(p.oid(i), key) {
		return 0
	}
	return p.offset(i)
}
func (r *repo) findPacked(id string) (*packIndex, int64) {
	var key [20]byte
	if len(id) != 40 {
		return nil, 0
	}
	if _, err := hex.Decode(key[:], []byte(id)); err != nil {
		return nil, 0
	}
	for _, p := range r.packs {
		if off := p.find(key[:]); off != 0 {
			return p, off
		}
	}
	return nil, 0
}
func (r *repo) hasObject(id string) (bool, error) {
	if !validOID(id) {
		return false, errPack
	}
	if err := r.loadPacks(); err != nil {
		return false, err
	}
	if p, _ := r.findPacked(id); p != nil {
		return true, nil
	}
	_, err := os.Stat(r.objectPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
func (r *repo) clearPacks() { r.packs = nil; r.packCache = nil }
func (r *repo) loadPacks() error {
	if r.packs != nil {
		return nil
	}
	packs := []*packIndex{}
	dir := r.file("objects/pack")
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, d := range files {
		name := d.Name()
		if !strings.HasPrefix(name, "pack-") || !strings.HasSuffix(name, ".idx") {
			continue
		}
		base := strings.TrimSuffix(name, ".idx")
		if !validOID(base[5:]) || d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: %w", name, errPack)
		}
		p, err := openPackIndex(filepath.Join(dir, base+".pack"), filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		packs = append(packs, p)
	}
	r.packs = packs
	return nil
}

func openPackIndex(pack, idx string) (*packIndex, error) {
	for _, path := range []string{pack, idx} {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errPack
		}
	}
	data, err := os.ReadFile(idx)
	if err != nil {
		return nil, err
	}
	end := len(data) - 40
	if end < idxNames || string(data[:8]) != idxMagic {
		return nil, errPack
	}
	sum := sha1.Sum(data[:end+20])
	if !bytes.Equal(sum[:], data[end+20:]) {
		return nil, errors.New("index checksum mismatch")
	}
	n := int(be.Uint32(data[idxNames-4:]))
	if n < 0 || n > (end-idxNames)/28 || (end-idxNames-28*n)%8 != 0 {
		return nil, errPack
	}
	f, err := os.Open(pack)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	p := &packIndex{path: pack, data: data, n: n, size: st.Size()}
	var header [12]byte
	var tail [20]byte
	if p.size < 32 {
		return nil, errPack
	}
	if _, err = f.ReadAt(header[:], 0); err != nil || !validPackHeader(header[:]) || int(be.Uint32(header[8:])) != n {
		return nil, errPack
	}
	if _, err = f.ReadAt(tail[:], p.size-20); err != nil || !bytes.Equal(data[end:end+20], tail[:]) {
		return nil, errors.New("pack and index do not match")
	}
	for i := range 256 {
		lo, hi := p.bucket(byte(i))
		if lo < 0 || hi < lo || hi > n {
			return nil, errPack
		}
		for j := lo; j < hi; j++ {
			off := p.offset(j)
			if p.oid(j)[0] != byte(i) || j > lo && bytes.Compare(p.oid(j-1), p.oid(j)) >= 0 || off < 12 || off >= p.size-20 {
				return nil, errPack
			}
		}
	}
	return p, nil
}

// Verify the compressed representation as well as the reconstructed IDs.
// Used by full maintenance, verify-pack and fsck --full.
func (p *packIndex) verify() error {
	if _, _, err := p.times(); err != nil {
		return err
	}
	f, err := os.Open(p.path)
	if err != nil {
		return err
	}
	defer f.Close()
	order := make([]int, p.n)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return p.offset(order[i]) < p.offset(order[j]) })
	sum := sha1.New()
	src := bufio.NewReaderSize(f, 64<<10)
	if _, err = io.CopyN(sum, src, 12); err != nil {
		return err
	}
	at := int64(12)
	crc := crc32.NewIEEE()
	both := io.MultiWriter(sum, crc)
	chunk := make([]byte, 64<<10)
	for i, j := range order {
		stop := p.size - 20
		if i+1 < p.n {
			stop = p.offset(order[i+1])
		}
		if p.offset(j) != at || stop <= at {
			return errPack
		}
		crc.Reset()
		n, err := io.CopyBuffer(both, io.LimitReader(src, stop-at), chunk)
		if err != nil || n != stop-at || crc.Sum32() != p.crc(j) {
			return fmt.Errorf("pack CRC mismatch at offset %d", at)
		}
		at = stop
	}
	if at != p.size-20 || !bytes.Equal(sum.Sum(nil), p.data[len(p.data)-40:len(p.data)-20]) {
		return errors.New("pack checksum mismatch")
	}
	// Re-read using just this pack. A duplicate in another pack or in the
	// loose store must never hide a corrupt copy during maintenance.
	check := &packDecoder{file: f, lookup: p.find, cache: newPackCache()}
	for _, i := range order {
		obj, _, err := check.at(p.offset(i), 0)
		if err != nil {
			return err
		}
		if obj.id() != hex.EncodeToString(p.oid(i)) {
			return fmt.Errorf("wrong packed object at offset %d", p.offset(i))
		}
	}
	return nil
}

func writePackIndex(dst io.Writer, entries []packRecord, digest []byte) error {
	if len(digest) != 20 {
		return errPack
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })
	var fan [256]uint32
	for i, e := range entries {
		if !validOID(e.id) || i > 0 && e.id == entries[i-1].id || e.offset < 12 {
			return errPack
		}
		fan[hexByte(e.id)]++
	}
	sum := sha1.New()
	w := bufio.NewWriterSize(io.MultiWriter(dst, sum), 64<<10)
	w.WriteString(idxMagic)
	var buf [20]byte
	var n uint32
	put := func(v uint32) { be.PutUint32(buf[:], v); w.Write(buf[:4]) }
	for _, cnt := range fan {
		n += cnt
		put(n)
	}
	for _, e := range entries {
		if _, err := hex.Decode(buf[:], []byte(e.id)); err != nil {
			return err
		}
		w.Write(buf[:])
	}
	for _, e := range entries {
		put(e.crc)
	}
	large := uint32(0)
	for _, e := range entries {
		if e.offset < 1<<31 {
			put(uint32(e.offset))
		} else {
			put(large | 1<<31)
			large++
		}
	}
	for _, e := range entries {
		if e.offset >= 1<<31 {
			be.PutUint64(buf[:], uint64(e.offset))
			w.Write(buf[:8])
		}
	}
	w.Write(digest)
	if err := w.Flush(); err != nil {
		return err
	}
	_, err := dst.Write(sum.Sum(nil))
	return err
}

func hexByte(id string) byte {
	var key [1]byte
	hex.Decode(key[:], []byte(id[:2]))
	return key[0]
}
