package vcs

import (
	"strings"
	"testing"
)

func TestWriteSplitInterop(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			d := lab(t)
			runAt(t, d, "init", "--git", "--object-format="+format, "-b", "main")
			recordFile(t, d, "a", "v1")
			recordFile(t, d, "b", "v2")
			runAt(t, d, "update-index", "--split-index", "--index-version=4")
			if !strings.Contains(contents(t, d, ".git/index"), "link") {
				t.Fatal("missing index link")
			}
			compareGit(t, d, "ls-files", "-s")
			git(t, d, "write-tree")
			save(t, d, "a", "changed")
			save(t, d, "c", "new")
			runAt(t, d, "add", "a", "c")
			runAt(t, d, "rm", "b")
			compareGit(t, d, "ls-files", "-s")
			equal(t, git(t, d, "show", ":a"), "changed")
			equal(t, git(t, d, "show", ":c"), "new")
			git(t, d, "commit", "-qm", "mixed")
			git(t, d, "fsck", "--strict")
			runAt(t, d, "update-index", "--no-split-index")
			compareGit(t, d, "ls-files", "-s")
		})
	}
}
