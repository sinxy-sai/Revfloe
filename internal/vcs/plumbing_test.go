package vcs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitInput(t *testing.T, dir, data string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Stdin = strings.NewReader(data)
	b, e := c.Output()
	if e != nil {
		t.Fatalf("git %v: %v %s", args, e, e.(*exec.ExitError).Stderr)
	}
	return string(b)
}
func compareCommands(t *testing.T, d string, cmds ...string) {
	t.Helper()
	for _, s := range cmds {
		a := strings.Fields(s)
		t.Log(s)
		equal(t, runAt(t, d, a...), git(t, d, a...))
	}
}
func TestGitPlumbing(t *testing.T) {
	_, d := projectFixture(t)
	tree := git(t, d, "write-tree")
	old := git(t, d, "rev-parse", "HEAD")
	equal(t, runAt(t, d, "write-tree"), tree)
	withInput(t, git(t, d, "ls-tree", "HEAD")+"\n", func() { equal(t, runAt(t, d, "mktree"), tree) })
	t.Setenv("GIT_AUTHOR_DATE", "1700000000 +0800")
	t.Setenv("GIT_COMMITTER_DATE", "1700000000 +0800")
	next := runAt(t, d, "commit-tree", tree, "-p", old, "-m", "second")
	equal(t, next, git(t, d, "commit-tree", tree, "-p", old, "-m", "second"))
	runAt(t, d, "update-ref", "-m", "message", "HEAD", next, old)
	reject(t, d, "update-ref", "HEAD", old, old)
	equal(t, git(t, d, "rev-parse", "HEAD"), next)
	withInput(t, "start\ncreate refs/heads/side "+old+"\nverify refs/heads/main "+old+"\ncommit\n", func() { reject(t, d, "update-ref", "--stdin") })
	reject(t, d, "show-ref", "--verify", "refs/heads/side")
	withInput(t, "create refs/heads/side "+old+"\ncreate refs/testing/custom "+tree+"\n", func() { runAt(t, d, "update-ref", "--stdin") })
	runAt(t, d, "symbolic-ref", "refs/remotes/x/HEAD", "refs/heads/side")
	compareCommands(t, d, "symbolic-ref --short HEAD", "symbolic-ref refs/remotes/x/HEAD", "for-each-ref", "for-each-ref --sort=-committerdate --format=%(refname)%00%(objectname)%00%(subject)%00%(committerdate:unix)%00%(symref) refs/heads", "show-ref --verify -s refs/heads/main", "rev-parse --verify HEAD^{tree}", "rev-parse --short HEAD", "name-rev --name-only main")
	runAt(t, d, "symbolic-ref", "-d", "refs/remotes/x/HEAD")
	runAt(t, d, "update-ref", "-d", "refs/testing/custom")
	raw := "object " + old + "\ntype commit\ntag sample\ntagger Test <test@example.org> 1700000000 +0000\n\nmsg\n"
	withInput(t, raw, func() { equal(t, runAt(t, d, "mktag"), strings.TrimSpace(gitInput(t, d, raw, "mktag"))) })
	runAt(t, d, "read-tree", "--empty")
	equal(t, git(t, d, "ls-files"), "")
	runAt(t, d, "read-tree", "HEAD")
	equal(t, git(t, d, "write-tree"), tree)
	runAt(t, d, "replace", next, old)
	compareCommands(t, d, "replace", "cat-file -p HEAD")
	equal(t, runAt(t, d, "--no-replace-objects", "cat-file", "-p", "HEAD"), git(t, d, "--no-replace-objects", "cat-file", "-p", "HEAD"))
	runAt(t, d, "replace", "-d", next)
	git(t, d, "fsck", "--strict")
}
func TestMachineInterop(t *testing.T) {
	_, d := projectFixture(t)
	recordFile(t, d, "binary", "a\x00b")
	compareCommands(t, d, "status --porcelain=v2 --branch -z", "rev-parse --is-inside-work-tree --is-bare-repository --show-prefix", "ls-tree -rz HEAD", "log -z --format=%H%x00%an%x00%s", "cherry -v HEAD~", "diff-tree --no-commit-id -r HEAD~ HEAD", "merge-tree --write-tree HEAD~ HEAD")
	for _, mode := range []string{"--batch", "--batch-check", "--batch-check=%(objectname) %(objectsize) %(rest)", "--batch-command"} {
		in := "HEAD\nHEAD:binary\nHEAD^{tree}\nnot-there\n"
		if mode == "--batch-command" {
			in = "info HEAD\ncontents HEAD:binary\n"
		}
		withInput(t, in, func() {
			equal(t, runAt(t, d, "cat-file", mode), strings.TrimSuffix(gitInput(t, d, in, "cat-file", mode), "\n"))
		})
	}
	withInput(t, "test", func() {
		equal(t, runAt(t, d, "hash-object", "--stdin"), strings.TrimSpace(gitInput(t, d, "test", "hash-object", "--stdin")))
	})
	runAt(t, d, "mv", "root", "moved name")
	save(t, d, "moved name", "unstaged\n")
	save(t, d, "new", "abc")
	runAt(t, d, "add", "new")
	save(t, d, "dir/extra", "x")
	if e := os.Remove(filepath.Join(d, "binary")); e != nil {
		t.Fatal(e)
	}
	compareCommands(t, d, "status --porcelain=v2 --branch -z", "status --porcelain=v2 -uall", "status -z -uall", "diff-index --cached --name-status -z HEAD", "diff-files --name-only -z", "diff-files --raw")
	for _, p := range []string{"a", "b", "c"} {
		save(t, d, p, p+"\n")
	}
	save(t, d, "a", "b\n")
	compareCommands(t, d, "merge-file -p a b c")
}
func TestGitLoosePack(t *testing.T) {
	dir, d := projectFixture(t)
	pack := gitInput(t, d, "HEAD\n", "pack-objects", "--stdout", "--revs")
	dst := filepath.Join(dir, "tmp")
	runAt(t, dir, "init", "--bare", dst)
	withInput(t, pack, func() { runAt(t, dst, "unpack-objects") })
	id := git(t, d, "rev-parse", "HEAD")
	if !exists(testRepo(t, dst).objectPath(id)) {
		t.Fatal("missing loose commit")
	}
	gitInput(t, dst, pack, "index-pack", "--stdin")
	runAt(t, dst, "prune-packed", "-n")
	runAt(t, dst, "prune-packed")
	if exists(testRepo(t, dst).objectPath(id)) {
		t.Fatal("duplicate loose object")
	}
	equal(t, git(t, dst, "cat-file", "-t", id), "commit")
}
