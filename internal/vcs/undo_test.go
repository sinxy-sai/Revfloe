package vcs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreDeletedDirectory(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "-b", "main")
	name := "nested/folder/file"
	recordFile(t, dir, name, "preserved")
	for _, item := range []string{name, "nested/folder", "nested"} {
		if err := os.Remove(filepath.Join(dir, item)); err != nil {
			t.Fatal(err)
		}
	}
	runAt(t, dir, "restore", name)
	equal(t, contents(t, dir, name), "preserved")
	save(t, dir, name, "index")
	runAt(t, dir, "add", name)
	save(t, dir, name, "disk")
	reject(t, dir, "rm", "--cached", name)
	equal(t, runAt(t, dir, "status", "--short"), "MM "+name)
	equal(t, contents(t, dir, name), "disk")
}

func TestRestoreReset(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--git", "-b", "main")
	first := recordFile(t, dir, "dir/story", "v1")
	second := recordFile(t, dir, "dir/story", "v2")
	save(t, dir, "dir/story", "staged")
	runAt(t, dir, "add", ".")
	save(t, dir, "dir/story", "edited")
	reject(t, dir, "restore", "dir/story", "missing")
	equal(t, contents(t, dir, "dir/story"), "edited")
	runAt(t, dir, "restore", "dir")
	equal(t, contents(t, dir, "dir/story"), "staged")
	runAt(t, dir, "restore", "--staged", "dir/story")
	equal(t, contents(t, dir, "dir/story"), "staged")
	equal(t, git(t, dir, "status", "--porcelain"), " M dir/story")
	runAt(t, dir, "restore", "--source", "HEAD~1", "--staged", "--worktree", ".")
	equal(t, contents(t, dir, "dir/story"), "v1")
	equal(t, git(t, dir, "status", "--porcelain"), "M  dir/story")
	runAt(t, dir, "reset", "--hard")
	runAt(t, dir, "reset", "--soft", "HEAD^")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), first)
	equal(t, runAt(t, dir, "rev-parse", "ORIG_HEAD"), second)
	equal(t, runAt(t, dir, "status", "-s"), "M  dir/story")
	runAt(t, dir, "reset")
	equal(t, runAt(t, dir, "status", "-s"), " M dir/story")
	runAt(t, dir, "reset", "--hard", "ORIG_HEAD")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), second)
	equal(t, runAt(t, dir, "status", "-s"), "")
	third := recordFile(t, dir, "other", "tracked")
	runAt(t, dir, "reset", "--hard", second)
	save(t, dir, "other", "untracked")
	reject(t, dir, "reset", "--hard", third)
	equal(t, contents(t, dir, "other"), "untracked")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), second)
	save(t, dir, ".git/refs/heads/main.lock", "locked")
	before := contents(t, dir, ".git/index")
	for _, mode := range []string{"--hard", "--mixed", "--soft"} {
		reject(t, dir, "reset", mode, first)
		equal(t, contents(t, dir, ".git/index"), before)
		equal(t, contents(t, dir, "dir/story"), "v2")
		equal(t, runAt(t, dir, "rev-parse", "HEAD"), second)
	}
	equal(t, contents(t, dir, ".git/refs/heads/main.lock"), "locked")
	if err := os.Remove(filepath.Join(dir, ".git/refs/heads/main.lock")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "fsck", "--strict")
}

func TestReplay(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--git", "-b", "main")
	first := recordFile(t, dir, "base", "base")
	runAt(t, dir, "switch", "-c", "topic")
	change := recordFile(t, dir, "one", "1")
	feature := recordFile(t, dir, "two", "2")
	runAt(t, dir, "switch", "main")
	t.Setenv("GIT_AUTHOR_NAME", "Second Author")
	main := recordFile(t, dir, "upstream", "main")
	runAt(t, dir, "switch", "topic")
	runAt(t, dir, "rebase", "main")
	equal(t, runAt(t, dir, "rev-parse", "HEAD~2"), main)
	equal(t, runAt(t, dir, "rev-parse", "ORIG_HEAD"), feature)
	equal(t, git(t, dir, "log", "-1", "--format=%an"), "Test Author")
	equal(t, contents(t, dir, "one"), "1")
	equal(t, contents(t, dir, "two"), "2")
	reject(t, dir, "push", "origin", "topic")
	runAt(t, dir, "switch", "main")
	runAt(t, dir, "cherry-pick", change)
	equal(t, contents(t, dir, "one"), "1")
	runAt(t, dir, "revert", "HEAD")
	if exists(filepath.Join(dir, "one")) {
		t.Fatal("revert did not remove file")
	}
	equal(t, runAt(t, dir, "rev-parse", "HEAD~3"), first)
	runAt(t, dir, "switch", "-c", "conflict")
	other := recordFile(t, dir, "base", "other")
	runAt(t, dir, "switch", "main")
	head := recordFile(t, dir, "base", "local")
	reject(t, dir, "rebase", other)
	equal(t, runAt(t, dir, "status", "-s"), "UU base")
	equal(t, runAt(t, dir, "rev-parse", "main"), head)
	equal(t, runAt(t, dir, "rev-parse", "REBASE_HEAD"), head)
	runAt(t, dir, "rebase", "--abort")
	reject(t, dir, "cherry-pick", other)
	equal(t, runAt(t, dir, "status", "-s"), "UU base")
	equal(t, runAt(t, dir, "rev-parse", "CHERRY_PICK_HEAD"), other)
	runAt(t, dir, "cherry-pick", "--abort")
	equal(t, contents(t, dir, "base"), "local")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), head)
	equal(t, runAt(t, dir, "status", "-s"), "")
	git(t, dir, "fsck", "--strict")
}

func TestSettingsAndLineEndings(t *testing.T) {
	dir := lab(t)
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(key, "")
	}
	runAt(t, dir, "init", "--git", "-b", "main")
	runAt(t, dir, "config", "user.name", "A Developer")
	runAt(t, dir, "config", "user.email", "dev@example.org")
	equal(t, runAt(t, dir, "config", "user.name"), "A Developer")
	reject(t, dir, "config", "user.name", "evil\n[alias]")
	recordFile(t, dir, "file", "abc\n")
	save(t, dir, "file", "abc\r\n")
	equal(t, runAt(t, dir, "status", "-s"), " M file")
	// The Git for Windows installer commonly sets this at the system level.
	system := t.TempDir()
	save(t, system, "gitconfig", "[core]\n\tautocrlf = true\n")
	t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(system, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
	equal(t, runAt(t, dir, "status", "-s"), "")
	runAt(t, dir, "config", "core.autocrlf", "input")
	equal(t, runAt(t, dir, "status", "-s"), "")
	recordFile(t, dir, "binary", "a\x00\r\n")
	equal(t, runAt(t, dir, "show", "HEAD:binary"), "a\x00\r")
	save(t, dir, "binary", "a\x00\n")
	equal(t, runAt(t, dir, "status", "-s"), " M binary")
	recordFile(t, dir, "other", "new\r\n")
	equal(t, runAt(t, dir, "show", "HEAD:other"), "new")
	body := runAt(t, dir, "cat-file", "-p", "HEAD")
	if !strings.Contains(body, "author A Developer <dev@example.org>") {
		t.Fatal(body)
	}
	runAt(t, dir, "config", "core.autocrlf", "false")
	equal(t, runAt(t, dir, "diff", "--name-only"), "binary\nfile\nother")
}

func TestDefaultBranchAndCheckedOutPush(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--bare", "central")
	runAt(t, dir, "init", "--git", "-b", "main", "writer")
	a := filepath.Join(dir, "writer")
	runAt(t, a, "remote", "add", "origin", "../central")
	first := recordFile(t, a, "tracked", "one")
	runAt(t, a, "push")
	runAt(t, dir, "clone", "central", "reader")
	b := filepath.Join(dir, "reader")
	equal(t, runAt(t, b, "rev-parse", "HEAD"), first)
	runAt(t, b, "remote", "add", "work", "../writer/.git")
	recordFile(t, b, "tracked", "two")
	reject(t, b, "push", "work", "main")
	equal(t, runAt(t, a, "rev-parse", "HEAD"), first)
	equal(t, contents(t, a, "tracked"), "one")
	if err := os.Remove(filepath.Join(a, "tracked")); err != nil {
		t.Fatal(err)
	}
	runAt(t, a, "restore", "tracked")
	equal(t, contents(t, a, "tracked"), "one")
}
