package vcs

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUtilityStash(t *testing.T) {
	_, src := projectFixture(t)
	save(t, src, "root", "stage\n")
	runAt(t, src, "add", "root")
	save(t, src, "root", "work\n")
	save(t, src, "dir/new", "extra")
	runAt(t, src, "stash", "push", "-u", "-m", "manual")
	equal(t, git(t, src, "status", "--porcelain"), "")
	equal(t, runAt(t, src, "stash", "list"), git(t, src, "stash", "list"))
	equal(t, git(t, src, "show", "stash^2:root"), "stage")
	equal(t, git(t, src, "show", "stash^3:dir/new"), "extra")
	git(t, src, "stash", "pop", "--index")
	equal(t, contents(t, src, "root"), "work\n")
	equal(t, git(t, src, "show", ":root"), "stage")
	git(t, src, "stash", "push", "-u", "-m", "native")
	runAt(t, src, "stash", "pop", "--index")
	equal(t, contents(t, src, "root"), "work\n")
	equal(t, git(t, src, "show", ":root"), "stage")
	equal(t, contents(t, src, "dir/new"), "extra")
	equal(t, git(t, src, "stash", "list"), "")
	runAt(t, src, "stash", "push", "-k")
	equal(t, contents(t, src, "root"), "stage\n")
	runAt(t, src, "stash", "push", "-m", "second")
	runAt(t, src, "stash", "drop", "stash@{1}")
	equal(t, runAt(t, src, "stash", "list"), "stash@{0}: On main: second")
	equal(t, runAt(t, src, "stash", "show", "--name-only"), "root")
	save(t, src, "root", "local")
	reject(t, src, "stash", "pop")
	equal(t, contents(t, src, "root"), "local")
	runAt(t, src, "stash", "clear")
	git(t, src, "fsck", "--strict")
}
func TestUtilityStashConflict(t *testing.T) {
	_, src := projectFixture(t)
	save(t, src, "root", "line one\n")
	runAt(t, src, "stash")
	recordFile(t, src, "root", "other update\n")
	reject(t, src, "stash", "pop")
	if runAt(t, src, "ls-files", "-u") == "" || git(t, src, "stash", "list") == "" {
		t.Fatal("lost conflict or stash")
	}
}
func TestUtilityClean(t *testing.T) {
	_, src := projectFixture(t)
	recordFile(t, src, ".gitignore", "*.ignore\n")
	save(t, src, "file", "plain")
	save(t, src, "sub/file", "nested")
	save(t, src, "secret.ignore", "preserve")
	runAt(t, src, "init", "--bare", "inside.git")
	runAt(t, src, "init", "--git", "sub/repo")
	save(t, src, "sub/repo/file", "nested repo")
	reject(t, src, "clean")
	equal(t, runAt(t, src, "clean", "-n"), "Would remove file")
	runAt(t, src, "clean", "-fd")
	for _, p := range []string{"file", "sub/file"} {
		if exists(filepath.Join(src, p)) {
			t.Fatal("not cleaned", p)
		}
	}
	equal(t, contents(t, src, "secret.ignore"), "preserve")
	equal(t, contents(t, src, "sub/repo/file"), "nested repo")
	if !exists(filepath.Join(src, "inside.git", "HEAD")) {
		t.Fatal("clean removed nested bare repository")
	}
	runAt(t, src, "clean", "-fX")
	if exists(filepath.Join(src, "secret.ignore")) {
		t.Fatal("ignored file remains")
	}
	equal(t, contents(t, src, "root"), "base\n")
}
func TestUtilitySearch(t *testing.T) {
	_, src := projectFixture(t)
	id := recordFile(t, src, "file", "one\ntwo\nthree\n")
	recordFile(t, src, "file", "one\nTWO\nthree\n")
	runAt(t, src, "mv", "file", "renamed")
	runAt(t, src, "commit", "-m", "rename")
	for _, args := range [][]string{{"grep", "-in", "two"}, {"grep", "-c", "one", "HEAD"}, {"grep", "-F", "--cached", "TWO"}, {"grep", "-n", "one", "--", "renamed"}} {

		equal(t, runAt(t, src, args...), git(t, src, args...))
	}
	equal(t, runAt(t, src, "grep", "-F", "two", id), id+":file:two")
	save(t, src, "renamed", "different\nTWO\nthree\n")
	equal(t, runAt(t, src, "grep", "--cached", "one"), "renamed:one")
	reject(t, src, "grep", "does-not-exist")
	getIDs := func(s string) string {
		var ids []string
		for _, line := range strings.Split(s, "\n") {
			f := strings.Fields(line)
			if len(f) == 4 && validOID(f[0]) {
				ids = append(ids, strings.Join(f[:3], " "))
			}
		}
		return strings.Join(ids, "\n")
	}
	args := []string{"blame", "--line-porcelain", "HEAD", "--", "renamed"}
	got := getIDs(runAt(t, src, args...))
	if !strings.HasPrefix(got, id) {
		t.Fatal("rename history lost", got)
	}
	equal(t, got, getIDs(git(t, src, args...)))
	if !strings.HasPrefix(runAt(t, src, "blame", "-L", "1,1", "renamed"), "00000000") {
		t.Fatal("working copy not blamed")
	}
}
func TestUtilityBisect(t *testing.T) {
	_, src := projectFixture(t)
	commits := []string{}
	for n := 0; n < 10; n++ {
		commits = append(commits, recordFile(t, src, "num", fmt.Sprint(n)))
	}
	out := runAt(t, src, "bisect", "start", "HEAD", commits[0])
	for i := 0; i < 6 && !strings.Contains(out, "first bad"); i++ {
		action := "good"
		if contents(t, src, "num") >= "6" {
			action = "bad"
		}
		out = runAt(t, src, "bisect", action)
	}
	if !strings.HasPrefix(out, commits[6]+" is the first bad commit") {
		t.Fatal(out)
	}
	if !strings.Contains(runAt(t, src, "bisect", "log"), "bisect bad") {
		t.Fatal("bad log")
	}
	runAt(t, src, "bisect", "reset")
	equal(t, git(t, src, "branch", "--show-current"), "main")
	equal(t, contents(t, src, "num"), "9")
	runAt(t, src, "bisect", "start", "--no-checkout", "HEAD", commits[0])
	runAt(t, src, "bisect", "skip")
	equal(t, git(t, src, "branch", "--show-current"), "main")
	runAt(t, src, "bisect", "reset")
}
func TestUtilityBisectRun(t *testing.T) {
	d, src := projectFixture(t)
	base := git(t, src, "rev-parse", "HEAD")
	for _, x := range []string{"1", "2", "3"} {
		recordFile(t, src, "num", x)
	}
	bad := recordFile(t, src, "root", "bad\n")
	for _, x := range []string{"4", "5", "6"} {
		recordFile(t, src, "num", x)
	}
	runAt(t, src, "bisect", "start", "HEAD", base)
	if got := runAt(t, src, "bisect", "run", "git", "grep", "-q", "base", "--", "root"); !strings.Contains(got, bad+" is the first bad commit") {
		t.Fatal(got, d)
	}
	runAt(t, src, "bisect", "reset")
}
func TestExchangeArchive(t *testing.T) {
	d, src := projectFixture(t)
	recordFile(t, src, ".gitattributes", "root export-ignore\n")
	recordFile(t, src, "nested/file", "archived")
	zipPath := filepath.Join(d, "demo.zip")
	runAt(t, src, "archive", "-o", zipPath, "--prefix=demo/", "HEAD")
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 2 {
		t.Fatal("ignored file was exported")
	}
	f, err := z.Open("demo/nested/file")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, string(data), "archived")
	archive := filepath.Join(d, "out.tar.gz")
	runAt(t, src, "archive", "--output", archive, "HEAD", "nested")
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, h.Name, "nested/file")
	reject(t, src, "archive", "--prefix=../", "HEAD")
	reject(t, src, "archive", "-o", zipPath, "HEAD")
}
func TestExchangeBundle(t *testing.T) {
	d, src := projectFixture(t)
	old := git(t, src, "rev-parse", "HEAD")
	recordFile(t, src, "next", "updated")
	git(t, src, "tag", "snapshot")
	for _, v := range []string{"2", "3"} {
		path := filepath.Join(d, "out"+v+".bundle")
		runAt(t, src, "bundle", "create", "--version="+v, path, "--all")
		git(t, src, "bundle", "verify", path)
		git(t, d, "clone", path, "copy"+v)
		equal(t, contents(t, d, "copy"+v+"/next"), "updated")
		runAt(t, src, "bundle", "verify", path)
		equal(t, runAt(t, d, "bundle", "list-heads", path), git(t, d, "bundle", "list-heads", path))
	}
	native := filepath.Join(d, "native.bundle")
	git(t, src, "bundle", "create", native, "--all")
	runAt(t, d, "clone", "--git", native, "ours")
	equal(t, contents(t, d, "ours/next"), "updated")
	git(t, filepath.Join(d, "ours"), "fsck", "--strict")
	inc := filepath.Join(d, "changes.bundle")
	runAt(t, src, "bundle", "create", inc, old+"..main")
	git(t, src, "bundle", "verify", inc)
	runAt(t, d, "init", "--git", "empty")
	empty := filepath.Join(d, "empty")
	reject(t, empty, "bundle", "verify", inc)
	runAt(t, empty, "bundle", "unbundle", native)
	runAt(t, empty, "bundle", "verify", inc)
	raw := contents(t, d, "native.bundle")
	save(t, d, "corrupt.bundle", raw[:len(raw)-3])
	reject(t, src, "bundle", "verify", filepath.Join(d, "corrupt.bundle"))
}
