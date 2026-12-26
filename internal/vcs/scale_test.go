package vcs

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReftableBlockIndexes(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "--ref-format=reftable", "--object-format=sha256", "-b", "main")
	tip := recordFile(t, d, "one", "content")
	r := testRepo(t, d)
	err := r.mutate("bulk references", func() error {
		for i := range 2200 {
			name := fmt.Sprintf("refs/heads/topic-%05d", i)
			if e := r.setMeta(name, []byte(tip+"\n")); e != nil {
				return e
			}
			line := r.zero() + " " + tip + " Author <author@example.org> 1000000000 +0000\tbranch\n"
			if e := r.setMeta("logs/"+name, []byte(line)); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	runAt(t, d, "refs", "optimize")
	equal(t, runAt(t, d, "rev-parse", "topic-02199"), tip)
	equal(t, runAt(t, d, "reflog", "--format=%H", "topic-02199"), tip)
	if hasTables(t) {
		for _, branch := range []string{"topic-00000", "topic-01190", "topic-02199"} {
			equal(t, git(t, d, "rev-parse", branch), tip)
			equal(t, git(t, d, "reflog", "--format=%H", branch), tip)
		}
		git(t, d, "pack-refs", "--all")
		git(t, d, "fsck", "--strict")
		equal(t, runAt(t, d, "rev-parse", "topic-01116"), tip)
	}
}

func TestGraphAppendAndOctopus(t *testing.T) {
	_, d := projectFixture(t)
	runAt(t, d, "commit-graph", "write", "--reachable")
	first := runAt(t, d, "rev-parse", "HEAD")
	second := recordFile(t, d, "two", "two")
	third := recordFile(t, d, "three", "three")
	tree := git(t, d, "rev-parse", "HEAD^{tree}")
	t.Setenv("GIT_COMMITTER_DATE", "1000000000 +0000")
	merge := git(t, d, "commit-tree", tree, "-p", first, "-p", second, "-p", third, "-m", "three parents")
	git(t, d, "update-ref", "HEAD", merge)
	runAt(t, d, "commit-graph", "write", "--reachable", "--append")
	git(t, d, "commit-graph", "verify")
	runAt(t, d, "commit-graph", "verify")
	equal(t, runAt(t, d, "rev-list", "--count", "HEAD"), "4")
	git(t, d, "commit-graph", "write", "--reachable", "--changed-paths")
	runAt(t, d, "commit-graph", "verify")
	path := filepath.Join(d, ".git", graphPath)
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	runAt(t, d, "commit-graph", "write", "--reachable")
	if st, e := os.Stat(path); e != nil || runtime.GOOS == "windows" && st.Mode().Perm()&0200 != 0 {
		t.Fatal("lost read-only graph attributes", e)
	}
	git(t, d, "commit-graph", "verify")
	old := contents(t, d, filepath.Join(".git", graphPath))
	save(t, d, filepath.Join(".git", graphPath+".lock"), "busy")
	reject(t, d, "commit-graph", "write")
	b, e := os.ReadFile(path)
	if e != nil || string(b) != old {
		t.Fatal("changed busy graph", e)
	}
}

// Reproducible immutable history keeps filesystem setup out of the timing.
// Include checksum verification by reopening accelerators for each query.
func BenchmarkHistoryIndexes(b *testing.B) {
	r, e := initRepo(b.TempDir(), "main", true, false)
	if e != nil {
		b.Fatal(e)
	}
	tree, e := r.put(object{"tree", nil})
	if e != nil {
		b.Fatal(e)
	}
	id := ""
	parent := ""
	for i := 0; i < 1500; i++ {
		raw := fmt.Sprintf("tree %s\n%sauthor Bench <a@example.org> %d +0000\ncommitter Bench <a@example.org> %d +0000\n\n%d\n", tree, parent, 1600000000+i, 1600000000+i, i)
		id, e = r.put(object{"commit", []byte(raw)})
		if e != nil {
			b.Fatal(e)
		}
		parent = "parent " + id + "\n"
	}
	if e = write(r.file("refs/heads/main"), id+"\n"); e != nil {
		b.Fatal(e)
	}
	if e = r.maintenance("repack", options{"-a": "", "-d": "", "-b": ""}, io.Discard); e != nil {
		b.Fatal(e)
	}
	if e = r.writeGraph(nil); e != nil {
		b.Fatal(e)
	}
	for _, mode := range []string{"objects", "graph", "bitmap"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				view := *r
				view.graph = nil
				view.graphChecked = mode == "objects"
				view.clearPacks()
				opt := options{"--count": ""}
				if mode == "bitmap" {
					opt["--use-bitmap-index"] = ""
				}
				var out strings.Builder
				if e := view.historyCommand("rev-list", []string{"HEAD"}, opt, &out); e != nil || out.String() != "1500\n" {
					b.Fatal(e, out.String())
				}
			}
		})
	}
}
