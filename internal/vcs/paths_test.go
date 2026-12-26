package vcs

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPortablePathPolicy(t *testing.T) {
	r := &repo{pathRules: &pathPolicy{fold: true, compose: true, ntfs: true, hfs: true}}
	for _, bad := range []string{"../outside", "a/../../b", "a/./b", "a//b", "C:/a", "D:x", "/x", "a\\b", ".GIT/config", "d/.RevFloe/HEAD", "d/.gi\u200ct/index", "git~1/config", "revflo~1/index", "folder/.git. /config", "a::$DATA", "con", "folder/aux.txt", "CONIN$", "lpt9.dat", "COM¹", "file.", "a /name", "a?b", "b\nc", "bad\xff"} {
		if err := r.validatePath(bad); err == nil {
			t.Errorf("unsafe path accepted: %q", bad)
		}
	}
	for _, good := range []string{"文档/a.txt", ".gitignore", ".github/workflows/ci.yml", "x/compile", "d/com10", "temp/test file"} {
		if err := r.validatePath(good); err != nil {
			t.Error(err)
		}
	}
	for _, pair := range [][2]string{{"File", "FILE"}, {"Dir/x", "dir/y"}, {"a", "a/b"}, {"café.txt", "cafe\u0301.txt"}, {"K/a", "K/A"}} {
		if r.checkSnapshot(snapshot{pair[0]: {}, pair[1]: {}}) == nil {
			t.Errorf("accepted collision: %v", pair)
		}
	}
}
func TestParentProtection(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	save(t, d, "inner/.git/config", "")
	save(t, d, "inner/notes", "private")
	recordFile(t, d, "tracked/project.txt", "one")
	save(t, d, "tracked/.git/config", "")
	reject(t, d, "add", ".")
	equal(t, runAt(t, d, "ls-files"), "tracked/project.txt")
	reject(t, d, "add", "inner/notes")
	reject(t, d, "add", "inner")
	reject(t, d, "add", ".git/config")
	outside := t.TempDir()
	save(t, outside, "external", "private")
	reject(t, d, "add", filepath.Join(outside, "external"))
	if err := os.Symlink(outside, filepath.Join(d, "link")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		t.Log("directory symlink not available", err)
		return
	}
	reject(t, d, "add", "link/external")
	equal(t, runAt(t, d, "ls-files"), "tracked/project.txt")
	equal(t, contents(t, outside, "external"), "private")
}

func TestWorkingTreePathRules(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	runAt(t, d, "config", "core.precomposeUnicode", "true")
	save(t, d, "cafe\u0301.txt", "one")
	runAt(t, d, "add", ".")
	equal(t, runAt(t, d, "ls-files"), "café.txt")
	runAt(t, d, "commit", "-m", "composed")
	equal(t, runAt(t, d, "status", "-s"), "")
	save(t, d, "cafe\u0301.txt", "two")
	runAt(t, d, "restore", "café.txt")
	equal(t, contents(t, d, "cafe\u0301.txt"), "one")
	runAt(t, d, "config", "core.filemode", "false")
	runAt(t, d, "update-index", "--chmod=+x", "café.txt")
	runAt(t, d, "add", ".")
	equal(t, runAt(t, d, "status", "-s"), "M  café.txt")
	if runtime.GOOS == "linux" {
		runAt(t, d, "config", "core.ignorecase", "true")
		save(t, d, "ReadMe", "test")
		runAt(t, d, "add", "readme")
		equal(t, runAt(t, d, "ls-files", "README"), "ReadMe")
		if err := os.Rename(filepath.Join(d, "ReadMe"), filepath.Join(d, "readme")); err != nil {
			t.Fatal(err)
		}
		runAt(t, d, "add", ".")
		equal(t, runAt(t, d, "ls-files", "README"), "ReadMe")
		equal(t, runAt(t, d, "diff", "--name-only"), "")
		reject(t, d, "rm", "readme") // Newly staged content is protected.
		runAt(t, d, "rm", "-f", "readme")
		save(t, d, "Case/f", "upper")
		save(t, d, "case/g", "lower")
		before := contents(t, d, ".git/index")
		reject(t, d, "add", ".")
		equal(t, contents(t, d, ".git/index"), before)
		runAt(t, d, "config", "core.ignorecase", "false")
		runAt(t, d, "add", ".")
		equal(t, runAt(t, d, "ls-files"), "Case/f\ncafé.txt\ncase/g")
		runAt(t, d, "config", "core.protectNTFS", "true")
		save(t, d, "aux.txt", "not portable")
		reject(t, d, "add", "aux.txt")
	}
}
