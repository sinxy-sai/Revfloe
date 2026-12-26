package vcs

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func lab(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_ATTR_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("GIT_INDEX_VERSION", "")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, ".gitconfig"))
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("GIT_AUTHOR_NAME", "Test Author")
	t.Setenv("GIT_AUTHOR_EMAIL", "author@example.org")
	t.Setenv("GIT_COMMITTER_NAME", "Test Author")
	t.Setenv("GIT_COMMITTER_EMAIL", "author@example.org")
	return dir
}

func runAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	var b bytes.Buffer
	if err := Run(append([]string{"-C", dir}, args...), &b); err != nil {
		t.Fatalf("revfloe %v: %v\n%s", args, err, b.String())
	}
	return strings.TrimSuffix(b.String(), "\n")
}
func reject(t *testing.T, dir string, args ...string) {
	t.Helper()
	var b bytes.Buffer
	if err := Run(append([]string{"-C", dir}, args...), &b); err == nil {
		t.Fatalf("unexpected success: %v, %s", args, b.String())
	}
}
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git required for interoperability test")
	}
	cmd := exec.Command("git", append([]string{"-c", "core.autocrlf=false", "-c", "core.quotePath=false", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, stderr.String(), err)
	}
	return strings.TrimSuffix(string(out), "\n")
}
func save(t *testing.T, dir, name, data string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}
func contents(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func equal(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
func recordFile(t *testing.T, dir, name, data string) string {
	t.Helper()
	save(t, dir, name, data)
	runAt(t, dir, "add", name)
	runAt(t, dir, "commit", "-m", "write "+name)
	return runAt(t, dir, "rev-parse", "HEAD")
}
func TestIndexAndObjects(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--git", "-b", "main")
	equal(t, runAt(t, dir, "status", "-s"), "")
	save(t, dir, "z", "hello\n")
	save(t, dir, "src/a", "nested\n")
	save(t, dir, "src.txt", "test")
	save(t, dir, "文件", "中文\n")
	equal(t, runAt(t, dir, "hash-object", "z"), "ce013625030ba8dba906f756967f9e9ca394464a")
	runAt(t, dir, "add", "z", "src", "文件", "src.txt")
	equal(t, runAt(t, dir, "ls-files"), "src.txt\nsrc/a\nz\n文件")
	raw := []byte(contents(t, dir, ".git/index"))
	sum := sha1.Sum(raw[:len(raw)-20])
	if !bytes.Equal(sum[:], raw[len(raw)-20:]) {
		t.Fatal("invalid checksum")
	}
	equal(t, runAt(t, dir, "ls-files", "--stage"), git(t, dir, "ls-files", "--stage"))
	runAt(t, dir, "commit", "-m", "first")
	git(t, dir, "fsck", "--strict")
	equal(t, git(t, dir, "write-tree"), git(t, dir, "rev-parse", "HEAD^{tree}"))
	equal(t, runAt(t, dir, "ls-tree", "HEAD"), git(t, dir, "ls-tree", "HEAD"))
	equal(t, runAt(t, dir, "cat-file", "-t", "HEAD"), "commit")
	equal(t, runAt(t, dir, "cat-file", "-p", "HEAD:src/a"), "nested")
	equal(t, runAt(t, dir, "status", "--short"), "")
	equal(t, git(t, dir, "status", "--porcelain"), "")
	first := git(t, dir, "rev-parse", "HEAD")
	save(t, dir, "src/a", "updated\n")
	equal(t, runAt(t, dir, "diff", "--name-only"), "src/a")
	git(t, dir, "add", "src/a")
	git(t, dir, "commit", "-m", "made by git")
	equal(t, runAt(t, dir, "rev-parse", "HEAD~1"), first)
	equal(t, runAt(t, dir, "show", "HEAD:src/a"), "updated")
	runAt(t, dir, "tag", "-a", "v1", "-m", "first release")
	equal(t, git(t, dir, "rev-parse", "v1^{}"), runAt(t, dir, "rev-parse", "HEAD"))
	git(t, dir, "fsck", "--strict")
}

func TestWorktreeSafety(t *testing.T) {
	tmp := lab(t)
	dir := filepath.Join(tmp, "project")
	runAt(t, tmp, "init", "project", "-b", "main")
	runAt(t, dir, "status")
	save(t, dir, ".gitignore", "*.tmp\nout/\n")
	save(t, dir, "out/generated", "generated")
	save(t, dir, "ignored.tmp", "ignored")
	save(t, dir, "keep", "keep")
	runAt(t, dir, "add", ".")
	equal(t, runAt(t, dir, "ls-files"), ".gitignore\nkeep")
	reject(t, dir, "add", ".revfloe/HEAD")
	runAt(t, dir, "commit", "-m", "base")
	save(t, tmp, "project-backup/keep", "outside")
	for _, cmd := range []string{"add", "rm"} {
		reject(t, dir, cmd, "../project-backup/keep")
	}
	equal(t, contents(t, tmp, "project-backup/keep"), "outside")
	reject(t, dir, "branch", "../bad")
	reject(t, dir, "tag", "bad..name")
	runAt(t, dir, "switch", "-c", "topic")
	recordFile(t, dir, "new", "tracked")
	runAt(t, dir, "switch", "main")
	save(t, dir, "new", "untracked")
	reject(t, dir, "switch", "topic")
	equal(t, contents(t, dir, "new"), "untracked")
	if err := os.Remove(filepath.Join(dir, "new")); err != nil {
		t.Fatal(err)
	}
	save(t, dir, "keep", "dirty")
	reject(t, dir, "switch", "topic")
	reject(t, dir, "rm", "keep")
	equal(t, contents(t, dir, "keep"), "dirty")
	equal(t, runAt(t, dir, "branch", "--show-current"), "main")
	before := contents(t, dir, ".revfloe/index")
	reject(t, dir, "add", "keep", "missing")
	equal(t, contents(t, dir, ".revfloe/index"), before)
	save(t, dir, ".revfloe/index.lock", "held")
	reject(t, dir, "add", "keep")
	equal(t, contents(t, dir, ".revfloe/index.lock"), "held")
	equal(t, contents(t, dir, ".revfloe/index"), before)
	save(t, dir, ".revfloe/index", before[:len(before)-1]+"x")
	reject(t, dir, "ls-files")
}

func TestPlatformPaths(t *testing.T) {
	tmp := lab(t)
	dir := filepath.Join(tmp, "Revfloe")
	runAt(t, tmp, "init", dir)
	save(t, dir, "Docs/ReadMe.txt", "hi")
	if runtime.GOOS == "windows" {
		alias := filepath.Join(tmp, "revfloe")
		runAt(t, filepath.Join(alias, "docs"), "add", "README.TXT")
		runAt(t, dir, "add", "DOCS/readme.txt", "Docs/ReadMe.txt")
		equal(t, runAt(t, dir, "ls-files"), "Docs/ReadMe.txt")
		runAt(t, dir, "commit", "-m", "Windows paths")
		equal(t, runAt(t, alias, "status", "-s"), "")
		runAt(t, dir, "rm", filepath.Join(alias, "docs", "readme.txt"))
		equal(t, runAt(t, dir, "ls-files"), "")
	} else if !exists(filepath.Join(dir, "Docs", "readme.txt")) {
		save(t, dir, "Docs/readme.txt", "lower")
		runAt(t, dir, "add", ".")
		equal(t, runAt(t, dir, "ls-files"), "Docs/ReadMe.txt\nDocs/readme.txt")
	}
}

func TestMergeAndAbort(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--git", "-b", "main")
	first := recordFile(t, dir, "story", "a\nb\n")
	runAt(t, dir, "switch", "-c", "topic")
	theirs := recordFile(t, dir, "story", "a\nB\n")
	runAt(t, dir, "switch", "main")
	ours := recordFile(t, dir, "story", "A\nb\n")
	equal(t, runAt(t, dir, "merge-base", "topic", "main"), first)
	reject(t, dir, "merge", "--ff-only", "topic")
	runAt(t, dir, "merge", "topic")
	equal(t, contents(t, dir, "story"), "A\nB\n")
	equal(t, runAt(t, dir, "rev-parse", "HEAD^1"), ours)
	equal(t, runAt(t, dir, "rev-parse", "HEAD^2"), theirs)
	runAt(t, dir, "switch", "-c", "other")
	recordFile(t, dir, "story", "theirs\n")
	runAt(t, dir, "switch", "main")
	recordFile(t, dir, "story", "ours\n")
	reject(t, dir, "merge", "other")
	equal(t, runAt(t, dir, "status", "-s"), "UU story")
	equal(t, runAt(t, dir, "ls-files", "-s"), git(t, dir, "ls-files", "-s"))
	reject(t, dir, "commit", "-m", "unresolved")
	runAt(t, dir, "merge", "--abort")
	equal(t, contents(t, dir, "story"), "ours\n")
	reject(t, dir, "merge", "other")
	recordFile(t, dir, "story", "resolved\n")
	equal(t, runAt(t, dir, "rev-parse", "HEAD^2"), runAt(t, dir, "rev-parse", "other"))
	git(t, dir, "fsck", "--strict")
}

func TestTwoClonesAndPackedGit(t *testing.T) {
	tmp := lab(t)
	remote := filepath.Join(tmp, "upstream.git")
	git(t, tmp, "init", "--bare", "-b", "main", remote)
	runAt(t, tmp, "clone", remote, "alice")
	a, b := filepath.Join(tmp, "alice"), filepath.Join(tmp, "bob")
	first := recordFile(t, a, "shared", "base\n")
	runAt(t, a, "push", "-u", "origin", "main")
	runAt(t, tmp, "clone", "--git", remote, "bob")
	equal(t, git(t, b, "rev-parse", "HEAD"), first)
	second := recordFile(t, a, "a", "Alice\n")
	runAt(t, a, "push")
	recordFile(t, b, "b", "Bob\n")
	reject(t, b, "push")
	runAt(t, b, "fetch")
	equal(t, runAt(t, b, "rev-parse", "origin/main"), second)
	if exists(filepath.Join(b, "a")) {
		t.Fatal("fetch modified worktree")
	}
	reject(t, b, "pull", "--ff-only")
	runAt(t, b, "pull")
	runAt(t, b, "push")
	runAt(t, a, "pull", "--ff-only")
	equal(t, contents(t, a, "b"), "Bob\n")
	git(t, remote, "fsck", "--strict")
	git(t, b, "fsck", "--strict")
	for i := range 8 {
		save(t, b, "many", strings.Repeat("shared text\n", 600)+fmt.Sprint(i))
		git(t, b, "add", "many")
		git(t, b, "commit", "-m", fmt.Sprint(i))
	}
	git(t, b, "push", "origin", "main")
	git(t, remote, "gc", "--prune=now")
	runAt(t, tmp, "clone", remote, "packed")
	p := filepath.Join(tmp, "packed")
	equal(t, contents(t, p, "many"), contents(t, b, "many"))
	equal(t, runAt(t, p, "rev-parse", "HEAD"), git(t, remote, "rev-parse", "HEAD"))
	runAt(t, p, "fsck")
	git(t, p, "--git-dir=.revfloe", "fsck", "--strict")
}
