package vcs

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

const maxPackBytes int64 = 64 << 30
const maxPackObjects = 8 << 20

type countedFile struct {
	file *os.File
	n    int64
}

func (c *countedFile) Write(b []byte) (int, error) {
	n, err := c.file.Write(b)
	c.n += int64(n)
	return n, err
}

type pendingDelta struct {
	index int
	base  int64
	ref   string
}

type incomingPack struct {
	file    *os.File
	records []packRecord
	ids     map[string]int64
	offsets map[int64]bool
	decoder packDecoder
	pending []pendingDelta
}

func (p *incomingPack) remember(i int, o object, depth int) error {
	id := o.oid(p.decoder.width)
	if p.ids[id] != 0 {
		return errors.New("duplicate object in pack")
	}
	off := p.records[i].offset
	p.records[i].id = id
	p.ids[id] = off
	p.offsets[off] = true
	p.decoder.cache.add(packKey{p.file.Name(), off}, o, depth)
	return nil
}

// OFS deltas normally resolve immediately. REF deltas can precede their
// bases. Only their metadata is deferred; the bytes stay in the spool.
func (p *incomingPack) resolve(d pendingDelta, entry *packEntry) (bool, error) {
	off := d.base
	if d.ref != "" {
		off = p.ids[d.ref]
	}
	if !p.offsets[off] {
		return false, nil
	}
	base, depth, err := p.decoder.at(off, 1)
	if err != nil {
		return false, err
	}
	if entry == nil {
		e, err := p.decoder.entry(p.records[d.index].offset)
		if err != nil {
			return false, err
		}
		entry = &e
	}
	obj, err := applyDelta(base, entry.data)
	if err != nil {
		return false, err
	}
	return true, p.remember(d.index, obj, depth+1)
}

// Compute CRCs sequentially over the exact compressed entry boundaries.
// The bufio.Reader may have read ahead while parsing a zlib stream.
func (p *incomingPack) checksums(end int64) ([]byte, error) {
	sum := hashFor(p.decoder.width)
	crc := crc32.NewIEEE()
	dst := io.MultiWriter(sum, crc)
	src := bufio.NewReaderSize(io.NewSectionReader(p.file, 0, end), 64<<10)
	if _, err := io.CopyN(sum, src, 12); err != nil {
		return nil, err
	}
	buf := make([]byte, 64<<10)
	for i := range p.records {
		stop := end
		if i+1 < len(p.records) {
			stop = p.records[i+1].offset
		}
		length := stop - p.records[i].offset
		if length <= 0 {
			return nil, errPack
		}
		crc.Reset()
		n, err := io.CopyBuffer(dst, io.LimitReader(src, length), buf)
		if err != nil || n != length {
			return nil, errPack
		}
		p.records[i].crc = crc.Sum32()
	}
	return sum.Sum(nil), nil
}

// Make thin packs self-contained by appending missing local bases, then
// replace the count and trailer. Never put a thin pack in objects/pack.
func (p *incomingPack) finishDeltas(r *repo, end int64, digest []byte) ([]byte, error) {
	initial := len(p.records)
	for len(p.pending) > 0 {
		unresolved := p.pending[:0]
		for _, d := range p.pending {
			ok, err := p.resolve(d, nil)
			if err != nil {
				return nil, err
			}
			if !ok {
				unresolved = append(unresolved, d)
			}
		}
		progress := len(unresolved) < len(p.pending)
		p.pending = unresolved
		if progress {
			continue
		}
		for _, d := range unresolved {
			if d.ref == "" || p.ids[d.ref] != 0 {
				continue
			}
			found, err := r.hasObject(d.ref)
			if err != nil {
				return nil, err
			}
			if !found {
				continue
			}
			obj, err := r.read(d.ref)
			if err != nil {
				return nil, err
			}
			if _, err = p.file.Seek(end, io.SeekStart); err != nil {
				return nil, err
			}
			if err = writeEntry(p.file, obj, deltaBase{}, nil, end, false); err != nil {
				return nil, err
			}
			p.records = append(p.records, packRecord{offset: end})
			if err = p.remember(len(p.records)-1, obj, 0); err != nil {
				return nil, err
			}
			end, err = p.file.Seek(0, io.SeekCurrent)
			if err != nil {
				return nil, err
			}
			if end > maxPackBytes || len(p.records) > maxPackObjects {
				return nil, errPack
			}
			progress = true
		}
		if !progress {
			return nil, errors.New("missing or cyclic pack delta base")
		}
	}
	if len(p.records) == initial {
		return digest, nil
	}
	if _, err := p.file.WriteAt(packHeader(len(p.records)), 0); err != nil {
		return nil, err
	}
	digest, err := p.checksums(end)
	if err != nil {
		return nil, err
	}
	if _, err = p.file.WriteAt(digest, end); err != nil {
		return nil, err
	}
	return digest, nil
}

func (r *repo) readPack(reader io.Reader) (string, error) {
	return r.consumePack(reader, true)
}

// HTTP, files and side-band streams have a definite end. A stateful
// receive-pack client may keep stdin open while waiting for our report.
// In that one case the verified pack trailer terminates the request.
func (r *repo) consumePack(reader io.Reader, requireEOF bool) (string, error) {
	f, err := r.tempPack()
	if err != nil {
		return "", err
	}
	defer discardTemp(f)
	dst := &countedFile{file: f}
	src := bufio.NewReaderSize(io.TeeReader(io.LimitReader(reader, maxPackBytes+1), dst), 64<<10)
	pos := func() int64 { return dst.n - int64(src.Buffered()) }
	var header [12]byte
	if _, err = io.ReadFull(src, header[:]); err != nil {
		return "", fmt.Errorf("%w: header: %w", errPack, err)
	}
	if !validPackHeader(header[:]) {
		return "", errPack
	}
	n := be.Uint32(header[8:])
	if n > maxPackObjects {
		return "", errors.New("pack object count limit exceeded")
	}
	p := incomingPack{file: f, ids: map[string]int64{}, offsets: map[int64]bool{}}
	p.decoder = packDecoder{width: r.hashSize(), file: f, cache: newPackCache(), lookup: func(raw []byte) int64 { return p.ids[hex.EncodeToString(raw)] }}
	for i := 0; i < int(n); i++ {
		start := pos()
		entry, err := readPackEntry(src, start, r.hashSize())
		if err != nil {
			return "", fmt.Errorf("pack entry %d at %d: %w", i, start, err)
		}
		p.records = append(p.records, packRecord{offset: start})
		if entry.kind != "" {
			if err = p.remember(i, entry.object, 0); err != nil {
				return "", err
			}
		} else {
			d := pendingDelta{i, entry.byOffset, entry.byID}
			ok, err := p.resolve(d, &entry)
			if err != nil {
				return "", err
			}
			if !ok {
				p.pending = append(p.pending, d)
			}
		}
	}
	end := pos()
	trailer := make([]byte, r.hashSize())
	if _, err = io.ReadFull(src, trailer[:]); err != nil {
		return "", fmt.Errorf("%w: trailer: %w", errPack, err)
	}
	if requireEOF {
		if _, err = src.ReadByte(); err != io.EOF {
			return "", errors.New("trailing data or incomplete pack stream")
		}
	}
	if src.Buffered() != 0 || dst.n > maxPackBytes {
		return "", errors.New("trailing data or incomplete pack stream")
	}
	digest, err := p.checksums(end)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(trailer[:], digest) {
		return "", errors.New("pack checksum mismatch")
	}
	digest, err = p.finishDeltas(r, end, digest)
	if err != nil {
		return "", err
	}
	return r.installPack(f, p.records, digest, false)
}
