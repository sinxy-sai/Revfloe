package vcs

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

var be = binary.BigEndian

type record struct {
	entry
	stage  int
	stat   [10]uint32
	assume bool
}

type index struct {
	raw     []byte
	entries map[string][]record
}

func (idx *index) state() (snapshot, error) {
	files := snapshot{}
	for name, list := range idx.entries {
		if len(list) != 1 || list[0].stage != 0 {
			return nil, fmt.Errorf("unmerged path: %s", name)
		}
		files[name] = list[0].entry
	}
	return files, nil
}

func (r *repo) readIndex() (*index, error) {
	if r.tx != nil {
		if _, err := r.watch("index", false); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(r.file("index"))
	if errors.Is(err, os.ErrNotExist) {
		return &index{entries: map[string][]record{}}, nil
	}
	if err != nil {
		return nil, err
	}
	return r.decodeIndex(data)
}

func (r *repo) decodeIndex(data []byte) (*index, error) {
	idx := &index{raw: data, entries: map[string][]record{}}
	if len(data) < 12 || string(data[:4]) != "DIRC" || be.Uint32(data[4:]) != 2 {
		return nil, errors.New("expected Git index v2")
	}
	n := be.Uint32(data[8:])
	pos := 12
	for i := uint32(0); i < n; i++ {
		if pos+62 > len(data) {
			return nil, errors.New("truncated index")
		}
		raw := data[pos:]
		var e record
		for k := range e.stat {
			e.stat[k] = be.Uint32(raw[k*4:])
		}
		e.mode = e.stat[6]
		e.id = hex.EncodeToString(raw[40:60])
		flags := be.Uint16(raw[60:])
		if flags&0x4000 != 0 {
			return nil, errors.New("extended index flags not supported")
		}
		e.stage = int(flags >> 12 & 3)
		e.assume = flags&0x8000 != 0
		length := bytes.IndexByte(raw[62:], 0)
		if length <= 0 || min(length, 4095) != int(flags&4095) {
			return nil, errors.New("invalid index name")
		}
		name := string(raw[62 : 62+length])
		if err := safeName(name); err != nil {
			return nil, err
		}
		idx.entries[name] = append(idx.entries[name], e)
		pos += (62 + length + 1 + 7) &^ 7
		if pos > len(data) {
			return nil, errors.New("truncated index entry")
		}
	}
	// Indexes created by Revfloe 0.1 had no trailer. Upgrade on the next write.
	if pos == len(data) && filepath.Base(r.dir) == metadata {
		return idx, nil
	}
	if pos+20 > len(data) {
		return nil, errors.New("index checksum missing")
	}
	end := len(data) - 20
	sum := sha1.Sum(data[:end])
	if !bytes.Equal(sum[:], data[end:]) {
		return nil, errors.New("index checksum mismatch")
	}
	for pos < end {
		if end-pos < 8 || data[pos] < 'A' || data[pos] > 'Z' {
			return nil, errors.New("unsupported mandatory index extension")
		}
		pos += 8 + int(be.Uint32(data[pos+4:]))
		if pos > end {
			return nil, errors.New("truncated index extension")
		}
	}
	return idx, nil
}

func (idx *index) encode() ([]byte, error) {
	data := []byte("DIRC")
	data = be.AppendUint32(data, 2)
	n := 0
	for _, records := range idx.entries {
		n += len(records)
	}
	data = be.AppendUint32(data, uint32(n))
	for _, path := range keys(idx.entries) {
		if err := safeName(path); err != nil {
			return nil, err
		}
		records := idx.entries[path]
		sort.Slice(records, func(i, j int) bool { return records[i].stage < records[j].stage })
		for _, item := range records {
			start := len(data)
			item.stat[6] = item.mode
			for _, v := range item.stat {
				data = be.AppendUint32(data, v)
			}
			id, err := hex.DecodeString(item.id)
			if err != nil || len(id) != 20 {
				return nil, errors.New("invalid index object")
			}
			data = append(data, id...)
			flags := uint16(min(len(path), 4095)) | uint16(item.stage<<12)
			if item.assume {
				flags |= 0x8000
			}
			data = be.AppendUint16(data, flags)
			data = append(data, path...)
			data = append(data, make([]byte, 8-(len(data)-start)%8)...)
		}
	}
	sum := sha1.Sum(data)
	return append(data, sum[:]...), nil
}

func (r *repo) saveIndex(idx *index) error {
	raw, err := idx.encode()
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
