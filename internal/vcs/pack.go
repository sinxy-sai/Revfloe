package vcs

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type packLocation struct {
	path   string
	offset int64
}
type packEntry struct {
	object
	byID     string
	byOffset int64
}
type byteReader interface {
	io.Reader
	io.ByteReader
}

var errPack = errors.New("invalid or truncated Git pack")
var kinds = []string{"", "commit", "tree", "blob", "tag"}

func (r *repo) loadPacks() error {
	if r.packed != nil {
		return nil
	}
	objects := map[string]packLocation{}
	files, err := filepath.Glob(r.file("objects/pack/pack-*.idx"))
	if err != nil {
		return err
	}
	for _, p := range files {
		idx, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if len(idx) < 1072 || string(idx[:8]) != "\xfftOc\x00\x00\x00\x02" {
			return errPack
		}
		end := len(idx) - 20
		sum := sha1.Sum(idx[:end])
		if !bytes.Equal(sum[:], idx[end:]) {
			return errPack
		}
		count := int(be.Uint32(idx[1028:]))
		if count > (end-1052)/28 {
			return errPack
		}
		pack := p[:len(p)-4] + ".pack"
		for i := 0; i < count; i++ {
			pos := 1032 + 20*i
			id := hex.EncodeToString(idx[pos : pos+20])
			offset := int64(be.Uint32(idx[1032+24*count+4*i:]))
			if offset >= 1<<31 {
				pos := 1032 + 28*count + 8*int(offset&0x7fffffff)
				if pos < 0 || pos+8 > end-20 {
					return errPack
				}
				offset = int64(be.Uint64(idx[pos:]))
			}
			objects[id] = packLocation{pack, offset}
		}
	}
	r.packed = objects
	return nil
}

func readPackEntry(src byteReader, start int64) (packEntry, error) {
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
			if dist >= start {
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
		var id [20]byte
		if _, err = io.ReadFull(src, id[:]); err != nil {
			return e, err
		}
		e.byID = hex.EncodeToString(id[:])
	default:
		return e, errPack
	}
	e.data, err = inflate(src, int64(size))
	if err != nil || uint64(len(e.data)) != size {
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
	var data []byte
	for src.Len() > 0 {
		op, _ := src.ReadByte()
		if op == 0 {
			return object{}, errPack
		}
		if op&128 == 0 {
			if int(op) > src.Len() {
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
			if off+length > n {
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

func (r *repo) packedObject(id string) (object, error) {
	if err := r.loadPacks(); err != nil {
		return object{}, err
	}
	loc, ok := r.packed[id]
	if !ok {
		return object{}, fmt.Errorf("missing object %s", id)
	}
	var chain [][]byte
	for len(chain) <= 128 {
		f, err := os.Open(loc.path)
		if err != nil {
			return object{}, err
		}
		if _, err = f.Seek(loc.offset, io.SeekStart); err != nil {
			f.Close()
			return object{}, err
		}
		e, err := readPackEntry(bufio.NewReader(f), loc.offset)
		f.Close()
		if err != nil {
			return object{}, err
		}
		if e.kind != "" {
			result := e.object
			for i := len(chain) - 1; i >= 0; i-- {
				result, err = applyDelta(result, chain[i])
				if err != nil {
					return object{}, err
				}
			}
			return result, nil
		}
		chain = append(chain, e.data)
		if e.byID != "" {
			loc, ok = r.packed[e.byID]
			if !ok {
				return object{}, errPack
			}
		} else {
			loc.offset = e.byOffset
		}
	}
	return object{}, errPack
}

// Resolve deltas against the received objects and any local base objects.
func (r *repo) unpack(data []byte) error {
	if len(data) < 32 || string(data[:4]) != "PACK" || be.Uint32(data[4:]) != 2 {
		return errPack
	}
	end := len(data) - 20
	sum := sha1.Sum(data[:end])
	if !bytes.Equal(sum[:], data[end:]) {
		return errPack
	}
	count := be.Uint32(data[8:])
	pending := map[int64]packEntry{}
	var expanded uint64
	src := bytes.NewReader(data[12:end])
	for i := uint32(0); i < count; i++ {
		pos := int64(end - src.Len())
		e, err := readPackEntry(src, pos)
		if err != nil {
			return err
		}
		expanded += uint64(len(e.data))
		if expanded > maxObject {
			return errors.New("expanded pack exceeds memory limit")
		}
		pending[pos] = e
	}
	if src.Len() != 0 {
		return errPack
	}
	offsets := map[int64]string{}
	for len(pending) > 0 {
		previous := len(pending)
		for pos, e := range pending {
			obj := e.object
			if e.kind == "" {
				id := e.byID
				if id == "" {
					id = offsets[e.byOffset]
				}
				if id == "" {
					continue
				}
				if !exists(r.objectPath(id)) {
					if err := r.loadPacks(); err != nil {
						return err
					}
					if _, ok := r.packed[id]; !ok {
						continue
					}
				}
				base, err := r.read(id)
				if err != nil {
					return err
				}
				obj, err = applyDelta(base, e.data)
				if err != nil {
					return err
				}
			}
			id, err := r.put(obj)
			if err != nil {
				return err
			}
			offsets[pos] = id
			delete(pending, pos)
		}
		if len(pending) == previous {
			return errPack
		}
	}
	return nil
}

func (r *repo) pack(ids []string) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("PACK")
	out.Write(be.AppendUint32(nil, 2))
	out.Write(be.AppendUint32(nil, uint32(len(ids))))
	for _, id := range ids {
		obj, err := r.read(id)
		if err != nil {
			return nil, err
		}
		var kind int
		for i, v := range kinds {
			if v == obj.kind {
				kind = i
			}
		}
		if kind == 0 {
			return nil, errPack
		}
		size := len(obj.data)
		b := byte(kind<<4 | size&15)
		for size >>= 4; size > 0; size >>= 7 {
			out.WriteByte(b | 128)
			b = byte(size & 127)
		}
		out.WriteByte(b)
		w := zlib.NewWriter(&out)
		if _, err = w.Write(obj.data); err != nil {
			return nil, err
		}
		if err = w.Close(); err != nil {
			return nil, err
		}
	}
	if out.Len() > maxObject-20 {
		return nil, errors.New("pack exceeds memory limit")
	}
	sum := sha1.Sum(out.Bytes())
	out.Write(sum[:])
	return out.Bytes(), nil
}
