package vcs

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestLFSLockInterop(t *testing.T) {
	d, src := projectFixture(t)
	dest := filepath.Join(d, "bare.git")
	runAt(t, d, "init", "--bare", dest)
	bare, e := openRepo(dest, false)
	if e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewServer(bare.handler(true))
	defer srv.Close()
	runAt(t, src, "remote", "add", "origin", dest)
	runAt(t, src, "lfs", "lock", "root")
	reject(t, src, "lfs", "lock", "root")
	if !strings.Contains(runAt(t, src, "lfs", "locks", "--verify", "--json"), "root") {
		t.Fatal("missing lock")
	}
	runAt(t, src, "lfs", "unlock", "root")
	runAt(t, src, "remote", "set-url", "origin", srv.URL+"/repo.git")
	runAt(t, src, "lfs", "lock", "root")
	reject(t, src, "lfs", "lock", "root")
	if !strings.Contains(runAt(t, src, "lfs", "locks", "--json"), "root") {
		t.Fatal("missing HTTP lock")
	}
	runAt(t, src, "lfs", "unlock", "root")
	equal(t, runAt(t, src, "lfs", "locks"), "")
}
func TestLFSMigrateInterop(t *testing.T) {
	d := pairedRepo(t)
	recordFile(t, d, "a.bin", "first\n")
	runAt(t, d, "tag", "v1")
	second := recordFile(t, d, "a.bin", "second\n")
	save(t, d, "a.bin", "dirty")
	reject(t, d, "lfs", "migrate", "import", "--include=*.bin")
	equal(t, git(t, d, "rev-parse", "HEAD"), second)
	save(t, d, "a.bin", "second\n")
	runAt(t, d, "lfs", "migrate", "import", "--include=*.bin", "--everything")
	for _, name := range []string{"v1", "HEAD"} {
		if !strings.HasPrefix(git(t, d, "show", name+":a.bin"), lfsVersion) {
			t.Fatal("expected pointer")
		}
	}
	equal(t, contents(t, d, "a.bin"), "second\n")
	equal(t, runAt(t, d, "status", "--short"), "")
	runAt(t, d, "lfs", "migrate", "export", "--include=*.bin", "--everything")
	equal(t, git(t, d, "show", "HEAD:a.bin"), "second")
	equal(t, git(t, d, "show", "v1:a.bin"), "first")
	equal(t, git(t, d, "rev-parse", "HEAD^"), git(t, d, "rev-parse", "v1"))
	git(t, d, "fsck", "--strict")
}
