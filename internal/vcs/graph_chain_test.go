package vcs

import (
	"strings"
	"testing"
)

func TestGraphChainAndBloomInterop(t *testing.T) {
	d := pairedRepo(t)
	recordFile(t, d, "src/a", "first")
	runAt(t, d, "commit-graph", "write", "--reachable", "--changed-paths", "--split")
	recordFile(t, d, "docs/b", "other")
	runAt(t, d, "commit-graph", "write", "--reachable", "--changed-paths", "--split=no-merge")
	if len(strings.Fields(contents(t, d, ".git/"+graphChain))) != 2 {
		t.Fatal("not a two-layer graph")
	}
	git(t, d, "commit-graph", "verify")
	runAt(t, d, "commit-graph", "verify")
	compareGit(t, d, "rev-list", "HEAD", "--", "src/a")
	recordFile(t, d, "src/a", "changed")
	git(t, d, "commit-graph", "write", "--reachable", "--split=no-merge", "--changed-paths")
	runAt(t, d, "commit-graph", "verify")
	compareGit(t, d, "rev-list", "HEAD", "--", "src")
	runAt(t, d, "commit-graph", "write", "--reachable", "--changed-paths", "--split=replace")
	git(t, d, "commit-graph", "verify")
	if len(strings.Fields(contents(t, d, ".git/"+graphChain))) != 1 {
		t.Fatal("expected compact chain")
	}
	compareGit(t, d, "rev-list", "HEAD", "--", "src/a")
}
