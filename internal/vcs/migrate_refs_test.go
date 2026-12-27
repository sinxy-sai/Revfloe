package vcs

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRefMigrationRoundTrip(t *testing.T) {
	d := pairedRepo(t)
	first := recordFile(t, d, "a", "first")
	recordFile(t, d, "a", "second")
	git(t, d, "tag", "v1")
	git(t, d, "branch", "feature")
	git(t, d, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/main")
	git(t, d, "pack-refs", "--all")
	before := git(t, d, "show-ref")
	runAt(t, d, "refs", "migrate", "--ref-format=reftable", "--dry-run")
	equal(t, git(t, d, "show-ref"), before)
	runAt(t, d, "refs", "migrate", "--ref-format=reftable")
	equal(t, runAt(t, d, "rev-parse", "HEAD@{1}"), first)
	equal(t, runAt(t, d, "show-ref"), before)
	runAt(t, d, "refs", "verify")
	runAt(t, d, "refs", "migrate", "--ref-format=files")
	equal(t, git(t, d, "show-ref"), before)
	equal(t, git(t, d, "rev-parse", "HEAD@{1}"), first)
	equal(t, git(t, d, "symbolic-ref", "refs/remotes/origin/HEAD"), "refs/heads/main")
	git(t, d, "fsck", "--strict")
}
func TestLinkedTables(t *testing.T) {
	root := lab(t)
	d := filepath.Join(root, "main")
	child := filepath.Join(root, "wt")
	runAt(t, root, "init", "--git", "--ref-format=reftable", "-b", "main", d)
	start := recordFile(t, d, "a", "base")
	runAt(t, d, "worktree", "add", "-b", "feature", child)
	second := recordFile(t, child, "b", "branch")
	equal(t, runAt(t, d, "rev-parse", "HEAD"), start)
	equal(t, runAt(t, d, "rev-parse", "feature"), second)
	equal(t, runAt(t, child, "rev-parse", "HEAD@{1}"), start)
	if !strings.Contains(runAt(t, d, "worktree", "list"), "feature") {
		t.Fatal("linked branch missing")
	}
	reject(t, d, "branch", "-D", "feature")
	reject(t, d, "refs", "migrate", "--ref-format=files")
	runAt(t, child, "fsck", "--full")
}

func TestGitLinkedTableWriters(t *testing.T) {
	root := lab(t)
	if !hasTables(t) {
		t.Skip("Git lacks Reftable support")
	}
	d, wt, other := filepath.Join(root, "main"), filepath.Join(root, "git-linked"), filepath.Join(root, "rev-linked")
	git(t, root, "init", "-b", "main", "--ref-format=reftable", d)
	start := recordFile(t, d, "a", "base")
	git(t, d, "worktree", "add", "-b", "git-child", wt)
	id := recordFile(t, wt, "b", "child")
	equal(t, git(t, d, "rev-parse", "git-child"), id)
	equal(t, git(t, wt, "rev-parse", "HEAD@{1}"), start)
	runAt(t, d, "worktree", "add", "-b", "rev-child", other)
	git(t, other, "commit", "--allow-empty", "-m", "from Git")
	equal(t, runAt(t, d, "rev-parse", "rev-child"), git(t, other, "rev-parse", "HEAD"))
	equal(t, runAt(t, other, "rev-parse", "HEAD@{1}"), start)
	equal(t, git(t, d, "rev-parse", "HEAD"), start)
	git(t, d, "fsck", "--strict")
}

func TestRefOperationCrashRecovery(t *testing.T) {
	for _, tc := range []struct{ op, point string }{
		{"rename-branch", "applied:refs/heads/main"},
		{"migrate-refs", "applied:reftable/tables.list"},
		{"migrate-refs", "applied:config"},
	} {
		t.Run(tc.op+"/"+tc.point, func(t *testing.T) {
			d, one, two := crashLab(t)
			crashAt(t, d, tc.op, tc.point)
			runAt(t, d, "recover")
			verifyCleanRecovery(t, d)
			equal(t, git(t, d, "rev-parse", "HEAD"), two)
			equal(t, git(t, d, "rev-parse", "HEAD@{1}"), one)
			git(t, d, "fsck", "--strict")
			crashAt(t, d, tc.op, tc.point)
			runAt(t, d, "recover", "--continue")
			verifyCleanRecovery(t, d)
			equal(t, runAt(t, d, "rev-parse", "HEAD"), two)
			if tc.op == "rename-branch" {
				equal(t, git(t, d, "symbolic-ref", "HEAD"), "refs/heads/topic")
			} else {
				equal(t, runAt(t, d, "rev-parse", "--show-ref-format"), "reftable")
				runAt(t, d, "refs", "migrate", "--ref-format=files")
			}
			git(t, d, "fsck", "--strict")
		})
	}
}
