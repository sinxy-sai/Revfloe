package vcs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func projectFixture(t *testing.T) (string, string) {
	t.Helper()
	d := lab(t)
	src := filepath.Join(d, "source")
	runAt(t, d, "init", "--git", "-b", "main", src)
	recordFile(t, src, "root", "base\n")
	return d, src
}
func TestProjectWorktrees(t *testing.T) {
	d, src := projectFixture(t)
	wt := filepath.Join(d, "linked")
	runAt(t, src, "worktree", "add", "-b", "linked", wt)
	equal(t, git(t, wt, "branch", "--show-current"), "linked")
	id := recordFile(t, wt, "file", "new")
	equal(t, git(t, src, "rev-parse", "linked"), id)
	equal(t, runAt(t, src, "status", "-s"), "")
	reject(t, src, "switch", "linked")
	runAt(t, src, "remote", "add", "self", src)
	reject(t, src, "fetch", "self", "+main:refs/heads/linked")
	equal(t, git(t, wt, "rev-parse", "HEAD"), id)
	reject(t, wt, "switch", "main")
	reject(t, src, "worktree", "add", filepath.Join(d, "other"), "linked")
	runAt(t, src, "worktree", "lock", "--reason", "busy", wt)
	reject(t, src, "worktree", "remove", wt)
	runAt(t, src, "worktree", "unlock", wt)
	if !strings.Contains(runAt(t, src, "worktree", "list", "--porcelain"), "branch refs/heads/linked") {
		t.Fatal("missing registration")
	}
	save(t, wt, "file", "edited")
	reject(t, src, "worktree", "remove", wt)
	equal(t, contents(t, wt, "file"), "edited")
	save(t, wt, "file", "new")
	runAt(t, src, "worktree", "remove", wt)
	if exists(wt) {
		t.Fatal("worktree left behind")
	}
	git(t, src, "worktree", "add", "--detach", wt)
	equal(t, runAt(t, wt, "status", "-s"), "")
	second := recordFile(t, wt, "file", "native")
	equal(t, git(t, wt, "rev-parse", "HEAD"), second)
	git(t, src, "fsck", "--strict")
}
func TestProjectSparse(t *testing.T) {
	_, src := projectFixture(t)
	for _, name := range []string{"a/first", "a/sub/n", "a/two/p", "b/second"} {
		save(t, src, name, name)
	}
	runAt(t, src, "add", "-A")
	runAt(t, src, "commit", "-m", "dirs")
	runAt(t, src, "sparse-checkout", "set", "a/sub")
	equal(t, runAt(t, src, "sparse-checkout", "list"), "a/sub")
	equal(t, git(t, src, "sparse-checkout", "list"), "a/sub")
	for _, p := range []string{"root", "a/first", "a/sub/n"} {
		if !exists(filepath.Join(src, p)) {
			t.Fatal("missing", p)
		}
	}
	if exists(filepath.Join(src, "a/two/p")) || exists(filepath.Join(src, "b/second")) {
		t.Fatal("not sparse")
	}
	equal(t, runAt(t, src, "ls-files", "-t"), git(t, src, "ls-files", "-t"))
	runAt(t, src, "sparse-checkout", "add", "b")
	equal(t, contents(t, src, "b/second"), "b/second")
	save(t, src, "b/second", "local")
	reject(t, src, "sparse-checkout", "set", "a")
	equal(t, contents(t, src, "b/second"), "local")
	save(t, src, "b/second", "b/second")
	runAt(t, src, "sparse-checkout", "disable")
	equal(t, git(t, src, "status", "--porcelain"), "")
	equal(t, contents(t, src, "a/two/p"), "a/two/p")
	git(t, src, "sparse-checkout", "set", "b")
	runAt(t, src, "sparse-checkout", "set", "--no-cone", "/a/*")
	equal(t, contents(t, src, "a/first"), "a/first")
	runAt(t, src, "sparse-checkout", "disable")
}
func TestProjectSymlinks(t *testing.T) {
	d, src := projectFixture(t)
	git(t, src, "config", "core.symlinks", "false")
	save(t, src, "link", "root")
	id := git(t, src, "hash-object", "-w", "link")
	git(t, src, "update-index", "--add", "--cacheinfo", "120000,"+id+",link")
	git(t, src, "commit", "-m", "link")
	equal(t, runAt(t, src, "status", "-s"), "")
	if err := os.Symlink("root", filepath.Join(d, "probe")); err != nil {
		runAt(t, src, "reset", "--hard", "HEAD")
		equal(t, contents(t, src, "link"), "root")
		return
	}
	runAt(t, src, "config", "core.symlinks", "true")
	runAt(t, src, "reset", "--hard", "HEAD")
	dest, err := os.Readlink(filepath.Join(src, "link"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, dest, "root")
	equal(t, runAt(t, src, "status", "-s"), "")
	runAt(t, src, "rm", "link")
	equal(t, contents(t, src, "root"), "base\n")
	runAt(t, src, "reset", "--hard", "HEAD")
	equal(t, git(t, src, "status", "--porcelain"), "")
}
func TestProjectSubmoduleURL(t *testing.T) {
	d, src := projectFixture(t)
	runAt(t, src, "remote", "add", "upstream", "https://example.org/team/super.git")
	r, err := openRepo(src, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.moduleURL(moduleSpec{url: filepath.ToSlash(d)}); err == nil {
		t.Fatal("network parent accepted local URL")
	}
	got, err := r.moduleURL(moduleSpec{url: "../sibling.git"})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got, "https://example.org/team/sibling.git")
}
func TestProjectSubmodule(t *testing.T) {
	d, src := projectFixture(t)
	child := filepath.Join(d, "lib")
	runAt(t, d, "init", "--git", "-b", "main", child)
	first := recordFile(t, child, "api", "one")
	runAt(t, src, "submodule", "add", "-b", "main", child, "deps/lib")
	runAt(t, src, "commit", "-m", "dependency")
	if !strings.HasPrefix(git(t, src, "ls-files", "-s", "deps/lib"), "160000 "+first) {
		t.Fatal("missing gitlink")
	}
	git(t, src, "submodule", "status")
	second := recordFile(t, child, "api", "two")
	client := filepath.Join(d, "client")
	runAt(t, d, "clone", "--git", "--recurse-submodules", src, client)
	equal(t, contents(t, client, "deps/lib/api"), "one")
	equal(t, runAt(t, client, "status", "-s"), "")
	equal(t, git(t, client, "status", "--porcelain"), "")
	runAt(t, client, "submodule", "update", "--remote", "--recursive")
	equal(t, contents(t, client, "deps/lib/api"), "two")
	equal(t, runAt(t, client, "submodule", "status"), "+"+second+" deps/lib")
	if !strings.Contains(runAt(t, client, "diff"), "Subproject commit "+second) {
		t.Fatal("missing submodule diff")
	}
	runAt(t, client, "add", "-A")
	equal(t, runAt(t, client, "ls-files", "-s"), git(t, client, "ls-files", "-s"))
	runAt(t, client, "commit", "-m", "updated pin")
	git(t, client, "fsck", "--strict")
	git(t, d, "-c", "protocol.file.allow=always", "clone", "--recurse-submodules", src, "native")
	native := filepath.Join(d, "native")
	equal(t, runAt(t, native, "submodule", "status"), " "+first+" deps/lib")
	equal(t, runAt(t, native, "status", "-s"), "")
	runAt(t, native, "submodule", "sync")
	runAt(t, native, "submodule", "update", "--remote")
	equal(t, contents(t, native, "deps/lib/api"), "two")
	save(t, native, "deps/lib/api", "my change")
	reject(t, native, "submodule", "update")
	equal(t, contents(t, native, "deps/lib/api"), "my change")
}
func TestPartialLocal(t *testing.T) {
	d, src := projectFixture(t)
	id := git(t, src, "rev-parse", "HEAD:root")
	recordFile(t, src, "root", "abcdefghij")
	head := git(t, src, "rev-parse", "HEAD:root")
	client := filepath.Join(d, "client")
	runAt(t, d, "clone", "--git", "--filter=blob:none", "--no-checkout", src, client)
	if got := runAt(t, client, "promisor", "list"); !strings.Contains(got, id) || !strings.Contains(got, head) {
		t.Fatalf("wanted %s %s, got %s", id, head, got)
	}
	git(t, client, "fsck", "--strict")
	runAt(t, client, "fsck", "--full")
	equal(t, runAt(t, client, "cat-file", "-p", id), "base")
	equal(t, runAt(t, client, "promisor", "list"), head)
	runAt(t, client, "reset", "--hard", "HEAD")
	equal(t, contents(t, client, "root"), "abcdefghij")
	equal(t, runAt(t, client, "promisor", "list"), "")
	recordFile(t, src, "root", "third")
	runAt(t, client, "fetch")
	if runAt(t, client, "promisor", "list") == "" {
		t.Fatal("missing persisted filter")
	}
	runAt(t, client, "promisor", "fetch")
	equal(t, runAt(t, client, "promisor", "list"), "")
	limited := filepath.Join(d, "limit")
	runAt(t, d, "clone", "-n", "--git", "--filter=blob:limit=8", src, limited)
	equal(t, runAt(t, limited, "promisor", "list"), head)
	runAt(t, limited, "fetch", "--refetch", "--no-filter")
	equal(t, runAt(t, limited, "promisor", "list"), "")
	reject(t, d, "clone", "--filter=tree:-1", src, "bad")
}
func TestPartialSparseClone(t *testing.T) {
	d, src := projectFixture(t)
	recordFile(t, src, "big/data", "large")
	other := git(t, src, "rev-parse", "HEAD:big/data")
	client := filepath.Join(d, "minimal")
	runAt(t, d, "clone", "--git", "--filter=blob:none", "--sparse", "--depth=1", src, client)
	equal(t, contents(t, client, "root"), "base\n")
	equal(t, runAt(t, client, "promisor", "list"), other)
	runAt(t, client, "fsck", "--full")
	if exists(filepath.Join(client, "big/data")) {
		t.Fatal("sparse directory materialized")
	}
	t.Setenv("GIT_NO_LAZY_FETCH", "1")
	reject(t, client, "sparse-checkout", "set", "big")
	if exists(filepath.Join(client, "big/data")) {
		t.Fatal("failed checkout published work")
	}
	t.Setenv("GIT_NO_LAZY_FETCH", "0")
	runAt(t, client, "sparse-checkout", "set", "big")
	equal(t, contents(t, client, "big/data"), "large")
	equal(t, git(t, client, "status", "--porcelain"), "")
}
func TestPartialWire(t *testing.T) {
	d, src := projectFixture(t)
	older := git(t, src, "rev-parse", "HEAD:root")
	recordFile(t, src, "root", "newer")
	git(t, src, "config", "uploadpack.allowFilter", "true")
	git(t, src, "config", "uploadpack.allowReachableSHA1InWant", "true")
	bare := filepath.Join(d, "bare.git")
	git(t, d, "clone", "--bare", src, bare)
	r, err := openRepo(bare, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(r.handler(false))
	defer srv.Close()
	t.Setenv("REVFLOE_SSH", processFixture(t, "ssh"))
	t.Setenv("REVFLOE_TEST_BARE", filepath.Join(src, ".git"))
	for _, v := range []string{"0", "1", "2"} {
		t.Run(v, func(t *testing.T) {
			save(t, d, ".gitconfig", "[protocol]\nversion="+v+"\n")
			client := filepath.Join(d, "ssh"+v)
			runAt(t, d, "clone", "--git", "--filter=blob:none", "git@git.example.org:team/repo.git", client)
			equal(t, contents(t, client, "root"), "newer")
			equal(t, runAt(t, client, "promisor", "list"), older)
			equal(t, runAt(t, client, "cat-file", "-p", older), "base")
			peer := filepath.Join(d, "peer"+v)
			git(t, d, "clone", "--filter=blob:none", "--no-checkout", srv.URL+"/repo.git", peer)
			if !strings.Contains(git(t, peer, "rev-list", "--objects", "--missing=print", "HEAD"), "?"+older) {
				t.Fatal("filter ignored")
			}
			equal(t, git(t, peer, "cat-file", "-p", older), "base")
			runAt(t, peer, "reset", "--hard", "HEAD")
			equal(t, contents(t, peer, "root"), "newer")
		})
	}
}
func TestLFSObjects(t *testing.T) {
	d, src := projectFixture(t)
	payload := strings.Repeat("data\x00\n", 10000)
	runAt(t, src, "lfs", "track", "*.dat")
	runAt(t, src, "add", ".gitattributes")
	recordFile(t, src, "big.dat", payload)
	raw := git(t, src, "show", "HEAD:big.dat") + "\n"
	p, ok := parseLFS([]byte(raw))
	if !ok || p.Size != int64(len(payload)) {
		t.Fatal("invalid pointer")
	}
	equal(t, runAt(t, src, "lfs", "ls-files", "--name-only"), "big.dat")
	runAt(t, src, "lfs", "fsck")
	bare := filepath.Join(d, "remote.git")
	runAt(t, d, "init", "--bare", "-b", "main", bare)
	runAt(t, src, "remote", "add", "origin", bare)
	runAt(t, src, "push", "-u", "origin", "main")
	dest := filepath.Join(d, "clone")
	runAt(t, d, "clone", "--git", bare, dest)
	equal(t, contents(t, dest, "big.dat"), payload)
	equal(t, runAt(t, dest, "status", "-s"), "")
	t.Setenv("GIT_LFS_SKIP_SMUDGE", "1")
	alt := filepath.Join(d, "alt")
	runAt(t, d, "clone", "--git", bare, alt)
	equal(t, contents(t, alt, "big.dat"), raw)
	runAt(t, alt, "lfs", "pull")
	equal(t, contents(t, alt, "big.dat"), payload)
	save(t, alt, "big.dat", "edited")
	runAt(t, alt, "lfs", "checkout")
	equal(t, contents(t, alt, "big.dat"), "edited")
	save(t, alt, ".git/lfs/objects/"+p.OID[:2]+"/"+p.OID[2:4]+"/"+p.OID, "broken")
	reject(t, alt, "lfs", "fsck")
	runAt(t, alt, "lfs", "untrack", "*.dat")
	equal(t, runAt(t, alt, "lfs", "track"), "")
	if exec.Command("git", "lfs", "version").Run() == nil {
		equal(t, git(t, src, "lfs", "ls-files", "--name-only"), "big.dat")
		git(t, src, "lfs", "fsck")
	}
}
func TestLFSServer(t *testing.T) {
	d, src := projectFixture(t)
	bare, err := initRepo(filepath.Join(d, "server.git"), "main", true, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(bare.handler(true))
	defer srv.Close()
	url := srv.URL + "/repo.git"
	runAt(t, src, "remote", "add", "origin", url)
	runAt(t, src, "lfs", "track", "*.dat")
	runAt(t, src, "add", ".gitattributes")
	payload := strings.Repeat("abc\x00", 6250)
	first := recordFile(t, src, "asset.dat", payload)
	runAt(t, src, "push", "-u", "origin", "main")
	dest := filepath.Join(d, "http-client")
	runAt(t, d, "clone", "--git", url, dest)
	equal(t, contents(t, dest, "asset.dat"), payload)
	runAt(t, dest, "lfs", "fsck")
	recordFile(t, src, "asset.dat", "new payload")
	runAt(t, src, "push")
	runAt(t, dest, "pull", "--ff-only")
	equal(t, contents(t, dest, "asset.dat"), "new payload")
	runAt(t, dest, "switch", "--detach", first)
	equal(t, contents(t, dest, "asset.dat"), payload)
	readonly := httptest.NewServer(bare.handler(false))
	defer readonly.Close()
	runAt(t, src, "remote", "add", "mirror", readonly.URL+"/repo.git")
	reject(t, src, "lfs", "push", "mirror")
	if exec.Command("git", "lfs", "version").Run() == nil {
		// lab disables system/global filters. Configure the native client
		// only inside the disposable clone before its first checkout.
		git(t, d, "clone", "--no-checkout", url, "native-lfs")
		native := filepath.Join(d, "native-lfs")
		git(t, native, "lfs", "install", "--local", "--skip-repo")
		git(t, native, "checkout", "main")
		git(t, native, "lfs", "pull")
		equal(t, contents(t, native, "asset.dat"), "new payload")
	}
}

func TestLFSBatch(t *testing.T) {
	_, src := projectFixture(t)
	r, err := openRepo(src, false)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("batch data")
	p, err := r.lfsIngest(bytes.NewReader(data), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var server *httptest.Server
	received := make(chan []byte, 1)
	verified := make(chan bool, 1)
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/lfs/objects/batch":
			var req struct {
				Operation string
				Objects   []lfsPointer
			}
			if json.NewDecoder(q.Body).Decode(&req) != nil || len(req.Objects) != 1 || req.Objects[0] != p {
				w.WriteHeader(400)
				return
			}
			fmt.Fprintf(w, `{"transfer":"basic","objects":[{"oid":"%s","size":%d,"actions":{"%s":{"href":"%s/file"},"verify":{"href":"%s/verify"}}}]}`, p.OID, p.Size, req.Operation, "http://"+q.Host, "http://"+q.Host)
		case "/file":
			if q.Method == "PUT" {
				b, _ := io.ReadAll(q.Body)
				received <- b
			} else {
				w.Write(data)
			}
		case "/verify":
			verified <- true
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	if err = r.appendConfig("lfs", "url", server.URL+"/lfs"); err != nil {
		t.Fatal(err)
	}
	if err = r.lfsTransfer(p, "origin", true); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		equal(t, string(got), string(data))
	default:
		t.Fatal("no upload")
	}
	select {
	case <-verified:
	default:
		t.Fatal("missing verification")
	}
	if err = os.Remove(r.lfsPath(p)); err != nil {
		t.Fatal(err)
	}
	if err = r.lfsTransfer(p, "origin", false); err != nil {
		t.Fatal(err)
	}
	if _, err = r.lfsIngest(strings.NewReader("bad"), &p, true); err == nil {
		t.Fatal("bad object accepted")
	}
}
