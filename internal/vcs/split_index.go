package vcs

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/bits"
	"os"
	"sort"
)

// Each EWAH running-length word describes a fill followed by literals.
// Decode only set bits, bounded by the actual shared entry count.
func splitBitmap(data []byte, limit int) (map[int]bool, []byte, error) {
	bad := errors.New("invalid split-index bitmap")
	if len(data) < 12 {
		return nil, nil, bad
	}
	size, n := uint64(be.Uint32(data)), uint64(be.Uint32(data[4:]))
	if size > uint64(limit) || n == 0 || n > uint64((len(data)-12)/8) {
		return nil, nil, bad
	}
	words := data[8 : 8+n*8]
	last := int(be.Uint32(data[8+n*8:]))
	if last < 0 || last >= int(n) {
		return nil, nil, bad
	}
	set := map[int]bool{}
	var at uint64
	lastRun := -1
	for pos := 0; pos < int(n); {
		lastRun = pos
		run := be.Uint64(words[8*pos:])
		pos++
		fill := (run >> 1) & 0xffffffff
		literals := run >> 33
		if literals > n-uint64(pos) || at+64*(fill+literals) > ((size+63)/64)*64 {
			return nil, nil, bad
		}
		end := at + fill*64
		if run&1 != 0 {
			if end > size {
				return nil, nil, bad
			}
			for i := at; i < end; i++ {
				set[int(i)] = true
			}
		}
		at = end
		for j := 0; j < int(literals); j++ {
			word := be.Uint64(words[pos*8:])
			for word != 0 {
				bit := at + uint64(bits.TrailingZeros64(word))
				if bit >= size {
					return nil, nil, bad
				}
				set[int(bit)] = true
				word &= word - 1
			}
			pos++
			at += 64
		}
	}
	if at < size || lastRun != last {
		return nil, nil, bad
	}
	return set, data[12+8*n:], nil
}

// A modified split index is published as a standalone index. Shared files
// belong to Git and may still be referenced by another index or process.
func (r *repo) mergeShared(link []byte, local []namedRecord) ([]namedRecord, error) {
	var base []namedRecord
	id := hex.EncodeToString(link[:r.hashSize()])
	if !isZero(id) {
		shared, err := os.ReadFile(r.file("sharedindex." + id))
		if err != nil {
			return nil, err
		}
		if len(shared) < r.hashSize() || !bytes.Equal(shared[len(shared)-r.hashSize():], link[:r.hashSize()]) {
			return nil, errors.New("shared index identity mismatch")
		}
		parts, err := parseIndexSize(shared, false, false, r.hashSize())
		if err != nil {
			return nil, err
		}
		if parts.link != nil || parts.sparse {
			return nil, errors.New("invalid nested shared index")
		}
		base = parts.records
	}
	if len(link) == r.hashSize() && len(base) == 0 {
		return local, nil
	}
	deleted, rest, err := splitBitmap(link[r.hashSize():], len(base))
	if err != nil {
		return nil, err
	}
	replaced, tail, err := splitBitmap(rest, len(base))
	if err != nil || len(tail) != 0 {
		return nil, errors.New("invalid split-index replacements")
	}
	result := make([]namedRecord, 0, len(base)+len(local))
	for i, item := range base {
		if replaced[i] {
			if deleted[i] || len(local) == 0 || local[0].name != "" && local[0].name != item.name {
				return nil, errors.New("invalid shared replacement")
			}
			item.record = local[0].record
			local = local[1:]
		}
		if !deleted[i] {
			result = append(result, item)
		}
	}
	result = append(result, local...)
	sort.Slice(result, func(i, j int) bool {
		if result[i].name == result[j].name {
			return result[i].stage < result[j].stage
		}
		return result[i].name < result[j].name
	})
	return result, nil
}
