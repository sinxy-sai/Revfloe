package vcs

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestImportExportGit(t *testing.T) {
	dir, d := projectFixture(t)
	recordFile(t, d, "file name", "a\x00b\n")
	runAt(t, d, "branch", "topic")
	recordFile(t, d, "last", "third")
	runAt(t, d, "tag", "-a", "-m", "tagged", "v1")
	for i, src := range []func(*testing.T, string, ...string) string{git, runAt} {
		dst := filepath.Join(dir, []string{"into-revfloe", "into-git"}[i])
		runAt(t, dir, "init", "--bare", "-b", "main", dst)
		stream := src(t, d, "fast-export", "--all", "--use-done-feature") + "\n"
		if i == 0 {
			withInput(t, stream, func() { runAt(t, dst, "fast-import", "--quiet") })
		} else {
			gitInput(t, dst, stream, "fast-import", "--quiet")
		}
		equal(t, git(t, dst, "show-ref"), git(t, d, "show-ref"))
		git(t, dst, "fsck", "--strict")
	}
	before := git(t, d, "show-ref")
	withInput(t, "feature done\nreset refs/heads/topic\nblob\nmark :1\ndata 10\npart", func() { reject(t, d, "fast-import") })
	equal(t, git(t, d, "show-ref"), before)
	p := filepath.Join(dir, "change.patch")
	save(t, dir, "change.patch", runAt(t, d, "format-patch", "-1", "--stdout")+"\n")
	got := runAt(t, d, "send-email", "--dry-run", "--to", "test@example.org", p)
	if !strings.Contains(got, "test@example.org") || !strings.Contains(got, "diff --git") {
		t.Fatal(got)
	}
	reject(t, d, "send-email", "--dry-run", "--to", "bad\nBcc: other@example.org", p)
}
