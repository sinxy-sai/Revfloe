package vcs

import (
	"bytes"
	"io"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestRevfloeServer(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--bare", "-b", "main", "origin.git")
	root := filepath.Join(dir, "origin.git")
	r, err := openRepo(root, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.handler(true))
	defer srv.Close()
	url := srv.URL + "/repo.git"
	runAt(t, dir, "clone", url, "writer")
	a, b := filepath.Join(dir, "writer"), filepath.Join(dir, "git-client")
	equal(t, runAt(t, a, "branch", "--show-current"), "main")
	prefix := strings.Repeat("same long line for delta coding\n", 2000)
	one := recordFile(t, a, "story", prefix+"first\n")
	runAt(t, a, "push")
	git(t, dir, "clone", url, b)
	equal(t, git(t, b, "rev-parse", "HEAD"), one)
	git(t, root, "gc", "--prune=now")
	save(t, b, "story", prefix+"by git\n")
	git(t, b, "add", "story")
	git(t, b, "commit", "-m", "Git client")
	git(t, b, "push", "origin", "main")
	runAt(t, a, "pull", "--ff-only")
	equal(t, contents(t, a, "story"), prefix+"by git\n")
	third := recordFile(t, a, "new", "from Revfloe\n")
	runAt(t, a, "push")
	git(t, b, "pull", "--ff-only")
	equal(t, git(t, b, "rev-parse", "HEAD"), third)
	git(t, root, "fsck", "--strict")
	readonly := httptest.NewServer(r.handler(false))
	defer readonly.Close()
	runAt(t, a, "remote", "add", "read", readonly.URL+"/repo.git")
	reject(t, a, "push", "read", "main")
	runAt(t, a, "fetch", "read")
	equal(t, runAt(t, a, "rev-parse", "read/main"), third)
	if err = r.uploadTo([]byte(packet("want "+one+"\n")+"0000"+packet("done\n")), io.Discard); err == nil {
		t.Fatal("unadvertised want accepted")
	}
	empty, err := r.pack(nil)
	if err != nil {
		t.Fatal(err)
	}
	cmd := packet(third+" "+one+" refs/heads/main\x00report-status\n") + "0000"
	_, err = r.receiveFrom(bytes.NewReader(append([]byte(cmd), empty...)))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, runAt(t, root, "rev-parse", "HEAD"), third)
}
