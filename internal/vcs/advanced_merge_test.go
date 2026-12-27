package vcs

import (
	"strings"
	"testing"
)

func TestConflictedVirtualBase(t *testing.T) {
	d := pairedRepo(t)
	recordFile(t, d, "x", "base\n")
	runAt(t, d, "branch", "other")
	left := recordFile(t, d, "x", "left\n")
	runAt(t, d, "switch", "other")
	right := recordFile(t, d, "x", "right\n")
	for _, v := range []struct{ branch, other, file string }{{"main", right, "a"}, {"other", left, "b"}} {
		runAt(t, d, "switch", v.branch)
		reject(t, d, "merge", v.other)
		save(t, d, "x", "resolved\n")
		runAt(t, d, "add", "x")
		runAt(t, d, "merge", "--continue")
		recordFile(t, d, v.file, v.file)
	}
	runAt(t, d, "merge", "main")
	equal(t, contents(t, d, "a"), "a")
	equal(t, contents(t, d, "b"), "b")
	equal(t, contents(t, d, "x"), "resolved\n")
	git(t, d, "fsck", "--strict")
}
func TestSubtreeStrategy(t *testing.T) {
	d := pairedRepo(t)
	recordFile(t, d, "vendor/module/readme", "old")
	git(t, d, "switch", "--orphan", "library")
	recordFile(t, d, "readme", "new")
	recordFile(t, d, "file", "lib")
	runAt(t, d, "switch", "main")
	reject(t, d, "merge", "--allow-unrelated-histories", "-s", "subtree", "library")
	if !strings.Contains(contents(t, d, "vendor/module/readme"), "<<<<") {
		t.Fatal("wrong subtree location")
	}
	equal(t, contents(t, d, "vendor/module/file"), "lib")
	runAt(t, d, "merge", "--abort")
}
