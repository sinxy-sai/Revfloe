package vcs

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"hash/crc32"
	"io"
)

type packOptions struct {
	window, depth int
	ofs           bool
	threads       int
}

func standardPack() packOptions { return packOptions{window: 10, depth: 32, ofs: true} }

type packSink struct {
	out io.Writer
	n   int64
	sum hash.Hash
	crc hash.Hash32
}

func (s *packSink) Write(b []byte) (int, error) {
	n, err := s.out.Write(b)
	if n != len(b) && err == nil {
		err = io.ErrShortWrite
	}
	if err == nil {
		s.n += int64(n)
		s.sum.Write(b)
		if s.crc != nil {
			s.crc.Write(b)
		}
	}
	return n, err
}

type deltaBase struct {
	id     string
	obj    object
	offset int64
	depth  int
}
type deltaWindow struct {
	bases []deltaBase
	used  int
	opt   packOptions
}

func (w *deltaWindow) add(base deltaBase) {
	n := len(base.obj.data)
	if n < 64 || n > 8<<20 || w.opt.window == 0 || base.depth >= w.opt.depth {
		return
	}
	for len(w.bases) >= w.opt.window || w.used+n > 32<<20 {
		w.used -= len(w.bases[0].obj.data)
		w.bases[0] = deltaBase{}
		w.bases = w.bases[1:]
	}
	w.bases = append(w.bases, base)
	w.used += n
}

// Rank candidates by samples at both ends and across the object. Only
// build a patch for the best candidate, keeping CPU and memory bounded.
func (w *deltaWindow) choose(o object) (deltaBase, []byte) {
	n := len(o.data)
	var best deltaBase
	if n < 64 || n > 8<<20 {
		return best, nil
	}
	score := 0
	for i := len(w.bases) - 1; i >= 0; i-- {
		base := w.bases[i]
		b := base.obj.data
		m := min(n, len(b))
		if o.kind != base.obj.kind || m*2 < max(n, len(b)) {
			continue
		}
		hits := 0
		for j := range 12 {
			k := (m - 16) * j / 11
			if bytes.Equal(b[k:k+16], o.data[k:k+16]) || bytes.Equal(b[len(b)-16-k:len(b)-k], o.data[n-16-k:n-k]) {
				hits++
			}
		}
		if hits > score {
			score = hits
			best = base
		}
		if hits == 12 {
			break
		}
	}
	if score < 2 {
		return deltaBase{}, nil
	}
	patch := makeDelta(best.obj.data, o.data)
	if len(patch)+32 >= n*7/8 {
		return deltaBase{}, nil
	}
	return best, patch
}

// A Git delta consists of two unsigned varints followed by literal and
// copy operations. Copy offsets use four little-endian bytes and sizes
// three. A missing size field means exactly 64 KiB.
func deltaCopy(dst []byte, off, n int) []byte {
	for n > 0 {
		count := min(n, 0xffffff)
		pos := len(dst)
		dst = append(dst, 128)
		size := count
		if size == 65536 {
			size = 0
		}
		bits := uint64(off) | uint64(size)<<32
		for i := 0; i < 7; i++ {
			if byte(bits) != 0 {
				dst[pos] |= 1 << i
				dst = append(dst, byte(bits))
			}
			bits >>= 8
		}
		off += count
		n -= count
	}
	return dst
}
func deltaInsert(dst, b []byte) []byte {
	for len(b) != 0 {
		n := min(127, len(b))
		dst = append(dst, byte(n))
		dst = append(dst, b[:n]...)
		b = b[n:]
	}
	return dst
}
func makeDelta(base, next []byte) []byte {
	out := binary.AppendUvarint(nil, uint64(len(base)))
	out = binary.AppendUvarint(out, uint64(len(next)))
	a, b := len(base), len(next)
	start, end := 0, 0
	for start < min(a, b) && base[start] == next[start] {
		start++
	}
	for end < min(a, b)-start && base[a-1-end] == next[b-1-end] {
		end++
	}
	out = deltaCopy(out, 0, start)
	literal := start
	// Search the interior for unchanged runs when edits are far apart.
	// Sample at most 32768 anchors, and confirm matches byte for byte.
	if min(a, b)-start-end > 1024 {
		index := map[uint64]int{}
		step := max(32, (a-start-end)/32768)
		for i := start; i+16 <= a-end; i += step {
			index[be.Uint64(base[i:])] = i
		}
		for i := start; i+16 <= b-end; {
			j, ok := index[be.Uint64(next[i:])]
			if !ok || !bytes.Equal(base[j:j+16], next[i:i+16]) {
				i++
				continue
			}
			left := 0
			for j > start+left && i > literal+left && next[i-left-1] == base[j-left-1] {
				left++
			}
			n := 16
			for j+n < a-end && i+n < b-end && base[j+n] == next[i+n] {
				n++
			}
			out = deltaInsert(out, next[literal:i-left])
			out = deltaCopy(out, j-left, n+left)
			i += n
			literal = i
		}
	}
	out = deltaInsert(out, next[literal:b-end])
	return deltaCopy(out, a-end, end)
}
func writeEntry(dst io.Writer, o object, base deltaBase, delta []byte, off int64, ofs bool) error {
	return writePrepared(dst, o, base, delta, off, ofs, nil)
}
func writePrepared(dst io.Writer, o object, base deltaBase, delta []byte, off int64, ofs bool, compressed []byte) error {
	var tag byte
	data := o.data
	if delta != nil {
		data = delta
		tag = 7
		if ofs {
			tag = 6
		}
	} else {
		for i, k := range kinds {
			if o.kind == k {
				tag = byte(i)
			}
		}
	}
	if tag == 0 {
		return errPack
	}
	size := len(data)
	b := tag<<4 | byte(size&15)
	var raw [48]byte
	header := raw[:0]
	for size >>= 4; size > 0; size >>= 7 {
		header = append(header, b|128)
		b = byte(size & 127)
	}
	header = append(header, b)
	if tag == 6 {
		if off <= base.offset {
			return errPack
		}
		header = appendDistance(header, uint64(off-base.offset))
	} else if tag == 7 {
		ref, err := hex.DecodeString(base.id)
		if err != nil || len(ref) != 20 && len(ref) != 32 {
			return errPack
		}
		header = append(header, ref...)
	}
	if _, err := dst.Write(header); err != nil {
		return err
	}
	if compressed != nil {
		_, err := dst.Write(compressed)
		return err
	}
	return deflate(dst, nil, data)
}

func appendDistance(dst []byte, n uint64) []byte {
	var b [10]byte
	i := len(b) - 1
	b[i] = byte(n & 127)
	for n >>= 7; n > 0; n >>= 7 {
		i--
		n--
		b[i] = byte(n&127) | 128
	}
	return append(dst, b[i:]...)
}

func packHeader(n int) []byte {
	return be.AppendUint32(be.AppendUint32([]byte("PACK"), 2), uint32(n))
}

// Network senders pass nil for records, so only the compression window
// and the current object need to stay resident as the stream grows.
func (r *repo) writePack(dst io.Writer, ids []string, opt packOptions, records *[]packRecord) ([]byte, error) {
	if uint64(len(ids)) > 1<<32-1 {
		return nil, errors.New("too many packed objects")
	}
	buf := bufio.NewWriterSize(dst, 64<<10)
	sink := &packSink{out: buf, sum: hashFor(r.hashSize())}
	if records != nil {
		sink.crc = crc32.NewIEEE()
	}
	if _, err := sink.Write(packHeader(len(ids))); err != nil {
		return nil, err
	}
	window := deltaWindow{opt: opt}
	workers := opt.threads
	if workers == 0 {
		workers = r.workers("pack", "threads")
	}
	// Delta selection stays in input order. Negative offsets reference a
	// preceding entry in this batch until the writer knows its exact offset.
	type pending struct {
		id    string
		obj   object
		base  deltaBase
		delta []byte
		zip   bytes.Buffer
		off   int64
	}
	batch := make([]pending, 0, workers*2)
	buffered := 0
	flush := func() error {
		if len(batch) > 1 && workers > 1 {
			if e := parallel(len(batch), workers, func(i int) error {
				job := &batch[i]
				raw := job.obj.data
				if job.delta != nil {
					raw = job.delta
				}
				return deflate(&job.zip, nil, raw)
			}); e != nil {
				return e
			}
		}
		resolve := func(off int64) int64 {
			if off < 0 {
				return batch[-1-off].off
			}
			return off
		}
		for i := range batch {
			item := &batch[i]
			item.off = sink.n
			item.base.offset = resolve(item.base.offset)
			if records != nil {
				sink.crc.Reset()
			}
			if e := writePrepared(sink, item.obj, item.base, item.delta, item.off, opt.ofs, item.zip.Bytes()); e != nil {
				return e
			}
			if records != nil {
				*records = append(*records, packRecord{item.id, item.off, sink.crc.Sum32()})
			}
		}
		for i := range window.bases {
			base := &window.bases[i]
			base.offset = resolve(base.offset)
		}
		clear(batch)
		batch = batch[:0]
		buffered = 0
		return nil
	}
	for _, id := range ids {
		obj, e := r.read(id)
		if e != nil {
			return nil, e
		}
		if len(batch) > 0 && buffered+len(obj.data) > 16<<20 {
			if e = flush(); e != nil {
				return nil, e
			}
		}
		base, delta := window.choose(obj)
		depth := 0
		if delta != nil {
			depth = base.depth + 1
		}
		batch = append(batch, pending{id: id, obj: obj, base: base, delta: delta})
		buffered += len(obj.data)
		window.add(deltaBase{id, obj, -int64(len(batch)), depth})
		if len(batch) == cap(batch) || buffered >= 16<<20 || workers == 1 {
			if e = flush(); e != nil {
				return nil, e
			}
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	digest := sink.sum.Sum(nil)
	if _, err := buf.Write(digest); err != nil {
		return nil, err
	}
	if err := buf.Flush(); err != nil {
		return nil, err
	}
	return digest, nil
}
