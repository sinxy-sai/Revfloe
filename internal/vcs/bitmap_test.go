package vcs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReachabilityBitmaps(t *testing.T) {
	for _, algo := range []string{"sha1", "sha256"} {
		for _, kind := range []string{"pack", "multi"} {
			t.Run(algo+"/"+kind, func(t *testing.T) {
				d := acceleratorRepo(t, algo)
				args := []string{"repack", "-adb"}
				if kind == "multi" {
					args = []string{"multi-pack-index", "write", "--bitmap"}
				}
				runAt(t, d, args...)
				runAt(t, d, "bitmap", "verify")
				git(t, d, "rev-list", "--test-bitmap", "HEAD")
				for _, rev := range []string{"HEAD", "another", "HEAD~2"} {
					for _, opts := range [][]string{{"--count"}, {"--count", "--objects"}} {
						a := append(append([]string{"rev-list", "--use-bitmap-index"}, opts...), rev)
						equal(t, runAt(t, d, a...), git(t, d, a...))
					}
				}
				runAt(t, d, "rev-list", "--test-bitmap", "HEAD")
				git(t, d, args...)
				runAt(t, d, "bitmap", "verify")
				runAt(t, d, "rev-list", "--test-bitmap", "HEAD")
				files, e := filepath.Glob(filepath.Join(d, ".git", "objects", "pack", "*.bitmap"))
				if e != nil || len(files) == 0 {
					t.Fatal(files, e)
				}
				for _, p := range files {
					if e = os.Chmod(p, 0644); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(p, []byte("BITM"), 0644); e != nil {
						t.Fatal(e)
					}
				}
				reject(t, d, "bitmap", "verify")
				equal(t, runAt(t, d, "rev-list", "--count", "--use-bitmap-index", "HEAD"), "3")
			})
		}
	}
}
func TestReachabilityRuns(t *testing.T) {
	b := bitset{0, 0, 0, ^uint64(0), ^uint64(0), 5, 0, 1, 8}
	n := len(b)*64 - 41
	wire := b.encode(nil, n)
	data := wire
	got, e := readBits(&data, n)
	if e != nil || len(data) > 0 || !slices.Equal(got, b) {
		t.Fatal(got, e)
	}
	for i := range wire {
		src := wire[:i]
		if _, e = readBits(&src, n); e == nil {
			t.Fatalf("accepted %d bytes", i)
		}
	}
}
