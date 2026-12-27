package vcs

import (
	"strings"
	"testing"
)

func TestReviewCommandsInterop(t *testing.T) {
	d := pairedRepo(t)
	recordFile(t, d, "a", "a\n")
	git(t, d, "tag", "-am", "release", "v1")
	recordFile(t, d, "b", "b\n")
	for _, a := range [][]string{{"shortlog", "-sne", "HEAD"}, {"describe"}, {"describe", "--tags", "--abbrev=0"}, {"describe", "--long", "HEAD^"}, {"show-branch", "--merge-base", "HEAD", "HEAD^"}} {
		equal(t, runAt(t, d, a...), git(t, d, a...))
	}
	runAt(t, d, "notes", "add", "-m", "hello")
	equal(t, git(t, d, "notes", "show"), "hello")
	git(t, d, "notes", "append", "-m", "world")
	equal(t, runAt(t, d, "notes", "show"), "hello\n\nworld")
	runAt(t, d, "notes", "copy", "HEAD", "HEAD^")
	equal(t, runAt(t, d, "notes", "list"), git(t, d, "notes", "list"))
	runAt(t, d, "notes", "remove", "HEAD^")
	runAt(t, d, "notes", "--ref", "audit", "add", "-m", "reviewed")
	equal(t, git(t, d, "notes", "--ref", "audit", "show"), "reviewed")
	a := []string{"range-diff", "v1..HEAD", "v1..HEAD"}
	equal(t, strings.TrimSpace(runAt(t, d, a...)), strings.TrimSpace(git(t, d, a...)))
	git(t, d, "branch", "original")
	git(t, d, "commit", "--amend", "-m", "rewrite")
	change := runAt(t, d, "range-diff", "v1", "original", "HEAD")
	if !strings.Contains(change, " ! ") || !strings.Contains(change, "-write b") || !strings.Contains(change, "+rewrite") {
		t.Fatal(change)
	}
	summary := runAt(t, d, "range-diff", "--no-patch", "v1..original", "v1..HEAD")
	if strings.Contains(summary, "\n") || !strings.Contains(summary, " ! ") {
		t.Fatal(summary)
	}
	git(t, d, "fsck", "--strict")
}
