package vcs

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const tableList = "reftable/tables.list"

var errTable = errors.New("invalid reftable")
var tableFile = regexp.MustCompile("^[0-9a-fA-Fx-]+\\.(ref|log)$")

type refStack struct {
	manifest []byte
	refs     map[string]string
	logs     map[string]logEntry
	logKeys  map[string][]string
	max      uint64
}

func emptyStack() *refStack { return &refStack{refs: map[string]string{}, logs: map[string]logEntry{}} }
func tableMeta(s string) bool {
	s = strings.TrimPrefix(s, "worktree-")
	return s == tableList || strings.HasPrefix(s, "reftable/") && tableFile.MatchString(strings.TrimPrefix(s, "reftable/"))
}
func tableKey(s string) bool { return validRef(strings.TrimPrefix(s, "logs/")) == nil }
func tableReadFile(file string) ([]byte, error) {
	st, e := os.Lstat(file)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Size() > maxObject {
		return nil, errTable
	}
	return os.ReadFile(file)
}
func (r *repo) refStack() (*refStack, error) {
	if r.stack != nil {
		return r.stack, nil
	}
	shared, e := r.readStack(r.commonDir())
	if e != nil {
		return nil, e
	}
	r.sharedTables = shared
	if r.dir == r.commonDir() {
		r.stack = shared
		return shared, nil
	}
	local, e := r.readStack(r.dir)
	if e != nil {
		return nil, e
	}
	r.privateTables = local
	merged := emptyStack()
	for _, s := range []*refStack{shared, local} {
		for name, v := range s.refs {
			if privateRef(name) == (s == local) {
				merged.refs[name] = v
			}
		}
		for key, v := range s.logs {
			ref, _, _ := strings.Cut(key, "\x00")
			if privateRef(ref) == (s == local) {
				merged.logs[key] = v
			}
		}
	}
	r.stack = merged
	return merged, nil
}
func privateRef(name string) bool {
	return name == "HEAD" || strings.HasPrefix(name, "refs/worktree/") || strings.HasPrefix(name, "refs/bisect/") || strings.HasPrefix(name, "refs/rewritten/")
}
func (r *repo) readStack(dir string) (*refStack, error) {
	r = &repo{dir: dir, sha256: r.sha256}
	if st, e := os.Lstat(r.file("reftable")); e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, errTable
	}
	t := emptyStack()
	raw, e := tableReadFile(r.file(tableList))
	if e != nil {
		return nil, e
	}
	t.manifest = raw
	for _, file := range strings.Fields(string(raw)) {
		if !tableFile.MatchString(file) {
			return nil, errTable
		}
		b, e := tableReadFile(r.file("reftable/" + file))
		if e != nil {
			return nil, e
		}
		if e = t.decode(b, r.hashSize()); e != nil {
			return nil, fmt.Errorf("%s: %w", file, e)
		}
	}
	return t, nil
}
func (r *repo) refBytes(name string) ([]byte, error) {
	if !r.tables {
		return os.ReadFile(r.file(name))
	}
	t, e := r.refStack()
	if e != nil {
		return nil, e
	}
	if ref, ok := strings.CutPrefix(name, "logs/"); ok {
		var buf bytes.Buffer
		if t.logKeys == nil {
			t.logKeys = map[string][]string{}
			for _, k := range keys(t.logs) {
				ref, _, _ := strings.Cut(k, "\x00")
				t.logKeys[ref] = append(t.logKeys[ref], k)
			}
		}
		all := t.logKeys[ref]
		for i := len(all) - 1; i >= 0; i-- {
			buf.WriteString(t.logs[all[i]].line())
		}
		if buf.Len() > 0 {
			return buf.Bytes(), nil
		}
	} else if v, ok := t.refs[name]; ok {
		return []byte(v + "\n"), nil
	}
	return nil, os.ErrNotExist
}
func (r *repo) initTable(head string) error {
	if e := os.MkdirAll(r.file("reftable"), 0755); e != nil {
		return e
	}
	if e := write(r.file("HEAD"), "ref: refs/heads/.invalid\n"); e != nil {
		return e
	}
	raw, e := tableEncode(r.hashSize(), 1, 1, map[string]string{"HEAD": "ref: " + head}, nil)
	if e != nil {
		return e
	}
	name := tableName(1, 1, raw)
	if e = atomicFile(filepath.Join(r.file("reftable"), name), raw); e != nil {
		return e
	}
	return write(r.file(tableList), name+"\n")
}
func tableName(lo, hi uint64, b []byte) string {
	return fmt.Sprintf("0x%012x-0x%012x-%08x.ref", lo, hi, crc32.ChecksumIEEE(b))
}
func uint24(b []byte) int          { return int(b[0])<<16 | int(b[1])<<8 | int(b[2]) }
func add24(b []byte, n int) []byte { return append(b, byte(n>>16), byte(n>>8), byte(n)) }

type tableReader struct {
	b   []byte
	bad bool
}

func (c *tableReader) take(n uint64) []byte {
	if n > uint64(len(c.b)) {
		c.bad = true
		return nil
	}
	v := c.b[:n]
	c.b = c.b[n:]
	return v
}
func (c *tableReader) number() uint64 {
	var v uint64
	for i := 0; i < 10 && len(c.b) > 0; i++ {
		x := c.b[0]
		c.b = c.b[1:]
		if v > ^uint64(0)>>7 {
			break
		}
		v = v<<7 | uint64(x&127)
		if x < 128 {
			return v
		}
		if v == ^uint64(0) {
			break
		}
		v++
	}
	c.bad = true
	return 0
}
func (c *tableReader) str() string { return string(c.take(c.number())) }
func (t *refStack) decode(raw []byte, width int) error {
	if len(raw) < 92 || string(raw[:4]) != "REFT" {
		return errTable
	}
	hdr := 24
	switch raw[4] {
	case 1:
		if width != 20 {
			return errTable
		}
	case 2:
		hdr = 28
		if width == 20 && string(raw[24:28]) != "sha1" || width == 32 && string(raw[24:28]) != "s256" {
			return errTable
		}
	default:
		return errTable
	}
	end := len(raw) - hdr - 44
	if end < hdr || !bytes.Equal(raw[:hdr], raw[end:end+hdr]) || crc32.ChecksumIEEE(raw[end:len(raw)-4]) != be.Uint32(raw[len(raw)-4:]) {
		return errTable
	}
	align := uint24(raw[5:8])
	lo, hi := be.Uint64(raw[8:]), be.Uint64(raw[16:])
	if hi < lo || hi < t.max {
		return errTable
	}
	t.max = hi
	trailer := raw[end+hdr:]
	logOff := be.Uint64(trailer[24:])
	if logOff > uint64(end) {
		return errTable
	}
	for pos := hdr; pos < end && raw[pos] == 'r'; {
		if end-pos < 4 {
			return errTable
		}
		n := uint24(raw[pos+1:])
		bias := 0
		if pos == hdr {
			bias = hdr
		}
		size := n - bias
		if size < 4 || size > end-pos {
			return errTable
		}
		if e := t.block(raw[pos+4:pos+size], bias+4, false, width, lo, hi); e != nil {
			return e
		}
		pos += size
		if pos < end && align > 0 && raw[pos] == 0 {
			pos += (align - pos%align) % align
		}
	}
	pos := int(logOff)
	if pos == 0 {
		pos = hdr
	}
	for pos < end && raw[pos] == 'g' {
		if end-pos < 4 {
			return errTable
		}
		size := uint24(raw[pos+1:])
		bias := 0
		if pos == hdr {
			bias = hdr
		}
		size -= 4 + bias
		if size < 5 {
			return errTable
		}
		src := bytes.NewReader(raw[pos+4 : end])
		z, e := zlib.NewReader(src)
		if e != nil {
			return errTable
		}
		data, e := io.ReadAll(io.LimitReader(z, int64(size)+1))
		z.Close()
		if e != nil || len(data) != size {
			return errTable
		}
		if e = t.block(data, bias+4, true, width, lo, hi); e != nil {
			return e
		}
		pos = end - src.Len()
	}
	return nil
}
func (t *refStack) block(data []byte, bias int, log bool, width int, lo, hi uint64) error {
	if len(data) < 5 {
		return errTable
	}
	n := int(be.Uint16(data[len(data)-2:]))
	end := len(data) - 2 - 3*n
	if n == 0 || end <= 0 {
		return errTable
	}
	restart := data[end : len(data)-2]
	if uint24(restart) != bias {
		return errTable
	}
	rd := tableReader{b: data[:end]}
	prev := ""
	for len(rd.b) > 0 {
		at := end - len(rd.b) + bias
		prefix, info := rd.number(), rd.number()
		if len(restart) > 0 {
			p := uint24(restart)
			if p < at || p == at && prefix != 0 {
				return errTable
			}
			if p == at {
				restart = restart[3:]
			}
		}
		suffix := rd.take(info >> 3)
		if rd.bad || prefix > uint64(len(prev)) {
			return errTable
		}
		k := prev[:prefix] + string(suffix)
		if k <= prev {
			return errTable
		}
		prev = k
		tag := info & 7
		if !log {
			if !validTableRef(k) || rd.number() > hi-lo {
				return errTable
			}
			switch tag {
			case 0:
				delete(t.refs, k)
			case 1, 2:
				t.refs[k] = hex.EncodeToString(rd.take(uint64(width)))
				if tag == 2 {
					rd.take(uint64(width))
				}
			case 3:
				target := rd.str()
				if validRef(target) != nil {
					return errTable
				}
				t.refs[k] = "ref: " + target
			default:
				return errTable
			}
		} else {
			if len(k) < 10 || k[len(k)-9] != 0 || !validTableRef(k[:len(k)-9]) {
				return errTable
			}
			if tag == 0 {
				delete(t.logs, k)
				continue
			}
			if tag != 1 {
				return errTable
			}
			old, next := hex.EncodeToString(rd.take(uint64(width))), hex.EncodeToString(rd.take(uint64(width)))
			name, email, stamp := rd.str(), rd.str(), rd.number()
			tz := rd.take(2)
			msg := strings.TrimSuffix(rd.str(), "\n")
			if rd.bad || strings.ContainsAny(name+email+msg, "\r\n\x00") {
				return errTable
			}
			offset := int(int16(be.Uint16(tz)))
			sign := "+"
			if offset < 0 {
				sign = "-"
				offset = -offset
			}
			who := fmt.Sprintf("%s <%s> %d %s%02d%02d", name, email, stamp, sign, offset/60, offset%60)
			t.logs[k] = logEntry{old, next, who, msg, int64(stamp)}
		}
		if rd.bad {
			return errTable
		}
	}
	if len(restart) != 0 {
		return errTable
	}
	return nil
}
func validTableRef(k string) bool {
	return validRef(k) == nil || k != "" && strings.Trim(k, "_ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}
