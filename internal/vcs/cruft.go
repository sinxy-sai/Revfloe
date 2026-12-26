package vcs

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Cruft pack times are big-endian seconds in index order. Validate both
// checksums before using them to decide when an object may be removed.
const mtimesHeader = "MTME\x00\x00\x00\x01\x00\x00\x00\x01"

func (p *packIndex) times() ([]byte, os.FileInfo, error) {
	path := strings.TrimSuffix(p.path, ".pack") + ".mtimes"
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() || st.Size() != int64(52+4*p.n) {
		return nil, nil, fmt.Errorf("invalid cruft metadata: %s", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	if len(b) != 52+4*p.n || string(b[:12]) != mtimesHeader {
		return nil, nil, errPack
	}
	n := len(b)
	digest := sha1.Sum(b[:n-20])
	if !bytes.Equal(digest[:], b[n-20:]) || !bytes.Equal(b[n-40:n-20], p.data[len(p.data)-40:len(p.data)-20]) {
		return nil, nil, errors.New("cruft timestamps checksum mismatch")
	}
	return b[12 : n-40], st, nil
}
func (r *repo) storeCruft(ids []string, ages map[string]int64, opt packOptions) (string, error) {
	if len(ids) == 0 {
		return "", nil
	}
	// ids have the same lexicographic order as the generated .idx.
	times := append(make([]byte, 0, 52+4*len(ids)), mtimesHeader...)
	for _, id := range ids {
		stamp := ages[id]
		if stamp < 0 || stamp > 1<<32-1 {
			return "", errors.New("object time outside Git cruft format")
		}
		times = be.AppendUint32(times, uint32(stamp))
	}
	name, err := r.storePack(r, ids, opt)
	if err != nil {
		return "", err
	}
	digest, err := hex.DecodeString(strings.TrimPrefix(name, "pack-"))
	if err != nil {
		return "", err
	}
	times = append(times, digest...)
	sum := sha1.Sum(times)
	times = append(times, sum[:]...)
	path := r.file("objects/pack/" + name + ".mtimes")
	if prev, err := os.ReadFile(path); err == nil && bytes.Equal(prev, times) {
		return name, nil
	}
	if err := atomicFile(path, times); err != nil {
		return "", err
	}
	return name, nil
}
