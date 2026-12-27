package vcs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUpstreamRefAndIndexScenarios(t *testing.T) {
	d := pairedRepo(t)
	save(t, d, "file", "data")
	runAt(t, d, "update-index", "--add", "file")
	equal(t, runAt(t, d, "write-tree"), git(t, d, "write-tree"))
	runAt(t, d, "commit", "-m", "start")
	id := git(t, d, "rev-parse", "HEAD")
	blob := git(t, d, "rev-parse", "HEAD:file")
	runAt(t, d, "update-ref", "refs/remotes/origin/main", id)
	runAt(t, d, "checkout", "origin/main")
	runAt(t, d, "checkout", "main")
	equal(t, runAt(t, d, "check-ref-format", "--branch", "@{-1}"), id)
	equal(t, runAt(t, d, "check-ref-format", "--branch", "@{-2}"), "main")
	equal(t, runAt(t, filepath.Join(d, ".git"), "config", "--bool", "core.bare"), "false")
	runAt(t, d, "update-index", "--add", "--cacheinfo", "100644,"+blob+",copy")
	equal(t, git(t, d, "show", ":copy"), "data")
	if err := os.Remove(filepath.Join(d, "file")); err != nil {
		t.Fatal(err)
	}
	runAt(t, d, "update-index", "--remove", "file")
	equal(t, git(t, d, "ls-files"), "copy")
	save(t, d, "copy/nested", "replace")
	runAt(t, d, "update-index", "--replace", "--add", "copy/nested")
	equal(t, runAt(t, d, "ls-files", "copy/n*"), "copy/nested")
	equal(t, runAt(t, d, "write-tree", "--prefix=copy"), git(t, d, "write-tree", "--prefix=copy/"))
	tree := git(t, d, "write-tree")
	id = runAt(t, d, "commit-tree", tree, "-p", id, "-p", id, "-m", "raw")
	compareGit(t, d, "show", "-s", "--pretty=raw", id)
	equal(t, runAt(t, d, "rev-parse", id+"^"), git(t, d, "rev-parse", "HEAD"))
	runAt(t, d, "read-tree", "--empty")
	runAt(t, d, "read-tree", tree)
	compareGit(t, d, "diff-files", "--raw")
	runAt(t, d, "update-index", "--refresh")
	equal(t, runAt(t, d, "diff-files"), "")
}

func TestCheckoutStatConsistency(t *testing.T) {
	d := pairedRepo(t)
	git(t, d, "config", "core.autocrlf", "true")
	recordFile(t, d, "unchanged", "unchanged\n")
	runAt(t, d, "branch", "base")
	recordFile(t, d, "new", "first\n")
	mail := git(t, d, "format-patch", "--stdout", "-1", "HEAD")
	runAt(t, d, "switch", "base")
	save(t, d, "patch", mail+"\n")
	runAt(t, d, "am", "-3", "patch")
	equal(t, runAt(t, d, "diff-files", "--name-status", "--exit-code"), "")
	// The common Git helper defaults to -c core.autocrlf=false.
	equal(t, contents(t, d, "new"), "first\r\n")
	equal(t, git(t, d, "show", ":new"), "first")
	equal(t, git(t, d, "-c", "core.autocrlf=true", "status", "--porcelain", "-uno"), "")
	save(t, d, "new", "other\n")
	compareGit(t, d, "diff-files", "--name-status")
}
