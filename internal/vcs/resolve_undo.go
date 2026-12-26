package vcs

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"strconv"
)

// Git's REUC extension keeps stages 1/2/3 after a conflict is resolved.
// The three octal modes precede the IDs of the non-empty stages.
func readResolveUndo(data []byte) (map[string][]record, error) {
	result := map[string][]record{}
	bad := errors.New("invalid resolve-undo extension")
	for len(data) > 0 {
		name, rest, ok := bytes.Cut(data, []byte{0})
		path := string(name)
		if !ok || safeName(path) != nil || result[path] != nil {
			return nil, bad
		}
		var modes [3]uint32
		for i := range modes {
			token, tail, ok := bytes.Cut(rest, []byte{0})
			mode, err := strconv.ParseUint(string(token), 8, 32)
			if !ok || err != nil {
				return nil, bad
			}
			modes[i] = uint32(mode)
			rest = tail
		}
		for i, mode := range modes {
			if mode == 0 {
				continue
			}
			if len(rest) < sha1.Size {
				return nil, bad
			}
			item := record{entry: entry{mode, hex.EncodeToString(rest[:sha1.Size])}, stage: i + 1}
			if checkRecord(item) != nil {
				return nil, bad
			}
			result[path] = append(result[path], item)
			rest = rest[sha1.Size:]
		}
		if result[path] == nil {
			return nil, bad
		}
		data = rest
	}
	return result, nil
}
func (idx *index) appendResolveUndo(data []byte) []byte {
	if len(idx.undo) == 0 {
		return data
	}
	data = append(data, "REUC"...)
	sizeAt := len(data)
	data = be.AppendUint32(data, 0)
	for _, name := range keys(idx.undo) {
		list := idx.undo[name]
		data = append(data, name...)
		data = append(data, 0)
		var modes [3]uint32
		for _, item := range list {
			modes[item.stage-1] = item.mode
		}
		for _, mode := range modes {
			data = strconv.AppendUint(data, uint64(mode), 8)
			data = append(data, 0)
		}
		for _, item := range list {
			id, _ := hex.DecodeString(item.id)
			data = append(data, id...)
		}
	}
	be.PutUint32(data[sizeAt:], uint32(len(data)-sizeAt-4))
	return data
}

func (idx *index) resolve(name string) {
	if list := idx.entries[name]; len(list) > 0 && list[0].stage != 0 {
		if idx.undo == nil {
			idx.undo = map[string][]record{}
		}
		idx.undo[name] = list
	}
	delete(idx.entries, name)
}
func conflictCode(list []record) string {
	mask := 0
	for _, item := range list {
		mask |= 1 << (item.stage - 1)
	}
	return [...]string{"", "DD", "AU", "UD", "UA", "DU", "AA", "UU"}[mask]
}
