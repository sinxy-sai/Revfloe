package vcs

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"container/list"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

type packEntry struct {
	object
	size     int64
	byID     string
	byOffset int64
}
type byteReader interface {
	io.Reader
	io.ByteReader
}

var errPack = errors.New("invalid or truncated Git pack")
var kinds = []string{"", "commit", "tree", "blob", "tag"}

func readEntryHeader(src byteReader, start int64, width int) (packEntry, error) {
	var e packEntry
	first, err := src.ReadByte()
	if err != nil {
		return e, err
	}
	tag := int((first >> 4) & 7)
	size := uint64(first & 15)
	if first&128 != 0 {
		rest, err := binary.ReadUvarint(src)
		if err != nil || rest > maxObject/16 {
			return e, errPack
		}
		size |= rest << 4
	}
	if size > maxObject {
		return e, errPack
	}
	switch tag {
	case 1, 2, 3, 4:
		e.kind = kinds[tag]
	case 6:
		b, err := src.ReadByte()
		if err != nil {
			return e, err
		}
		dist := int64(b & 127)
		for b&128 != 0 {
			if dist >= start || dist > (1<<55)-2 {
				return e, errPack
			}
			b, err = src.ReadByte()
			if err != nil {
				return e, err
			}
			dist = ((dist + 1) << 7) | int64(b&127)
		}
		if dist <= 0 || start-dist < 12 {
			return e, errPack
		}
		e.byOffset = start - dist
	case 7:
		id := make([]byte, width)
		if _, err = io.ReadFull(src, id[:]); err != nil {
			return e, err
		}
		e.byID = hex.EncodeToString(id[:])
	default:
		return e, errPack
	}
	e.size = int64(size)
	return e, nil
}
func readPackEntry(src byteReader, start int64, width int) (packEntry, error) {
	e, err := readEntryHeader(src, start, width)
	if err != nil {
		return e, err
	}
	e.data, err = inflateEntry(src, e.size)
	if err != nil {
		return e, errPack
	}
	return e, nil
}

func applyDelta(base object, delta []byte) (object, error) {
	src := bytes.NewReader(delta)
	n, err := binary.ReadUvarint(src)
	if err != nil || n != uint64(len(base.data)) {
		return object{}, errPack
	}
	size, err := binary.ReadUvarint(src)
	if err != nil || size > maxObject {
		return object{}, errPack
	}
	data := make([]byte, 0, min(size, 1<<20))
	for src.Len() > 0 {
		op, _ := src.ReadByte()
		if op == 0 {
			return object{}, errPack
		}
		if op&128 == 0 {
			if int(op) > src.Len() || uint64(len(data))+uint64(op) > size {
				return object{}, errPack
			}
			data = append(data, delta[len(delta)-src.Len():len(delta)-src.Len()+int(op)]...)
			src.Seek(int64(op), io.SeekCurrent)
		} else {
			var off, length uint64
			for i := 0; i < 7; i++ {
				if op&(1<<i) == 0 {
					continue
				}
				b, err := src.ReadByte()
				if err != nil {
					return object{}, err
				}
				if i < 4 {
					off |= uint64(b) << (8 * i)
				} else {
					length |= uint64(b) << (8 * (i - 4))
				}
			}
			if length == 0 {
				length = 65536
			}
			if off+length > n || uint64(len(data))+length > size {
				return object{}, errPack
			}
			data = append(data, base.data[off:off+length]...)
		}
		if uint64(len(data)) > size {
			return object{}, errPack
		}
	}
	if uint64(len(data)) != size {
		return object{}, errPack
	}
	return object{base.kind, data}, nil
}

const maxPackDepth = 128

func validPackHeader(b []byte) bool {
	return len(b) == 12 && string(b[:4]) == "PACK" && (be.Uint32(b[4:]) == 2 || be.Uint32(b[4:]) == 3)
}

// Reuse the DEFLATE dictionary, but never pool a failing decoder.
var inflaters sync.Pool

func openInflater(src byteReader) (io.ReadCloser, error) {
	var z io.ReadCloser
	var err error
	if item := inflaters.Get(); item != nil {
		z = item.(io.ReadCloser)
		err = z.(zlib.Resetter).Reset(src, nil)
	} else {
		z, err = zlib.NewReader(src)
	}
	return z, err
}
func readExact(z io.Reader, n int64) ([]byte, error) {
	var err error
	var data []byte
	if n <= 16<<20 {
		data = make([]byte, n)
		if _, err = io.ReadFull(z, data); err != nil {
			return nil, errPack
		}
		var extra [1]byte
		if got, err := io.ReadFull(z, extra[:]); got != 0 || err != io.EOF {
			return nil, errPack
		}
	} else {
		data, err = io.ReadAll(io.LimitReader(z, n+1))
		if err != nil || int64(len(data)) != n {
			return nil, errPack
		}
	}
	return data, nil
}
func inflateEntry(src byteReader, n int64) ([]byte, error) {
	z, err := openInflater(src)
	if err != nil {
		return nil, err
	}
	data, err := readExact(z, n)
	if err != nil {
		return nil, err
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	inflaters.Put(z)
	return data, nil
}

type packKey struct {
	file   string
	offset int64
}
type cachedBase struct {
	key   packKey
	obj   object
	depth int
}
type packCache struct {
	used    int
	queue   list.List
	entries map[packKey]*list.Element
}

func newPackCache() *packCache { return &packCache{entries: map[packKey]*list.Element{}} }
func (c *packCache) get(k packKey) (object, int, bool) {
	if elem := c.entries[k]; elem != nil {
		c.queue.MoveToFront(elem)
		hit := elem.Value.(cachedBase)
		return hit.obj, hit.depth, true
	}
	return object{}, 0, false
}
func (c *packCache) add(k packKey, o object, depth int) {
	const budget = 16 << 20
	if len(o.data) > budget || c.entries[k] != nil {
		return
	}
	for c.used+len(o.data) > budget || c.queue.Len() >= 512 {
		old := c.queue.Remove(c.queue.Back()).(cachedBase)
		c.used -= len(old.obj.data)
		delete(c.entries, old.key)
	}
	c.used += len(o.data)
	c.entries[k] = c.queue.PushFront(cachedBase{k, o, depth})
}

type packDecoder struct {
	width  int
	file   *os.File
	lookup func([]byte) int64
	cache  *packCache
	reader *bufio.Reader
}

func (d *packDecoder) seek(off int64) *bufio.Reader {
	src := io.NewSectionReader(d.file, off, 1<<63-1-off)
	if d.reader == nil {
		d.reader = bufio.NewReaderSize(src, 32<<10)
	} else {
		d.reader.Reset(src)
	}
	return d.reader
}
func (d *packDecoder) entry(off int64) (packEntry, error) {
	if off < 12 {
		return packEntry{}, errPack
	}
	return readPackEntry(d.seek(off), off, d.width)
}

// Follow only the headers down the delta chain. Inflate each patch on the
// way back, so a long chain never pins every expanded patch at once.
func (d *packDecoder) at(off int64, level int) (object, int, error) {
	var chain []int64
	var obj object
	var depth int
	for {
		if off < 12 || level+len(chain) > maxPackDepth {
			return object{}, 0, errPack
		}
		key := packKey{d.file.Name(), off}
		if cached, n, ok := d.cache.get(key); ok {
			if level+len(chain)+n > maxPackDepth {
				return object{}, 0, errPack
			}
			obj, depth = cached, n
			break
		}
		src := d.seek(off)
		e, err := readEntryHeader(src, off, d.width)
		if err != nil {
			return object{}, 0, err
		}
		if e.kind != "" {
			obj.kind = e.kind
			obj.data, err = inflateEntry(src, e.size)
			if err != nil {
				return object{}, 0, err
			}
			d.cache.add(key, obj, 0)
			break
		}
		chain = append(chain, off)
		off = e.byOffset
		if e.byID != "" {
			raw, _ := hex.DecodeString(e.byID)
			off = d.lookup(raw)
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		e, err := d.entry(chain[i])
		if err != nil {
			return object{}, 0, err
		}
		obj, err = applyDelta(obj, e.data)
		if err != nil {
			return object{}, 0, err
		}
		depth++
		d.cache.add(packKey{d.file.Name(), chain[i]}, obj, depth)
	}
	return obj, depth, nil
}

func (r *repo) packedObject(id string) (object, error) {
	if err := r.loadPacks(); err != nil {
		return object{}, err
	}
	p, off := r.findPacked(id)
	if p == nil {
		return object{}, fmt.Errorf("missing object %s", id)
	}
	if r.packCache == nil {
		r.packCache = newPackCache()
	}
	if o, _, ok := r.packCache.get(packKey{p.path, off}); ok {
		return o, nil
	}
	f, err := os.Open(p.path)
	if err != nil {
		return object{}, err
	}
	defer f.Close()
	d := packDecoder{width: r.hashSize(), file: f, lookup: p.find, cache: r.packCache}
	obj, _, err := d.at(off, 0)
	return obj, err
}
