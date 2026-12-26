package vcs

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func depthHistory(t *testing.T) (string, string, []string) {
	t.Helper()
	d := lab(t)
	src := filepath.Join(d, "src")
	runAt(t, d, "init", "--git", "-b", "main", src)
	var ids []string
	for i := 1; i <= 6; i++ {
		ids = append(ids, recordFile(t, src, "n", fmt.Sprintf("%d\n", i)))
	}
	runAt(t, src, "branch", "other", ids[1])
	runAt(t, src, "tag", "old", ids[0])
	runAt(t, src, "tag", "-a", "edge", "-m", "boundary", ids[4])
	return d, src, ids
}
func checkDepth(t *testing.T, dir string, n int, shallow bool) {
	t.Helper()
	equal(t, runAt(t, dir, "rev-parse", "--is-shallow-repository"), fmt.Sprint(shallow))
	equal(t, git(t, dir, "rev-parse", "--is-shallow-repository"), fmt.Sprint(shallow))
	equal(t, git(t, dir, "rev-list", "--count", "HEAD"), fmt.Sprint(n))
	equal(t, fmt.Sprint(len(strings.Split(runAt(t, dir, "log", "--oneline"), "\n"))), fmt.Sprint(n))
	runAt(t, dir, "fsck", "--full")
	git(t, dir, "fsck", "--strict")
}
func TestShallowLocal(t *testing.T) {
	d, src, ids := depthHistory(t)
	dir := filepath.Join(d, "copy")
	runAt(t, d, "clone", "--git", "--depth=2", src, dir)
	checkDepth(t, dir, 2, true)
	equal(t, contents(t, dir, ".git/shallow"), ids[4]+"\n")
	equal(t, runAt(t, dir, "rev-parse", "HEAD^"), ids[4])
	equal(t, runAt(t, dir, "rev-parse", "origin/HEAD"), ids[5])
	equal(t, runAt(t, dir, "rev-parse", "@{u}"), ids[5])
	equal(t, git(t, dir, "config", "--get-all", "remote.origin.fetch"), "+refs/heads/main:refs/remotes/origin/main")
	reject(t, dir, "rev-parse", "origin/other")
	reject(t, dir, "rev-parse", "old")
	reject(t, dir, "rev-parse", "HEAD~2")
	reject(t, dir, "cat-file", "-p", ids[3])
	equal(t, runAt(t, dir, "rev-parse", "edge"), git(t, src, "rev-parse", "edge"))
	runAt(t, dir, "gc", "--prune=now")
	runAt(t, dir, "fetch", "--deepen", "2")
	checkDepth(t, dir, 4, true)
	reject(t, dir, "cat-file", "-p", ids[1])
	runAt(t, dir, "fetch", "--depth", "1")
	checkDepth(t, dir, 1, true)
	reject(t, dir, "rev-parse", "HEAD^")
	runAt(t, dir, "fetch", "--unshallow")
	checkDepth(t, dir, 6, false)
	reject(t, dir, "fetch", "--unshallow")
	reject(t, dir, "fetch", "--depth=0")
	reject(t, dir, "fetch", "--depth=1", "--deepen=3")
	runAt(t, d, "clone", "--git", "--no-single-branch", "--depth=1", "--no-tags", src, "many")
	many := filepath.Join(d, "many")
	equal(t, runAt(t, many, "rev-parse", "origin/other"), ids[1])
	equal(t, runAt(t, many, "tag"), "")
	checkDepth(t, many, 1, true)
	runAt(t, many, "fetch", "--deepen=1", "origin", "main")
	checkDepth(t, many, 2, true)
	reject(t, many, "rev-parse", "origin/other^")
}

func TestShallowGitServer(t *testing.T) {
	d, src, _ := depthHistory(t)
	t.Setenv("REVFLOE_SSH", processFixture(t, "ssh"))
	t.Setenv("REVFLOE_TEST_BARE", filepath.Join(src, ".git"))
	for _, v := range []string{"0", "1", "2"} {
		t.Run(v, func(t *testing.T) {
			save(t, d, ".gitconfig", "[protocol]\nversion="+v+"\n")
			client := filepath.Join(d, "client"+v)
			runAt(t, d, "clone", "--depth=2", "--git", "git@git.example.org:team/repo.git", client)
			checkDepth(t, client, 2, true)
			runAt(t, client, "fetch", "--deepen=2")
			checkDepth(t, client, 4, true)
			runAt(t, client, "fetch", "--unshallow")
			checkDepth(t, client, 6, false)
		})
	}
}

func TestShallowRevfloeServer(t *testing.T) {
	d, src, _ := depthHistory(t)
	bare := filepath.Join(d, "upstream.git")
	git(t, d, "clone", "--bare", src, bare)
	r, err := openRepo(bare, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.handler(false))
	defer srv.Close()
	url := srv.URL + "/repo.git"
	for _, v := range []string{"0", "1", "2"} {
		t.Run(v, func(t *testing.T) {
			save(t, d, ".gitconfig", "[protocol]\nversion="+v+"\n")
			dir := filepath.Join(d, "git"+v)
			git(t, d, "clone", "--depth=2", url, dir)
			checkDepth(t, dir, 2, true)
			equal(t, git(t, dir, "tag"), "edge")
			git(t, dir, "fetch", "--deepen=2")
			checkDepth(t, dir, 4, true)
			runAt(t, dir, "fetch", "--unshallow")
			checkDepth(t, dir, 6, false)
			ours := filepath.Join(d, "our"+v)
			runAt(t, d, "clone", "--git", "--depth=1", url, ours)
			checkDepth(t, ours, 1, true)
			runAt(t, ours, "fetch", "--deepen=2")
			checkDepth(t, ours, 3, true)
			git(t, ours, "fetch", "--unshallow")
			checkDepth(t, ours, 6, false)
		})
	}
}

func TestShallowRecoveryAndTag(t *testing.T) {
	d, src, ids := depthHistory(t)
	dir := filepath.Join(d, "clone")
	runAt(t, d, "clone", "--git", "--depth", "1", src, dir)
	save(t, dir, ".git/revfloe-test-fixture", "1")
	crashAt(t, dir, "deepen", "applied:shallow")
	reject(t, dir, "status")
	runAt(t, dir, "recover")
	checkDepth(t, dir, 1, true)
	crashAt(t, dir, "deepen", "applied:shallow")
	runAt(t, dir, "recover", "--continue")
	checkDepth(t, dir, 3, true)
	runAt(t, d, "clone", "--git", "-o", "up", "-b", "edge", "--depth=2", src, "tag")
	tag := filepath.Join(d, "tag")
	equal(t, runAt(t, tag, "branch", "--show-current"), "")
	equal(t, runAt(t, tag, "rev-parse", "HEAD"), ids[4])
	equal(t, git(t, tag, "config", "remote.up.fetch"), "refs/tags/edge:refs/tags/edge")
	checkDepth(t, tag, 2, true)
}

func TestShallowCutoffs(t *testing.T) {
	d := lab(t)
	src := filepath.Join(d, "source.git")
	git(t, d, "init", "-b", "main", src)
	for n := 1; n <= 6; n++ {
		date := fmt.Sprintf("2024-03-%02dT12:00:00Z", n)
		t.Setenv("GIT_AUTHOR_DATE", date)
		t.Setenv("GIT_COMMITTER_DATE", date)
		save(t, src, "n", fmt.Sprint(n))
		git(t, src, "add", "n")
		git(t, src, "commit", "-m", date)
		if n == 2 {
			git(t, src, "tag", "v2")
		}
	}
	bare := filepath.Join(d, "up.git")
	git(t, d, "clone", "--bare", src, bare)
	r, err := openRepo(bare, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.handler(false))
	defer srv.Close()
	url := srv.URL + "/repo.git"
	t.Setenv("REVFLOE_SSH", processFixture(t, "ssh"))
	t.Setenv("REVFLOE_TEST_BARE", bare)
	for _, tc := range []struct {
		flag string
		n    int
	}{{"--shallow-since=2024-03-04T00:00:00Z", 3}, {"--shallow-exclude=refs/tags/v2", 4}} {
		for i, loc := range []string{src, url, "git@git.example.org:team/repo.git"} {
			dst := filepath.Join(d, fmt.Sprintf("copy%d-%d", tc.n, i))
			runAt(t, d, "clone", "--git", tc.flag, loc, dst)
			checkDepth(t, dst, tc.n, true)
			equal(t, contents(t, dst, ".git/shallow"), git(t, src, "rev-parse", fmt.Sprintf("main~%d", tc.n-1))+"\n")
		}
		native := filepath.Join(d, fmt.Sprintf("git%d", tc.n))
		git(t, d, "clone", tc.flag, url, native)
		checkDepth(t, native, tc.n, true)
	}
	reject(t, d, "clone", "--git", "--depth=2", "--shallow-exclude=v2", src, "bad")
	reject(t, d, "clone", "--git", "--shallow-since=not-a-date", src, "invalid")
}

func TestShallowNewTipsAndPartialSource(t *testing.T) {
	d, src, ids := depthHistory(t)
	client := filepath.Join(d, "client")
	runAt(t, d, "clone", "--git", "--depth=1", src, client)
	recordFile(t, src, "n", "next\n")
	runAt(t, client, "pull", "--ff-only")
	checkDepth(t, client, 2, true)
	other := filepath.Join(d, "other")
	runAt(t, d, "clone", "--git", client, other)
	checkDepth(t, other, 2, true)
	runAt(t, other, "remote", "set-url", "origin", src)
	runAt(t, other, "fetch", "--unshallow")
	checkDepth(t, other, 7, false)
	runAt(t, client, "commit", "--amend", "-m", "edited")
	reject(t, client, "push", "origin", "main")
	runAt(t, client, "push", "origin", "HEAD:side")
	equal(t, git(t, src, "rev-parse", "side^"), ids[5])
	git(t, src, "fsck", "--strict")
}

func TestShallowRejectInvalid(t *testing.T) {
	d, src, ids := depthHistory(t)
	b := boundary{ids[2]: true}
	for _, row := range []string{"unshallow " + ids[0], "shallow bad", "shallow " + zeroID, "bogus " + ids[0]} {
		if err := b.readChanges(strings.NewReader(packet(row+"\n")+"0001"), b, delimiterPacket); err == nil {
			t.Fatal(row)
		}
	}
	save(t, src, ".git/shallow", "invalid\n")
	reject(t, src, "fsck")
	save(t, src, ".git/shallow", ids[5]+"\n")
	reject(t, src, "commit", "--amend", "--no-edit")
	if err := os.Remove(filepath.Join(src, ".git", "shallow")); err != nil {
		t.Fatal(err)
	}
	reject(t, d, "clone", "--depth=-2", src, "bad")
	if exists(filepath.Join(d, "bad")) {
		t.Fatal("invalid depth created checkout")
	}
}
