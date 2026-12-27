package vcs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pairedRepo(t *testing.T) string {
	t.Helper()
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	return d
}
func TestLocalEditingInterop(t *testing.T) {
	d := pairedRepo(t)
	id := recordFile(t, d, "a", "first\n")
	runAt(t, d, "branch", "before")
	runAt(t, d, "branch", "origin/topic")
	git(t, d, "update-ref", "refs/remotes/origin/topic", id)
	runAt(t, d, "branch", "-r", "--delete", "origin/topic")
	equal(t, git(t, d, "rev-parse", "refs/heads/origin/topic"), id)
	reject(t, d, "show-ref", "--exists", "refs/remotes/origin/topic")
	reject(t, d, "branch", "--all", "-D", "origin/topic")
	runAt(t, d, "branch", "-D", "origin/topic")
	git(t, d, "config", "branch.main.remote", "origin")
	git(t, d, "pack-refs", "--all")
	runAt(t, d, "branch", "-m", "topic")
	equal(t, git(t, d, "symbolic-ref", "HEAD"), "refs/heads/topic")
	equal(t, git(t, d, "config", "branch.topic.remote"), "origin")
	equal(t, git(t, d, "rev-parse", "topic@{1}"), id)
	save(t, d, "a", "second\n")
	save(t, d, "untracked", "skip\n")
	runAt(t, d, "commit", "-a", "--fixup=HEAD")
	equal(t, git(t, d, "log", "-1", "--format=%s"), "fixup! write a")
	equal(t, git(t, d, "show", "HEAD:a"), "second")
	equal(t, git(t, d, "status", "--short"), "?? untracked")
	runAt(t, d, "tag", "v1", "before")
	runAt(t, d, "tag", "-f", "v1")
	equal(t, git(t, d, "rev-parse", "v1"), git(t, d, "rev-parse", "HEAD"))
	git(t, d, "pack-refs", "--all")
	runAt(t, d, "tag", "-d", "v1")
	equal(t, git(t, d, "tag"), "")
	runAt(t, d, "switch", "before")
	reject(t, d, "branch", "-d", "topic")
	reject(t, d, "branch", "-D", "before")
	runAt(t, d, "branch", "-D", "topic")
	equal(t, git(t, d, "branch", "--format=%(refname:short)"), "before")
	if err := os.Remove(filepath.Join(d, "a")); err != nil {
		t.Fatal(err)
	}
	runAt(t, d, "commit", "-am", "remove")
	equal(t, git(t, d, "ls-files"), "")
	git(t, d, "fsck", "--strict")
}
func TestAutoStageHookFailure(t *testing.T) {
	d := pairedRepo(t)
	id := recordFile(t, d, "a", "base\n")
	save(t, d, "a", "staged\n")
	git(t, d, "add", "a")
	save(t, d, "a", "work\n")
	installTestHook(t, d, "pre-commit", "git show :a >observed && exit 1")
	reject(t, d, "commit", "-am", "rejected")
	equal(t, strings.TrimSpace(contents(t, d, "observed")), "work")
	equal(t, git(t, d, "show", ":a"), "staged")
	equal(t, git(t, d, "rev-parse", "HEAD"), id)
	equal(t, contents(t, d, "a"), "work\n")
	save(t, d, "extra", "hook\n")
	installTestHook(t, d, "pre-commit", "git add extra")
	runAt(t, d, "commit", "-a", "--fixup", id)
	equal(t, git(t, d, "show", "HEAD:a"), "work")
	equal(t, git(t, d, "show", "HEAD:extra"), "hook")
}
func TestSelectiveStashInterop(t *testing.T) {
	d := pairedRepo(t)
	base := "top\n" + strings.Repeat("line\n", 12) + "bottom\n"
	recordFile(t, d, "a", base)
	recordFile(t, d, "b", "v1\n")
	save(t, d, "a", "new "+base+"more\n")
	save(t, d, "b", "v2\n")
	git(t, d, "add", "b")
	input := filepath.Join(t.TempDir(), "answer")
	save(t, filepath.Dir(input), "answer", "y\nn\n")
	f, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	prev := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = prev; f.Close() }()
	runAt(t, d, "stash", "push", "-p", "--", "a")
	equal(t, contents(t, d, "a"), base+"more\n")
	equal(t, git(t, d, "show", "stash:a"), "new "+strings.TrimSuffix(base, "\n"))
	equal(t, git(t, d, "show", ":b"), "v2")
	runAt(t, d, "stash", "pop")
	equal(t, contents(t, d, "a"), "new "+base+"more\n")
	runAt(t, d, "stash", "push", "--", "b")
	equal(t, contents(t, d, "b"), "v1\n")
	equal(t, contents(t, d, "a"), "new "+base+"more\n")
	equal(t, git(t, d, "stash", "show", "--name-only"), "b")
	git(t, d, "stash", "pop", "--index")
	equal(t, git(t, d, "show", ":b"), "v2")
	save(t, d, "loose", "yes")
	runAt(t, d, "stash", "push", "-u", "--", "loose")
	if exists(filepath.Join(d, "loose")) {
		t.Fatal("untracked path left behind")
	}
	runAt(t, d, "stash", "pop")
	equal(t, contents(t, d, "loose"), "yes")
	git(t, d, "fsck", "--strict")
}
