package vcs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type rebaseFixture struct{ d, base, topic, main, patch string }

func conflictingHistory(t *testing.T) rebaseFixture {
	t.Helper()
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	save(t, d, ".git/revfloe-test-fixture", "1")
	save(t, d, "keep", "unchanged")
	save(t, d, "two", "original")
	runAt(t, d, "add", "keep", "two")
	base := recordFile(t, d, "one", "original\n")
	runAt(t, d, "switch", "-c", "topic")
	recordFile(t, d, "before", "before")
	patch := recordFile(t, d, "one", "topic\n")
	recordFile(t, d, "two", "topic")
	topic := recordFile(t, d, "after", "after")
	runAt(t, d, "switch", "main")
	t.Setenv("GIT_AUTHOR_NAME", "Main Author")
	save(t, d, "two", "main")
	runAt(t, d, "add", "two")
	main := recordFile(t, d, "one", "main\n")
	runAt(t, d, "switch", "topic")
	return rebaseFixture{d, base, topic, main, patch}
}

func TestRebaseRepeatedConflicts(t *testing.T) {
	f := conflictingHistory(t)
	d := f.d
	reject(t, d, "rebase", "main")
	equal(t, runAt(t, d, "rev-parse", "ORIG_HEAD"), f.topic)
	equal(t, runAt(t, d, "rev-parse", "topic"), f.topic)
	equal(t, git(t, d, "rev-parse", "REBASE_HEAD"), f.patch)
	equal(t, runAt(t, d, "branch", "--show-current"), "")
	equal(t, runAt(t, d, "status", "-s"), "UU one")
	equal(t, runAt(t, d, "ls-files", "-u"), git(t, d, "ls-files", "-u"))
	equal(t, runAt(t, d, "show", ":2:one"), "main")
	equal(t, runAt(t, d, "show", ":3:one"), "topic")
	if patch := runAt(t, d, "rebase", "--show-current-patch"); !strings.Contains(patch, "+topic") || !strings.Contains(patch, "-original") {
		t.Fatal(patch)
	}
	if status := runAt(t, d, "status"); !strings.Contains(status, "rebase --continue") {
		t.Fatal(status)
	}
	for _, args := range [][]string{{"switch", "main"}, {"reset", "--hard"}, {"commit", "-m", "wrong"}, {"rebase", "main"}, {"rebase", "--continue"}, {"gc"}, {"merge", "main"}} {
		reject(t, d, args...)
	}
	save(t, d, "one", "resolution\n")
	git(t, d, "add", "one")
	reject(t, d, "rebase", "--continue")
	equal(t, runAt(t, d, "status", "-s"), "UU two")
	equal(t, contents(t, d, "one"), "resolution\n")
	equal(t, git(t, d, "log", "-1", "--format=%an"), "Test Author")
	runAt(t, d, "restore", "--theirs", "two")
	runAt(t, d, "add", "two")
	runAt(t, d, "rebase", "--continue")
	equal(t, runAt(t, d, "branch", "--show-current"), "topic")
	equal(t, runAt(t, d, "rev-parse", "HEAD~4"), f.main)
	equal(t, git(t, d, "status", "--porcelain"), "")
	equal(t, contents(t, d, "after"), "after")
	equal(t, contents(t, d, "two"), "topic")
	for _, file := range []string{replayFile, "REBASE_HEAD"} {
		if exists(filepath.Join(d, ".git", file)) {
			t.Fatal("state retained", file)
		}
	}
	reject(t, d, "rebase", "--continue")
	git(t, d, "fsck", "--strict")
}

func TestRebaseSkipAbortQuit(t *testing.T) {
	f := conflictingHistory(t)
	d := f.d
	reject(t, d, "rebase", "main")
	runAt(t, d, "restore", "--theirs", "one")
	runAt(t, d, "add", "one")
	save(t, d, "keep", "independent")
	save(t, d, "local", "untracked")
	runAt(t, d, "rebase", "--abort")
	equal(t, contents(t, d, "keep"), "independent")
	equal(t, contents(t, d, "local"), "untracked")
	equal(t, runAt(t, d, "rev-parse", "HEAD"), f.topic)
	equal(t, contents(t, d, "one"), "topic\n")
	equal(t, contents(t, d, "two"), "topic")
	equal(t, contents(t, d, "after"), "after")
	runAt(t, d, "restore", "keep")
	reject(t, d, "rebase", "--abort")
	reject(t, d, "rebase", "main")
	detached := runAt(t, d, "rev-parse", "HEAD")
	runAt(t, d, "rebase", "--quit")
	equal(t, runAt(t, d, "rev-parse", "HEAD"), detached)
	equal(t, runAt(t, d, "status", "-s"), "UU one\n?? local")
	runAt(t, d, "restore", "--staged", "--worktree", "one")
	runAt(t, d, "switch", "topic")
	reject(t, d, "rebase", "main")
	reject(t, d, "rebase", "--skip")
	equal(t, runAt(t, d, "status", "-s"), "UU two\n?? local")
	runAt(t, d, "rebase", "--skip")
	equal(t, runAt(t, d, "rev-parse", "HEAD~2"), f.main)
	equal(t, contents(t, d, "one"), "main\n")
	equal(t, contents(t, d, "two"), "main")
	equal(t, contents(t, d, "before"), "before")
	equal(t, contents(t, d, "after"), "after")
	git(t, d, "fsck", "--strict")
}

func TestRebaseSkipProtectsFollowingEdits(t *testing.T) {
	f := conflictingHistory(t)
	d := f.d
	reject(t, d, "rebase", "main")
	save(t, d, "two", "edited while paused")
	reject(t, d, "rebase", "--skip")
	equal(t, contents(t, d, "two"), "edited while paused")
	equal(t, runAt(t, d, "rev-parse", "REBASE_HEAD"), f.patch)
	runAt(t, d, "restore", "two")
	reject(t, d, "rebase", "--skip")
	equal(t, runAt(t, d, "status", "-s"), "UU two")
	save(t, d, "after", "untracked after")
	reject(t, d, "rebase", "--abort")
	equal(t, contents(t, d, "after"), "untracked after")
	if err := os.Remove(filepath.Join(d, "after")); err != nil {
		t.Fatal(err)
	}
	runAt(t, d, "rebase", "--abort")
	equal(t, runAt(t, d, "rev-parse", "HEAD"), f.topic)
}

func TestRebaseRecoveryAndConcurrentUpdate(t *testing.T) {
	f := conflictingHistory(t)
	d := f.d
	crashAt(t, d, "rebase", "applied:"+replayFile)
	reject(t, d, "status")
	runAt(t, d, "recover")
	equal(t, runAt(t, d, "rev-parse", "HEAD"), f.topic)
	equal(t, runAt(t, d, "status", "-s"), "")
	crashAt(t, d, "rebase", "applied:index")
	runAt(t, d, "recover", "--continue")
	equal(t, runAt(t, d, "status", "-s"), "UU one")
	git(t, d, "update-ref", "refs/heads/topic", f.base, f.topic)
	reject(t, d, "rebase", "--skip")
	reject(t, d, "rebase", "--abort")
	equal(t, runAt(t, d, "rev-parse", "topic"), f.base)
	git(t, d, "update-ref", "refs/heads/topic", f.topic, f.base)
	runAt(t, d, "rebase", "--abort")
	equal(t, git(t, d, "rev-parse", "HEAD"), f.topic)
	equal(t, git(t, d, "status", "--porcelain"), "")
	git(t, d, "fsck", "--strict")
}

func TestInteractiveRebase(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	root := recordFile(t, d, "root", "root")
	a := recordFile(t, d, "a", "A")
	b := recordFile(t, d, "b", "B")
	c := recordFile(t, d, "c", "C")
	e := recordFile(t, d, "e", "E")
	original := recordFile(t, d, "f", "F")
	todo := filepath.Join(d, ".git", "plan")
	t.Setenv("GIT_EDITOR", ":")
	for _, bad := range []string{"", "squash " + a, "p " + a + "\np " + a, "exec ignored", "p " + root, "x abcdef", "pick badid"} {
		save(t, d, ".git/plan", bad)
		reject(t, d, "rebase", "-i", "--todo", todo, root)
		equal(t, runAt(t, d, "rev-parse", "HEAD"), original)
		equal(t, runAt(t, d, "status", "--short"), "")
	}
	save(t, d, ".git/plan", fmt.Sprintf("# change order\r\np %s\r\ns %s\nf %s\nbreak\ne %s\nd %s\n", b[:10], a, c, e, original))
	runAt(t, d, "rebase", "--interactive", "--todo", todo, root)
	equal(t, runAt(t, d, "show", "HEAD:c"), "C")
	equal(t, git(t, d, "log", "-1", "--format=%B"), "write b\n\nwrite a\n")
	equal(t, runAt(t, d, "rev-parse", "main"), original)
	save(t, d, ".git/plan", "p "+a+"\n")
	reject(t, d, "rebase", "--edit-todo", "--todo", todo)
	save(t, d, ".git/plan", "e "+original+"\nd "+e+"\n")
	runAt(t, d, "rebase", "--edit-todo", "--todo", todo)
	runAt(t, d, "rebase", "--continue")
	equal(t, contents(t, d, "f"), "F")
	if exists(filepath.Join(d, "e")) {
		t.Fatal("dropped path present")
	}
	save(t, d, "f", "changed")
	runAt(t, d, "add", "f")
	reject(t, d, "rebase", "--continue")
	runAt(t, d, "commit", "--amend", "-m", "updated")
	runAt(t, d, "rebase", "--continue")
	equal(t, git(t, d, "log", "-1", "--format=%s"), "updated")
	equal(t, git(t, d, "rev-parse", "HEAD~2"), root)
	equal(t, runAt(t, d, "branch", "--show-current"), "main")
	equal(t, runAt(t, d, "show", "HEAD:f"), "changed")
	equal(t, runAt(t, d, "rev-parse", "ORIG_HEAD"), original)
	git(t, d, "fsck", "--strict")
}

func TestRebaseEditorAndAutosquash(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	root := recordFile(t, d, "root", "start")
	recordFile(t, d, "a", "first")
	recordFile(t, d, "b", "second")
	save(t, d, "a", "corrected")
	runAt(t, d, "add", "a")
	runAt(t, d, "commit", "-m", "fixup! write a")
	old := runAt(t, d, "rev-parse", "HEAD")
	editor := processFixture(t, "editor")
	t.Setenv("GIT_SEQUENCE_EDITOR", editor)
	t.Setenv("GIT_EDITOR", editor)
	t.Setenv("REVFLOE_TEST_BAD_EDITOR", "1")
	reject(t, d, "rebase", "-i", "--autosquash", root)
	equal(t, runAt(t, d, "rev-parse", "HEAD"), old)
	equal(t, runAt(t, d, "status", "-s"), "")
	t.Setenv("REVFLOE_TEST_BAD_EDITOR", "")
	runAt(t, d, "rebase", "-i", "--autosquash", root)
	equal(t, git(t, d, "log", "-2", "--format=%s"), "reworded\nwrite a")
	equal(t, runAt(t, d, "show", "HEAD~1:a"), "corrected")
	equal(t, runAt(t, d, "rev-parse", "HEAD~2"), root)
	git(t, d, "fsck", "--strict")
}

func TestRebaseOntoAndRoot(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	root := recordFile(t, d, "root", "old")
	first := recordFile(t, d, "one", "one")
	last := recordFile(t, d, "two", "two")
	runAt(t, d, "rebase", "--onto", root, first)
	equal(t, runAt(t, d, "rev-parse", "HEAD^"), root)
	if exists(filepath.Join(d, "one")) {
		t.Fatal("wrong range")
	}
	next := runAt(t, d, "rev-parse", "HEAD")
	runAt(t, d, "switch", "--detach", last)
	save(t, d, ".git/plan", "p "+root+"\nf "+first+"\nd "+last+"\n")
	runAt(t, d, "rebase", "-i", "--root", "--todo", filepath.Join(d, ".git", "plan"))
	equal(t, git(t, d, "rev-list", "--count", "HEAD"), "1")
	equal(t, runAt(t, d, "branch", "--show-current"), "")
	equal(t, runAt(t, d, "rev-parse", "main"), next)
	equal(t, contents(t, d, "one"), "one")
	git(t, d, "fsck", "--strict")
}

func testEditor() {
	if os.Getenv("REVFLOE_TEST_BAD_EDITOR") != "" || len(os.Args) != 2 {
		os.Exit(51)
	}
	p := os.Args[1]
	data, err := os.ReadFile(p)
	if err != nil {
		os.Exit(52)
	}
	output := "reworded\n# ignored\n"
	if filepath.Base(p) == "git-rebase-todo" {
		lines := strings.Split(string(data), "\n")
		if len(lines) < 3 || !strings.HasPrefix(lines[1], "fixup ") {
			os.Exit(53)
		}
		lines[2] = strings.Replace(lines[2], "pick ", "reword ", 1)
		output = strings.Join(lines, "\n")
	}
	if os.WriteFile(p, []byte(output), 0600) != nil {
		os.Exit(54)
	}
	os.Exit(0)
}
