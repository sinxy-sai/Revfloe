package vcs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttributeSources(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	global := t.TempDir()
	save(t, global, "attrs", "* source=global\n*.txt eol=crlf\n")
	runAt(t, d, "config", "core.attributesFile", filepath.ToSlash(filepath.Join(global, "attrs")))
	save(t, d, ".gitattributes", "[attr]doc text eol=lf source=doc\n*.txt doc\n/docs/** custom=a\n/docs/**/ch[0-9]?.txt chapter\n\"space name.txt\" custom=spaces\n*.bin binary\n\\!file escaped\n")
	save(t, d, "docs/.gitattributes", "*.txt eol=crlf !source\nch* -custom\n")
	save(t, d, ".git/info/attributes", "docs/nested/*.txt eol=lf\n")
	names := []string{"top.txt", "docs/ch12.txt", "docs/nested/ch12.txt", "docs/ab", "space name.txt", "x.bin", "!file"}
	for _, name := range names {
		save(t, d, name, "body\n")
	}
	args := append([]string{"check-attr", "doc", "text", "diff", "eol", "source", "custom", "chapter", "escaped", "--"}, names...)
	compareGit(t, d, args...)
	compareGit(t, d, "check-attr", "text", "top.txt", "x.bin")
	compareGit(t, d, "check-attr", "--all", "--", "top.txt", "x.bin")
	compareGit(t, d, "check-attr", "builtin_objectmode", "--", "top.txt", "docs")
	compareGit(t, d, "check-attr", "--cached", "builtin_objectmode", "--", "top.txt")
	compareGit(t, d, "check-attr", "-z", "text", "eol", "--", "docs/ch12.txt")
	runAt(t, d, "add", ".")
	runAt(t, d, "commit", "-m", "attributes")
	compareGit(t, d, "check-attr", "--cached", "builtin_objectmode", "--", "top.txt")
	save(t, d, "docs/.gitattributes", "*.txt -text !eol\n")
	compareGit(t, d, "check-attr", "text", "eol", "--", "docs/ch12.txt")
	compareGit(t, d, "check-attr", "--cached", "text", "eol", "--", "docs/ch12.txt")
	equal(t, runAt(t, d, "check-attr", "--source=HEAD", "text", "eol", "--", "docs/ch12.txt"), git(t, d, "check-attr", "--cached", "text", "eol", "--", "docs/ch12.txt"))
	if err := os.Remove(filepath.Join(d, "docs", ".gitattributes")); err != nil {
		t.Fatal(err)
	}
	compareGit(t, d, "check-attr", "text", "eol", "--", "docs/ch12.txt")
	reject(t, d, "check-attr", "--cached", "--source=HEAD", "text", "x")
}

func TestTextAndBinaryParity(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	save(t, d, ".gitattributes", "* text=auto\n*.txt text eol=lf\n*.bat text eol=crlf\n*.dat -text\n*.img binary\n*.mix text=auto eol=crlf\n*.id ident text eol=lf\n")
	data := map[string]string{"n.txt": "a\r\nb\n", "z.txt": "x\x00\r\n", "empty": "", "noend": "hi", "go.bat": "a\nb\r\n", "a.dat": "\r\n", "b.img": "abc\r\n", "c.mix": "abc\r\ndef\n", "old.mac": "\ra\r\n", "with-nul": "a\x00\r\n", "control": "\x02\r\n", "version.id": "$Id: old $\r\n"}
	for p, v := range data {
		save(t, d, p, v)
	}
	runAt(t, d, "add", ".")
	for name := range data {
		want := git(t, d, "hash-object", name)
		equal(t, runAt(t, d, "hash-object", name), want)
		equal(t, git(t, d, "rev-parse", ":"+name), want)
	}
	compareGit(t, d, "hash-object", "--no-filters", "n.txt")
	compareGit(t, d, "hash-object", "--path=n.txt", "a.dat")
	compareGit(t, d, "ls-files", "--eol")
	runAt(t, d, "commit", "-m", "line endings")
	runAt(t, d, "restore", ".")
	equal(t, contents(t, d, "n.txt"), "a\nb\n")
	equal(t, contents(t, d, "go.bat"), "a\r\nb\r\n")
	equal(t, contents(t, d, "version.id"), "$Id: "+git(t, d, "rev-parse", ":version.id")+" $\n")
	compareGit(t, d, "ls-files", "--eol")
	equal(t, runAt(t, d, "status", "-s"), "")
	for name := range data {
		ours := contents(t, d, name)
		if err := os.Remove(filepath.Join(d, name)); err != nil {
			t.Fatal(err)
		}
		git(t, d, "checkout-index", "--", name)
		equal(t, contents(t, d, name), ours)
	}
	save(t, d, "n.txt", "a\r\nb\r\n")
	equal(t, runAt(t, d, "diff", "--name-only"), "")
	save(t, d, "n.txt", "a\r\nchanged\r\n")
	if diff := runAt(t, d, "diff"); strings.Contains(diff, "\r") || !strings.Contains(diff, "+changed") {
		t.Fatal(diff)
	}
	git(t, d, "fsck", "--strict")
}

func TestNormalizationAndSafety(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	recordFile(t, d, "old", "a\r\n")
	recordFile(t, d, ".gitattributes", "* text=auto eol=lf\n")
	save(t, d, "untracked", "u\r\n")
	runAt(t, d, "add", "old")
	equal(t, git(t, d, "show", ":old"), "a\r")
	runAt(t, d, "add", "--renormalize", ".")
	equal(t, git(t, d, "show", ":old"), "a")
	equal(t, runAt(t, d, "ls-files", "untracked"), "")
	equal(t, contents(t, d, "old"), "a\r\n")
	runAt(t, d, "config", "core.safecrlf", "true")
	save(t, d, "added", "safe\n")
	before := contents(t, d, ".git/index")
	reject(t, d, "add", "added", "untracked")
	equal(t, contents(t, d, ".git/index"), before)
	runAt(t, d, "config", "core.safecrlf", "warn")
	runAt(t, d, "add", "untracked")
	equal(t, git(t, d, "show", ":untracked"), "u")
	runAt(t, d, "config", "core.safecrlf", "false")
	runAt(t, d, "commit", "-m", "normalized")
	runAt(t, d, "switch", "-c", "windows")
	recordFile(t, d, ".gitattributes", "* text=auto eol=crlf\n")
	runAt(t, d, "switch", "main")
	equal(t, contents(t, d, "old"), "a\n")
	runAt(t, d, "switch", "windows")
	equal(t, contents(t, d, "old"), "a\r\n")
	runAt(t, d, "restore", "--source=main", "old")
	equal(t, contents(t, d, "old"), "a\n")
	equal(t, runAt(t, d, "status", "-s"), "?? added")
}

func TestCoreLineEndings(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	runAt(t, d, "config", "core.autocrlf", "true")
	recordFile(t, d, "x", "a\r\n")
	equal(t, git(t, d, "show", ":x"), "a")
	save(t, d, "x", "edited")
	runAt(t, d, "restore", "x")
	equal(t, contents(t, d, "x"), "a\r\n")
	runAt(t, d, "config", "core.autocrlf", "input")
	runAt(t, d, "restore", "x")
	equal(t, contents(t, d, "x"), "a\n")
	runAt(t, d, "config", "core.autocrlf", "false")
	runAt(t, d, "config", "core.eol", "crlf")
	recordFile(t, d, ".gitattributes", "x text\n")
	runAt(t, d, "restore", "x")
	equal(t, contents(t, d, "x"), "a\r\n")
	runAt(t, d, "config", "core.eol", "lf")
	runAt(t, d, "restore", "x")
	equal(t, contents(t, d, "x"), "a\n")
}

func TestWorkingTreeEncoding(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	save(t, d, ".gitattributes", "*.ps1 text working-tree-encoding=UTF-16LE eol=crlf\n*.gb text working-tree-encoding=GBK eol=lf\n")
	utf16 := "a\x00\r\x00\n\x00"
	save(t, d, "x.ps1", utf16)
	save(t, d, "x.gb", "\xd6\xd0\xce\xc4\r\n")
	runAt(t, d, "add", ".")
	equal(t, git(t, d, "show", ":x.gb"), "中文")
	equal(t, git(t, d, "show", ":x.ps1"), "a")
	compareGit(t, d, "hash-object", "x.ps1")
	runAt(t, d, "commit", "-m", "unicode")
	runAt(t, d, "restore", ".")
	equal(t, contents(t, d, "x.ps1"), utf16)
	equal(t, contents(t, d, "x.gb"), "\xd6\xd0\xce\xc4\n")
	equal(t, runAt(t, d, "status", "-s"), "")
	save(t, d, "x.ps1", "\xff\xfe"+utf16)
	reject(t, d, "add", "x.ps1")
	save(t, d, "x.ps1", "x")
	reject(t, d, "add", "x.ps1")
	runAt(t, d, "restore", "x.ps1")
	save(t, d, ".gitattributes", "*.ps1 working-tree-encoding=unknown-xyz\n")
	reject(t, d, "add", "x.ps1")
	git(t, d, "config", "filter.test.required", "true")
	save(t, d, ".gitattributes", "*.ps1 filter=test\n")
	reject(t, d, "add", "x.ps1")
	equal(t, git(t, d, "show", ":x.ps1"), "a")
}

func TestAttributeCheckoutRecovery(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	save(t, d, ".git/revfloe-test-fixture", "1")
	save(t, d, ".gitattributes", "file text eol=crlf working-tree-encoding=UTF-16LE\n")
	encoded := "x\x00\r\x00\n\x00"
	save(t, d, "file", encoded)
	runAt(t, d, "add", ".")
	runAt(t, d, "commit", "-m", "encoded")
	runAt(t, d, "branch", "base")
	save(t, d, ".gitattributes", "file text eol=lf\n")
	save(t, d, "file", "x\n")
	runAt(t, d, "add", ".")
	runAt(t, d, "commit", "-m", "plain")
	before := contents(t, d, ".git/index")
	crashAt(t, d, "switch", "applied:file")
	equal(t, contents(t, d, "file"), encoded)
	runAt(t, d, "recover")
	equal(t, contents(t, d, "file"), "x\n")
	equal(t, contents(t, d, ".git/index"), before)
	equal(t, runAt(t, d, "branch", "--show-current"), "main")
	crashAt(t, d, "switch", "applied:file")
	runAt(t, d, "recover", "--continue")
	equal(t, runAt(t, d, "branch", "--show-current"), "base")
	equal(t, contents(t, d, "file"), encoded)
	equal(t, runAt(t, d, "status", "-s"), "")
	verifyCleanRecovery(t, d)
}

func TestInvalidCheckoutEncoding(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	recordFile(t, d, "file", "unchanged\n")
	runAt(t, d, "branch", "valid")
	recordFile(t, d, ".gitattributes", "file working-tree-encoding=invalid-xyz\n")
	// Move back to a clean branch without consulting the invalid worktree rules.
	runAt(t, d, "reset", "--hard", "valid")
	equal(t, contents(t, d, "file"), "unchanged\n")
	before := contents(t, d, ".git/index")
	reject(t, d, "reset", "--hard", "ORIG_HEAD")
	equal(t, contents(t, d, ".git/index"), before)
	equal(t, contents(t, d, "file"), "unchanged\n")
	equal(t, runAt(t, d, "rev-parse", "HEAD"), runAt(t, d, "rev-parse", "valid"))
	equal(t, runAt(t, d, "status", "-s"), "")
	verifyCleanRecovery(t, d)
}
