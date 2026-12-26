package vcs

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestV2Extensions(t *testing.T) {
	d, src := projectFixture(t)
	server := filepath.Join(d, "server")
	runAt(t, d, "clone", "--mirror", src, server)
	id := git(t, src, "rev-parse", "HEAD:root")
	tip := git(t, src, "rev-parse", "HEAD")
	local := testRepo(t, server)
	var reply bytes.Buffer
	info := packet("command=object-info\n") + "0001" + packet("size\n") + packet("type\n") + packet("oid "+id+"\n") + "0000"
	if e := local.serveV2([]byte(info), &reply); e != nil {
		t.Fatal(e)
	}
	equal(t, reply.String(), packet("size\n")+packet("type\n")+packet(id+" 5 blob\n")+"0000")
	reply.Reset()
	wait := packet("command=fetch\n") + "0001" + packet("wait-for-done\n") + packet("want-ref refs/heads/main\n") + packet("have "+tip+"\n") + "0000"
	if e := local.serveV2([]byte(wait), &reply); e != nil {
		t.Fatal(e)
	}
	equal(t, reply.String(), packet("acknowledgments\n")+packet("ACK "+tip+"\n")+"0000")
	pack := gitInput(t, src, id+"\n", "pack-objects", "--stdout")
	digest := fmt.Sprintf("%x", []byte(pack[len(pack)-20:]))
	bundle := filepath.Join(d, "seed.bundle")
	git(t, src, "bundle", "create", bundle, "--all")
	var packs, bundles atomic.Int32
	handler := local.handler(false)
	httpd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/pack":
			if packs.Add(1) == 1 {
				w.Header().Set("Content-Length", fmt.Sprint(len(pack)))
				fmt.Fprint(w, pack[:10])
				return
			}
			fmt.Fprint(w, pack)
		case "/seed":
			bundles.Add(1)
			http.ServeFile(w, req, bundle)
		default:
			handler.ServeHTTP(w, req)
		}
	}))
	defer httpd.Close()
	runAt(t, server, "config", "uploadpack.blobPackfileUri", id+" "+digest+" "+httpd.URL+"/pack")
	url := httpd.URL + "/repo.git"
	dst := filepath.Join(d, "via-pack")
	runAt(t, d, "clone", "--git", url, dst)
	equal(t, contents(t, dst, "root"), "base\n")
	git(t, dst, "fsck", "--strict")
	if packs.Load() != 2 {
		t.Fatalf("pack requests: %d", packs.Load())
	}
	runAt(t, server, "config", "bundle.version", "1")
	runAt(t, server, "config", "bundle.mode", "all")
	runAt(t, server, "config", "bundle.base.uri", httpd.URL+"/seed")
	for _, mode := range []string{"explicit", "automatic"} {
		dst = filepath.Join(d, mode)
		if mode == "explicit" {
			runAt(t, d, "clone", "--git", "--bundle-uri="+bundle, url, dst)
		} else {
			runAt(t, d, "-c", "transfer.bundleURI=true", "clone", "--git", url, dst)
		}
		equal(t, git(t, dst, "rev-parse", "refs/bundles/main"), tip)
		equal(t, git(t, dst, "rev-parse", "HEAD"), tip)
		git(t, dst, "fsck", "--strict")
	}
	if bundles.Load() != 1 {
		t.Fatal("missing bundle discovery")
	}
	s := wireSession{http: &httpPeer{location: url}}
	for _, raw := range []string{"file:///tmp/x", "https://different.invalid/pack", "//localhost/pack", "http://user@host/"} {
		if _, e := s.peerURI(raw); e == nil {
			t.Fatal(raw)
		}
	}
	if e := s.receivePackURI(testRepo(t, dst), strings.Repeat("0", 40)+" "+httpd.URL+"/pack"); e == nil {
		t.Fatal("wrong digest accepted")
	}
}
func TestGitReceivesSignedPush(t *testing.T) {
	d, src := signingFixture(t, "ssh")
	bare := filepath.Join(d, "repo.git")
	git(t, d, "init", "--bare", "-b", "main", bare)
	git(t, bare, "config", "gpg.ssh.allowedSignersFile", filepath.ToSlash(filepath.Join(d, "allowed")))
	git(t, bare, "config", "receive.certNonceSeed", "temporary-seed")
	git(t, bare, "config", "receive.advertisePushOptions", "true")
	installTestHook(t, bare, "pre-receive", "echo \"$GIT_PUSH_CERT_STATUS $GIT_PUSH_CERT_NONCE_STATUS $GIT_PUSH_OPTION_0\" > result")
	t.Setenv("REVFLOE_SSH", processFixture(t, "ssh"))
	t.Setenv("REVFLOE_TEST_BARE", bare)
	t.Setenv("REVFLOE_TEST_EXIT", "")
	t.Setenv("REVFLOE_HTTP_PASSWORD", "")
	runAt(t, src, "remote", "add", "peer", "git@git.example.org:team/repo.git")
	runAt(t, src, "push", "--signed", "-o", "check", "peer", "main")
	equal(t, strings.TrimSpace(contents(t, bare, "result")), "G OK check")
	equal(t, git(t, bare, "rev-parse", "main"), git(t, src, "rev-parse", "main"))
}
func TestHookCheckoutMergeAndConflictOutput(t *testing.T) {
	_, d := projectFixture(t)
	installTestHook(t, d, "post-checkout", "echo \"$3\" > checkout-seen")
	installTestHook(t, d, "post-merge", "echo \"$1\" > merge-seen")
	runAt(t, d, "switch", "-c", "topic")
	recordFile(t, d, "root", "change\n")
	runAt(t, d, "switch", "main")
	runAt(t, d, "merge", "topic")
	equal(t, strings.TrimSpace(contents(t, d, "checkout-seen")), "1")
	equal(t, strings.TrimSpace(contents(t, d, "merge-seen")), "0")
	recordFile(t, d, "root", "ours\n")
	runAt(t, d, "switch", "topic")
	recordFile(t, d, "root", "theirs\n")
	reject(t, d, "merge", "main")
	compareCommands(t, d, "status --porcelain=v2 -z --branch")
	if _, e := os.Stat(filepath.Join(d, "root")); e != nil {
		t.Fatal(e)
	}
}
