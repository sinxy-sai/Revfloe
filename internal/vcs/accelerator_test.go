package vcs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func acceleratorRepo(t *testing.T, algo string) string {
	t.Helper()
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main", "--object-format="+algo)
	recordFile(t, d, "x", strings.Repeat("common\n", 512))
	runAt(t, d, "repack", "-d")
	recordFile(t, d, "x", strings.Repeat("common\n", 512)+"second\n")
	runAt(t, d, "branch", "another")
	recordFile(t, d, "y", "3")
	runAt(t, d, "repack", "-d")
	return d
}
func TestChunkIndexes(t *testing.T) {
	for _, algo := range []string{"sha1", "sha256"} {
		t.Run(algo, func(t *testing.T) {
			d := acceleratorRepo(t, algo)
			for _, cmd := range []string{"commit-graph", "multi-pack-index"} {
				flags := []string{cmd, "write"}
				if cmd == "commit-graph" {
					flags = append(flags, "--reachable")
				}
				runAt(t, d, flags...)
				runAt(t, d, cmd, "verify")
				git(t, d, cmd, "verify")
				git(t, d, flags...)
				runAt(t, d, cmd, "verify")
			}
			runAt(t, d, "fsck", "--full")
			equal(t, runAt(t, d, "merge-base", "HEAD", "another"), git(t, d, "merge-base", "HEAD", "another"))
			for _, file := range []string{graphPath, midxPath} {
				p := filepath.Join(".git", file)
				original := contents(t, d, p)
				if err := os.Chmod(filepath.Join(d, p), 0644); err != nil {
					t.Fatal(err)
				}
				bad := []byte(original)
				bad[len(bad)-1] ^= 1
				save(t, d, p, string(bad))
				reject(t, d, "fsck", "--full")
				equal(t, runAt(t, d, "rev-list", "--count", "HEAD"), "3")
				if file == midxPath {
					reject(t, d, "gc")
				}
				save(t, d, p, original)
			}
			runAt(t, d, "multi-pack-index", "expire")
			runAt(t, d, "multi-pack-index", "repack")
			git(t, d, "multi-pack-index", "verify")
			runAt(t, d, "fsck", "--full")
			git(t, d, "fsck", "--strict")
		})
	}
}
