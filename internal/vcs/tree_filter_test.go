package vcs

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDepthFilterInterop(t *testing.T) {
	d, src := projectFixture(t)
	recordFile(t, src, "lib/sub/content", "deep\n")
	for _, depth := range []string{"0", "1", "2"} {
		client := filepath.Join(d, "treeless"+depth)
		runAt(t, d, "clone", "--git", "--filter=tree:"+depth, "--no-checkout", src, client)
		expr := map[string]string{"0": "HEAD^{tree}", "1": "HEAD:lib", "2": "HEAD:lib/sub"}[depth]
		expected := git(t, src, "rev-parse", expr)
		if !strings.Contains(runAt(t, client, "promisor", "list"), expected) {
			t.Fatal("missing tree promise", depth)
		}
		runAt(t, client, "fsck", "--full")
		git(t, client, "fsck", "--strict")
		equal(t, runAt(t, client, "show", "HEAD:lib/sub/content"), "deep")
		runAt(t, client, "promisor", "fetch")
		equal(t, runAt(t, client, "promisor", "list"), "")
		git(t, client, "fsck", "--strict")
	}
}
