package vcs

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

const git85 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz!#$%&()*+-;<=>?@^_`{|}~"
const lengths = "_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func binaryPatch(w io.Writer, a, b []byte) error {
	fmt.Fprintln(w, "GIT binary patch")
	for _, data := range [][]byte{b, a} {
		fmt.Fprintln(w, "literal", len(data))
		var buf bytes.Buffer
		z := zlib.NewWriter(&buf)
		if _, e := z.Write(data); e != nil {
			return e
		}
		if e := z.Close(); e != nil {
			return e
		}
		for buf.Len() > 0 {
			raw := buf.Next(52)
			s := []byte{lengths[len(raw)]}
			for len(raw) > 0 {
				var p [4]byte
				var enc [5]byte
				n := copy(p[:], raw)
				raw = raw[n:]
				v := binary.BigEndian.Uint32(p[:])
				for j := 4; j >= 0; j-- {
					enc[j] = git85[v%85]
					v /= 85
				}
				s = append(s, enc[:]...)
			}
			if _, e := fmt.Fprintln(w, string(s)); e != nil {
				return e
			}
		}
		fmt.Fprintln(w)
	}
	return nil
}

type binaryPart struct {
	delta bool
	raw   []byte
}

func decode85(raw []string, size int) ([]byte, error) {
	bad := errors.New("invalid binary patch")
	if size < 0 || size > maxObject {
		return nil, bad
	}
	var buf bytes.Buffer
	for _, s := range raw {
		s = strings.TrimRight(s, "\r\n")
		if len(s) < 2 {
			return nil, bad
		}
		n := strings.IndexByte(lengths, s[0])
		if n < 1 || len(s) != 1+5*((n+3)/4) {
			return nil, bad
		}
		for s = s[1:]; len(s) > 0; s = s[5:] {
			var v uint64
			for j := 0; j < 5; j++ {
				digit := strings.IndexByte(git85, s[j])
				if digit < 0 {
					return nil, bad
				}
				v = v*85 + uint64(digit)
			}
			if v > 0xffffffff {
				return nil, bad
			}
			var p [4]byte
			binary.BigEndian.PutUint32(p[:], uint32(v))
			buf.Write(p[:min(n, 4)])
			n -= 4
		}
	}
	z, e := zlib.NewReader(&buf)
	if e != nil {
		return nil, bad
	}
	defer z.Close()
	data, e := io.ReadAll(io.LimitReader(z, int64(size)+1))
	if e != nil || len(data) != size || buf.Len() != 0 {
		return nil, bad
	}
	return data, nil
}
