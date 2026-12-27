package vcs

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func compareGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	want := git(t, dir, args...)
	if got := runAt(t, dir, args...); got != want {
		t.Fatalf("%v\nRevfloe %q\nGit %q", args, got, want)
	}
}

func TestIndexVersionsAndFlags(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	for _, p := range []string{"a/" + strings.Repeat("x", 140), "b/文档", "b/文件", "normal", "omit", "quiet"} {
		save(t, d, p, p+"\n")
	}
	git(t, d, "add", ".")
	git(t, d, "update-index", "--index-version=4")
	equal(t, runAt(t, d, "update-index", "--show-index-version"), "4")
	compareGit(t, d, "ls-files", "-s", "-z")
	save(t, d, "b/文档", "changed\n")
	runAt(t, d, "add", "b/文档")
	equal(t, runAt(t, d, "update-index", "--show-index-version"), "4")
	compareGit(t, d, "ls-files", "-s")
	tree := git(t, d, "write-tree")
	runAt(t, d, "commit", "-m", "v4")
	equal(t, git(t, d, "rev-parse", "HEAD^{tree}"), tree)
	runAt(t, d, "update-index", "--index-version=2")
	equal(t, runAt(t, d, "update-index", "--show-index-version"), "2")
	git(t, d, "update-index", "--skip-worktree", "omit")
	git(t, d, "update-index", "--assume-unchanged", "quiet")
	save(t, d, "later", "later\n")
	git(t, d, "add", "-N", "later")
	equal(t, runAt(t, d, "update-index", "--show-index-version"), "3")
	save(t, d, "omit", "hidden")
	save(t, d, "quiet", "hidden")
	save(t, d, "normal", "new\n")
	runAt(t, d, "add", "normal")
	compareGit(t, d, "ls-files", "-v")
	compareGit(t, d, "status", "--short")
	runAt(t, d, "commit", "-m", "keep flags")
	equal(t, git(t, d, "ls-tree", "--name-only", "HEAD", "later"), "")
	equal(t, git(t, d, "show", "HEAD:omit"), "omit")
	equal(t, git(t, d, "show", "HEAD:quiet"), "quiet")
	runAt(t, d, "update-index", "--no-skip-worktree", "omit")
	runAt(t, d, "update-index", "--no-assume-unchanged", "quiet")
	compareGit(t, d, "status", "--short")
	runAt(t, d, "update-index", "--chmod=+x", "normal")
	if !strings.HasPrefix(git(t, d, "ls-files", "-s", "normal"), "100755 ") {
		t.Fatal("wrong executable mode")
	}
	save(t, d, "also", "another")
	runAt(t, d, "add", "-N", "also")
	compareGit(t, d, "ls-files", "-s")
	compareGit(t, d, "status", "--short")
	runAt(t, d, "add", "also")
	equal(t, git(t, d, "show", ":also"), "another")
	git(t, d, "fsck", "--strict")
}

func TestIndexRecheckUnmaskedFiles(t *testing.T) {
	_, src := projectFixture(t)
	file := filepath.Join(src, "root")
	stamp := time.Unix(1700000000, 0)
	for _, flag := range []string{"assume-unchanged", "skip-worktree"} {
		save(t, src, "root", "base\n")
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		git(t, src, "add", "root")
		runAt(t, src, "update-index", "--"+flag, "root")
		save(t, src, "root", "edit\n")
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		runAt(t, src, "update-index", "--no-"+flag, "root")
		r, err := openRepo(src, false)
		if err != nil {
			t.Fatal(err)
		}
		idx, err := r.readIndex()
		if err != nil {
			t.Fatal(err)
		}
		if idx.normal("root").stat[2] != 0 || idx.normal("root").stat[9] != 0 {
			t.Fatal("stale timestamp or size retained")
		}
		equal(t, git(t, src, "status", "--short"), " M root")
		equal(t, runAt(t, src, "status", "--short"), " M root")
	}
}

func TestGitSplitIndex(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	for n := 0; n < 72; n++ {
		save(t, d, fmt.Sprintf("file%02d", n), "old")
	}
	git(t, d, "add", ".")
	git(t, d, "commit", "-qm", "base")
	git(t, d, "update-index", "--index-version=4")
	git(t, d, "update-index", "--split-index")
	git(t, d, "rm", "-q", "file02", "file68")
	save(t, d, "file65", "changed")
	save(t, d, "another", "inserted")
	git(t, d, "add", ".")
	if !strings.Contains(contents(t, d, ".git/index"), "link") {
		t.Fatal("no split index")
	}
	compareGit(t, d, "ls-files", "-s")
	save(t, d, "file70", "local")
	runAt(t, d, "add", "file70")
	if !strings.Contains(contents(t, d, ".git/index"), "link") {
		t.Fatal("lost split index during update")
	}
	compareGit(t, d, "ls-files", "-s")
	runAt(t, d, "update-index", "--no-split-index")
	if strings.Contains(contents(t, d, ".git/index"), "link") {
		t.Fatal("failed to materialize split index")
	}
	compareGit(t, d, "ls-files", "-s")
	runAt(t, d, "commit", "-m", "standalone")
	equal(t, git(t, d, "show", "HEAD:file65"), "changed")
	equal(t, git(t, d, "show", "HEAD:file70"), "local")
	equal(t, git(t, d, "ls-tree", "--name-only", "HEAD", "file68"), "")
	git(t, d, "fsck", "--strict")
}

func TestGitSparseIndex(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	for _, p := range []string{"keep/f", "hide/sub/g", "hide/h"} {
		save(t, d, p, p)
	}
	git(t, d, "add", ".")
	git(t, d, "commit", "-qm", "base")
	git(t, d, "switch", "-c", "topic")
	save(t, d, "keep/added", "visible")
	save(t, d, "hide/added", "hidden")
	save(t, d, "newdir/added", "hidden")
	git(t, d, "add", ".")
	git(t, d, "commit", "-qm", "more files")
	git(t, d, "switch", "main")
	git(t, d, "sparse-checkout", "set", "--cone", "--sparse-index", "keep")
	if !strings.Contains(contents(t, d, ".git/index"), "sdir") {
		t.Fatal("missing sparse index fixture")
	}
	compareGit(t, d, "ls-files", "-v")
	equal(t, runAt(t, d, "status", "-s"), "")
	runAt(t, d, "switch", "topic")
	equal(t, contents(t, d, "keep/added"), "visible")
	for _, p := range []string{"hide/added", "newdir/added"} {
		if exists(filepath.Join(d, p)) {
			t.Fatalf("materialized sparse path %s", p)
		}
		equal(t, runAt(t, d, "ls-files", "-v", p), "S "+p)
	}
	compareGit(t, d, "ls-files", "-v")
	runAt(t, d, "switch", "main")
	save(t, d, "hide/new", "untracked")
	reject(t, d, "add", "hide/new")
	save(t, d, "keep/f", "new")
	runAt(t, d, "add", ".")
	reject(t, d, "add", "hide/h")
	compareGit(t, d, "ls-files", "-s")
	equal(t, runAt(t, d, "ls-files", "hide/new"), "")
	runAt(t, d, "commit", "-m", "sparse")
	equal(t, git(t, d, "show", "HEAD:hide/sub/g"), "hide/sub/g")
	equal(t, git(t, d, "show", "HEAD:keep/f"), "new")
	git(t, d, "fsck", "--strict")
}

func TestIndexIntegrity(t *testing.T) {
	for _, n := range []int{0, 1, 127, 128, 129, 255, 16383, 16512, 999999} {
		b := appendPrefix(nil, n)
		v, read, err := readPrefix(b, n)
		if err != nil || v != n || read != len(b) {
			t.Fatal(n, v, read, err)
		}
	}
	if _, _, err := readPrefix([]byte{0x80}, 1000); err == nil {
		t.Fatal("truncated prefix accepted")
	}
	e := entry{0100644, strings.Repeat("a", 40)}
	idx := index{version: 4, entries: map[string][]record{"a": {{entry: e}}}, extra: []byte("TEST\x00\x00\x00\x02ok")}
	buf, err := idx.encode()
	if err != nil {
		t.Fatal(err)
	}
	parts, err := parseIndex(buf, false, false)
	if err != nil || !bytes.Equal(parts.extra, idx.extra) {
		t.Fatal("optional extension", err)
	}
	for _, pos := range []int{12 + 62, bytes.Index(buf, []byte("TEST")), len(buf) - 21, len(buf) - 1} {
		bad := bytes.Clone(buf)
		switch pos {
		case 12 + 62:
			bad[pos] = 1
		case len(buf) - 21:
			bad[pos-2] = 127
		case len(buf) - 1:
			bad[pos] ^= 1
		default:
			bad[pos] = 'x'
		}
		if pos != len(buf)-1 {
			sum := sha1.Sum(bad[:len(bad)-sha1.Size])
			copy(bad[len(bad)-sha1.Size:], sum[:])
		}
		if _, err := parseIndex(bad, false, false); err == nil {
			t.Fatalf("accepted invalid index at %d", pos)
		}
	}
	clear(buf[len(buf)-sha1.Size:])
	if _, err := parseIndex(buf, false, false); err == nil {
		t.Fatal("zero digest accepted")
	}
	if _, err := parseIndex(buf, false, true); err != nil {
		t.Fatal(err)
	}
	idx.entries["a"] = []record{{entry: e, stage: 2}, {entry: e, stage: 2}}
	if _, err := idx.encode(); err == nil {
		t.Fatal("duplicate stage accepted")
	}
	if _, _, err := splitBitmap(make([]byte, 20), 4); err == nil {
		t.Fatal("accepted empty bitmap header")
	}
}

func TestResolveUndoAndBinaryMerge(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	save(t, d, ".gitattributes", "*.bin binary\n")
	save(t, d, "asset.bin", "a\nb\n")
	runAt(t, d, "add", ".")
	runAt(t, d, "commit", "-m", "base")
	runAt(t, d, "switch", "-c", "other")
	recordFile(t, d, "asset.bin", "a\ntheirs\n")
	recordFile(t, d, "both", "theirs\n")
	runAt(t, d, "switch", "main")
	recordFile(t, d, "asset.bin", "ours\nb\n")
	recordFile(t, d, "both", "ours\n")
	reject(t, d, "merge", "other")
	equal(t, contents(t, d, "asset.bin"), "ours\nb\n")
	equal(t, runAt(t, d, "status", "-s"), "UU asset.bin\nAA both")
	compareGit(t, d, "status", "--short")
	compareGit(t, d, "ls-files", "--unmerged")
	stages := git(t, d, "ls-files", "-u")
	git(t, d, "add", "both")
	runAt(t, d, "add", "asset.bin")
	equal(t, git(t, d, "ls-files", "--resolve-undo"), stages)
	compareGit(t, d, "ls-files", "--resolve-undo")
	runAt(t, d, "update-index", "--index-version=4")
	equal(t, git(t, d, "ls-files", "--resolve-undo"), stages)
	git(t, d, "checkout", "-m", "--", "both")
	compareGit(t, d, "ls-files", "-u")
	if runAt(t, d, "ls-files", "-u", "both") == "" {
		t.Fatal("Git could not reconstruct conflict")
	}
	git(t, d, "fsck", "--strict")
}

func TestIndexSettingsAndProtection(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	runAt(t, d, "config", "index.version", "4")
	save(t, d, "file", "content")
	runAt(t, d, "add", ".")
	equal(t, runAt(t, d, "update-index", "--show-index-version"), "4")
	original := contents(t, d, ".git/index")
	damaged := []byte(original)
	clear(damaged[len(damaged)-sha1.Size:])
	save(t, d, ".git/index", string(damaged))
	reject(t, d, "add", "file")
	equal(t, contents(t, d, ".git/index"), string(damaged))
	runAt(t, d, "config", "index.skipHash", "true")
	equal(t, runAt(t, d, "ls-files"), "file")
	runAt(t, d, "update-index", "--index-version=2")
	equal(t, runAt(t, d, "update-index", "--show-index-version"), "2")
	compareGit(t, d, "ls-files", "-s")
	before := contents(t, d, ".git/index")
	reject(t, d, "update-index", "--index-version=5")
	reject(t, d, "update-index", "--assume-unchanged", "file", "missing")
	equal(t, contents(t, d, ".git/index"), before)
}
