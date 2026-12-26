package vcs

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the actual wire format against Git's server processes over loopback.
func TestSmartHTTP(t *testing.T) {
	tmp := lab(t)
	gitExe, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git server required")
	}
	bare := filepath.Join(tmp, "origin.git")
	git(t, tmp, "init", "--bare", "-b", "main", bare)
	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		advert := req.Method == "GET"
		service := strings.TrimPrefix(req.URL.Path, "/origin.git/")
		if advert {
			service = req.URL.Query().Get("service")
		}
		if service != "git-upload-pack" && service != "git-receive-pack" {
			http.Error(w, "bad service", 400)
			return
		}
		args := []string{strings.TrimPrefix(service, "git-"), "--stateless-rpc"}
		suffix := "result"
		if advert {
			args = append(args, "--advertise-refs")
			suffix = "advertisement"
		}
		cmd := exec.Command(gitExe, append(args, bare)...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(), "GIT_PROTOCOL="+req.Header.Get("Git-Protocol"))
		if !advert {
			cmd.Stdin = req.Body
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data, err := cmd.Output()
		if err != nil {
			t.Errorf("server %s: %v %s", service, err, stderr.String())
			http.Error(w, "server error", 500)
			return
		}
		w.Header().Set("Content-Type", "application/x-"+service+"-"+suffix)
		if advert {
			fmt.Fprint(w, packet("# service="+service+"\n")+"0000")
		}
		w.Write(data)
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	location := srv.URL + "/origin.git"
	a, b := filepath.Join(tmp, "a"), filepath.Join(tmp, "b")
	runAt(t, tmp, "init", "--git", "-b", "main", a)
	runAt(t, a, "remote", "add", "origin", location)
	for i := range 4 {
		recordFile(t, a, "file", strings.Repeat("shared content\n", 1500)+fmt.Sprint(i))
	}
	runAt(t, a, "push", "-u", "origin", "main")
	initial := git(t, bare, "rev-parse", "main")
	git(t, bare, "gc", "--prune=now")
	for _, protocol := range []string{"0", "1", "2"} {
		t.Run("depth"+protocol, func(t *testing.T) {
			save(t, tmp, ".gitconfig", "[protocol]\nversion="+protocol+"\n")
			dst := filepath.Join(tmp, "depth"+protocol)
			runAt(t, tmp, "clone", "--git", "--depth=1", location, dst)
			checkDepth(t, dst, 1, true)
			runAt(t, dst, "fetch", "--deepen=1")
			checkDepth(t, dst, 2, true)
			runAt(t, dst, "fetch", "--unshallow")
			checkDepth(t, dst, 4, false)
		})
	}
	runAt(t, tmp, "clone", location, b)
	equal(t, runAt(t, b, "rev-parse", "HEAD"), initial)
	equal(t, contents(t, b, "file"), contents(t, a, "file"))
	next := recordFile(t, b, "binary", "x\x00y\r\n")
	runAt(t, b, "push")
	equal(t, git(t, bare, "rev-parse", "HEAD"), next)
	runAt(t, a, "pull", "--ff-only")
	equal(t, contents(t, a, "binary"), "x\x00y\r\n")
	git(t, a, "fsck", "--strict")
	git(t, bare, "fsck", "--strict")
}

func TestPureGoAndMalformedData(t *testing.T) {
	tmp := lab(t)
	t.Setenv("PATH", tmp)
	runAt(t, tmp, "init", "--bare", "-b", "main", "remote")
	runAt(t, tmp, "clone", "remote", "work")
	work := filepath.Join(tmp, "work")
	recordFile(t, work, "items/test", "test\n")
	runAt(t, work, "push")
	runAt(t, tmp, "clone", "remote", "other")
	equal(t, contents(t, tmp, "other/items/test"), "test\n")
	r, err := openRepo(work, false)
	if err != nil {
		t.Fatal(err)
	}
	_, id, err := r.head()
	if err != nil {
		t.Fatal(err)
	}
	pack, err := r.pack([]string{id})
	if err != nil {
		t.Fatal(err)
	}
	pack[len(pack)-1] ^= 1
	if r.unpack(pack) == nil {
		t.Fatal("bad pack checksum accepted")
	}
	if _, err = decodeTree(append([]byte("100644 ../escape\x00"), make([]byte, 20)...)); err == nil {
		t.Fatal("unsafe tree accepted")
	}
	if _, err = applyDelta(object{"blob", []byte("abc")}, []byte{3, 1, 0x91, 4, 1}); err == nil {
		t.Fatal("bad delta accepted")
	}
	save(t, work, ".revfloe/objects/"+id[:2]+"/"+id[2:], "bad")
	reject(t, work, "fsck")
}

func TestLegacyRevfloeIndex(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init")
	save(t, dir, "readme", "initial")
	runAt(t, dir, "add", "readme")
	b := contents(t, dir, ".revfloe/index")
	save(t, dir, ".revfloe/index", b[:len(b)-20])
	equal(t, runAt(t, dir, "ls-files"), "readme")
	runAt(t, dir, "add", ".")
	runAt(t, dir, "commit", "-m", "from earlier Revfloe")
	git(t, dir, "--git-dir=.revfloe", "fsck", "--strict")
}

func TestRefusalLeavesWorktreeUnchanged(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "-b", "main")
	recordFile(t, dir, "a", "main")
	runAt(t, dir, "switch", "-c", "topic")
	recordFile(t, dir, "a", "topic")
	runAt(t, dir, "switch", "main")
	save(t, dir, ".revfloe/HEAD.lock", "held")
	reject(t, dir, "switch", "topic")
	equal(t, contents(t, dir, "a"), "main")
	equal(t, contents(t, dir, ".revfloe/HEAD.lock"), "held")
	equal(t, runAt(t, dir, "status", "--short"), "")
}

func TestNoLegacyDirectory(t *testing.T) {
	dir := lab(t)
	save(t, dir, ".minigit/HEAD", "ref: refs/heads/old\n")
	reject(t, dir, "status")
	runAt(t, dir, "init", "-b", "main")
	equal(t, runAt(t, dir, "branch", "--show-current"), "main")
}
