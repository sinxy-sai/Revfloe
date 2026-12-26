package vcs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIDEAndEnvironment(t *testing.T) {
	d, src := projectFixture(t)
	runAt(t, src, "config", "sample.num", "32k")
	compareCommands(t, src, "config --int sample.num", "config --default foo --get sample.other", "rev-parse --git-dir --git-common-dir", "rev-parse --verify HEAD^{commit}", "ls-tree -l HEAD -- root", "ls-files --stage -z -- root", "merge-base --is-ancestor HEAD HEAD")
	t.Setenv("REVFLOE_TEST_CONFIG", "hello world")
	equal(t, runAt(t, src, "--config-env=sample.test=REVFLOE_TEST_CONFIG", "config", "--get", "sample.test"), "hello world")
	save(t, src, ".gitignore", "secret\n")
	save(t, src, "secret", "private")
	save(t, src, "root", "edits\n")
	compareCommands(t, src, "status --porcelain=v2 -z -- root", "status --porcelain=v2 --ignored -z", "ls-files --others --exclude-standard -z", "ls-files -m -z")
	old := git(t, src, "rev-parse", "HEAD")
	withInput(t, "create refs/heads/next\x00"+old+"\x00", func() { runAt(t, src, "update-ref", "--stdin", "-z") })
	equal(t, git(t, src, "rev-parse", "next"), old)
	withInput(t, "update refs/heads/next\x00"+old+"\x00"+strings.Repeat("0", 40)+"\x00", func() { reject(t, src, "update-ref", "--stdin", "-z") })
	equal(t, runAt(t, d, "--git-dir", filepath.Join(src, ".git"), "--work-tree", src, "rev-parse", "HEAD"), old)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(src, ".git", "HEAD"))
	reject(t, src, "add", "root")
	if e := os.Unsetenv("GIT_INDEX_FILE"); e != nil {
		t.Fatal(e)
	}
	equal(t, git(t, src, "rev-parse", "HEAD"), old)
}
func TestConditionalConfigAndRejection(t *testing.T) {
	d, src := projectFixture(t)
	runAt(t, src, "remote", "add", "upstream", "https://example.invalid/repo.git")
	save(t, d, "common", "[sample]\n result = common\n")
	save(t, d, "by-dir", "[sample]\n result = dir\n")
	save(t, d, "by-url", "[sample]\n result = url\n")
	save(t, d, ".gitconfig", "[include]\n path = common\n[includeIf \"gitdir/i:**/source/.git\"]\n path = by-dir\n[includeIf \"hasconfig:remote.*.url:https://example.invalid/**\"]\n path = by-url\n")
	equal(t, runAt(t, src, "config", "--get-all", "sample.result"), "common\ndir\nurl")
	compareCommands(t, src, "config --get-all sample.result")
	save(t, d, "common", "[include]\n path = common\n")
	reject(t, src, "config", "--list")
	reject(t, src, "commit", "--allow-empty", "-m", "bad")
}
