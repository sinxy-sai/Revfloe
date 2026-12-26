package vcs

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Every revision shares most bytes with its predecessor. The final metric
// reports the actual encoded stream length separately from input throughput.
func benchRepo(b *testing.B) (*repo, []string) {
	b.Helper()
	r, err := initRepo(b.TempDir(), "main", true, false)
	if err != nil {
		b.Fatal(err)
	}
	rnd := rand.New(rand.NewSource(2026))
	var ids []string
	data := make([]byte, 128<<10)
	rnd.Read(data)
	for i := 0; i < 64; i++ {
		rnd.Read(data[1024*i : 1024*i+512])
		id, err := r.put(object{"blob", data})
		if err != nil {
			b.Fatal(err)
		}
		ids = append(ids, id)
	}
	b.SetBytes(int64(len(ids) * len(data)))
	b.ReportAllocs()
	return r, ids
}

type byteCount int64

func (n *byteCount) Write(p []byte) (int, error) { *n += byteCount(len(p)); return len(p), nil }
func BenchmarkPackWrite(b *testing.B)            { benchWrite(b, standardPack()) }
func BenchmarkPackWriteFull(b *testing.B)        { benchWrite(b, packOptions{}) }
func benchWrite(b *testing.B, opt packOptions) {
	r, ids := benchRepo(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var n byteCount
		_, err := r.writePack(&n, ids, opt, nil)
		if err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(float64(n), "pack-B")
	}
}
func BenchmarkPackReceive(b *testing.B) {
	r, ids := benchRepo(b)
	var wire bytes.Buffer
	_, err := r.writePack(&wire, ids, packOptions{}, nil)
	pack := wire.Bytes()
	if err != nil {
		b.Fatal(err)
	}
	root := b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst, err := initRepo(filepath.Join(root, fmt.Sprint(i)), "main", true, false)
		if err != nil {
			b.Fatal(err)
		}
		if err = dst.unpack(pack); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkPackedLookup(b *testing.B) { benchLookup(b, false) }
func BenchmarkPackedCold(b *testing.B)   { benchLookup(b, true) }
func benchLookup(b *testing.B, cold bool) {
	r, ids := benchRepo(b)
	var wire bytes.Buffer
	_, err := r.writePack(&wire, ids, packOptions{}, nil)
	pack := wire.Bytes()
	if err != nil {
		b.Fatal(err)
	}
	dst, err := initRepo(b.TempDir(), "main", true, false)
	if err != nil {
		b.Fatal(err)
	}
	cmd := exec.Command("git", "index-pack", "--stdin")
	cmd.Dir = dst.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	cmd.Stdin = bytes.NewReader(pack)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("%v %s", err, out)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if cold {
			dst.clearPacks()
		}
		for _, id := range ids {
			if _, err := dst.read(id); err != nil {
				b.Fatal(err)
			}
		}
	}
}
func BenchmarkPackUnrelated(b *testing.B) {
	r, err := initRepo(b.TempDir(), "main", true, false)
	if err != nil {
		b.Fatal(err)
	}
	rnd := rand.New(rand.NewSource(2026))
	var ids []string
	buf := make([]byte, 128<<10)
	for i := 0; i < 64; i++ {
		rnd.Read(buf)
		id, err := r.put(object{"blob", buf})
		if err != nil {
			b.Fatal(err)
		}
		ids = append(ids, id)
	}
	b.SetBytes(int64(len(ids) * len(buf)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.writePack(io.Discard, ids, standardPack(), nil); err != nil {
			b.Fatal(err)
		}
	}
}
