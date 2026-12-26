package vcs

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestSHA256Transfers(t *testing.T) {
	d := lab(t)
	src := filepath.Join(d, "src")
	bare := filepath.Join(d, "server.git")
	runAt(t, d, "init", "--git", "--object-format=sha256", "-b", "main", src)
	runAt(t, d, "init", "--bare", "--object-format=sha256", "-b", "main", bare)
	tip := recordFile(t, src, "file", "text\n")
	runAt(t, src, "remote", "add", "origin", bare)
	runAt(t, src, "push", "origin", "main")
	b := filepath.Join(d, "all.bundle")
	runAt(t, src, "bundle", "create", b, "--all")
	git(t, src, "bundle", "verify", b)
	runAt(t, src, "bundle", "verify", b)
	dst := filepath.Join(d, "bundle")
	runAt(t, d, "clone", "--git", b, dst)
	equal(t, git(t, dst, "rev-parse", "HEAD"), tip)
	srv := httptest.NewServer(testRepo(t, bare).handler(true))
	defer srv.Close()
	url := srv.URL + "/repo.git"
	for _, v := range []string{"0", "1", "2"} {
		save(t, d, ".gitconfig", "[protocol]\n version = "+v+"\n")
		dst = filepath.Join(d, "client"+v)
		runAt(t, d, "clone", "--git", url, dst)
		equal(t, git(t, dst, "rev-parse", "HEAD"), tip)
		tip = recordFile(t, dst, "net", v)
		runAt(t, dst, "push", "origin", "main")
		equal(t, git(t, bare, "rev-parse", "HEAD"), tip)
		git(t, d, "clone", url, dst+"-git")
		equal(t, runAt(t, dst+"-git", "rev-parse", "HEAD"), tip)
	}
	runAt(t, d, "init", "--git", "wrong")
	wrong := filepath.Join(d, "wrong")
	runAt(t, wrong, "remote", "add", "net", url)
	runAt(t, wrong, "remote", "add", "local", src)
	reject(t, wrong, "fetch", "net")
	reject(t, wrong, "fetch", "local")
	reject(t, d, "clone", "--object-format=sha1", url, "mismatch")
}
func TestParallelStorage(t *testing.T) {
	_, d := projectFixture(t)
	runAt(t, d, "config", "checkout.workers", "4")
	runAt(t, d, "config", "checkout.thresholdForParallelism", "2")
	runAt(t, d, "branch", "old")
	for i := 0; i < 48; i++ {
		save(t, d, fmt.Sprintf("bulk/f%03d", i), strings.Repeat("common\n", 1000)+fmt.Sprint(i))
	}
	runAt(t, d, "add", "bulk")
	runAt(t, d, "commit", "-m", "bulk")
	runAt(t, d, "switch", "old")
	runAt(t, d, "switch", "main")
	equal(t, runAt(t, d, "status", "-s"), "")
	equal(t, contents(t, d, "bulk/f042"), strings.Repeat("common\n", 1000)+"42")
	var a, b bytes.Buffer
	for _, z := range []struct {
		n   string
		out *bytes.Buffer
	}{{"1", &a}, {"4", &b}} {
		if err := Run([]string{"-C", d, "pack-objects", "--all", "--stdout", "--delta-base-offset", "--threads", z.n}, z.out); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("parallel compression changed pack bytes")
	}
	runAt(t, d, "repack", "-ad", "--threads=4")
	git(t, d, "fsck", "--strict")
	reject(t, d, "repack", "--threads=33")
}
