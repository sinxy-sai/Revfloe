package vcs

import (
	"os/exec"
	"strings"
	"testing"
)

func TestToolsAndFilters(t *testing.T) {
	if _, e := exec.LookPath(toolPath("sh")); e != nil {
		t.Skip("shell unavailable")
	}
	d := pairedRepo(t)
	save(t, d, ".gitconfig", `[filter "case"]
 clean = tr a-z A-Z
 smudge = tr A-Z a-z
 required = true
[difftool "example"]
 cmd = cat \"$LOCAL\" \"$REMOTE\"
[mergetool "resolve"]
 cmd = cat \"$REMOTE\" > \"$MERGED\"
`)

	save(t, d, ".gitattributes", "*.txt filter=case\n")
	runAt(t, d, "add", ".gitattributes")
	recordFile(t, d, "a.txt", "hello\n")
	equal(t, git(t, d, "show", "HEAD:a.txt"), "HELLO")
	save(t, d, "a.txt", "world\n")

	out := runAt(t, d, "difftool", "--no-prompt", "--tool=example", "--", "a.txt")
	equal(t, out, "HELLO\nWORLD")
	runAt(t, d, "restore", "a.txt")
	equal(t, contents(t, d, "a.txt"), "hello\n")
	save(t, d, ".gitattributes", "*.txt filter=case\n*.log merge=useother\n")
	runAt(t, d, "add", ".gitattributes")
	recordFile(t, d, "a.log", "base\n")
	runAt(t, d, "branch", "branch2")
	recordFile(t, d, "a.log", "left\n")
	runAt(t, d, "switch", "branch2")
	recordFile(t, d, "a.log", "right\n")
	git(t, d, "config", "merge.useother.driver", "cat %B > %A")
	reject(t, d, "merge", "main")
	if !strings.Contains(contents(t, d, "a.log"), "<<<<") {
		t.Fatal("untrusted merge driver ran")
	}

	runAt(t, d, "mergetool", "-y", "-t", "resolve", "--", "a.log")
	equal(t, git(t, d, "show", ":a.log"), "left")
	runAt(t, d, "merge", "--abort")
	runAt(t, d, "-c", "revfloe.trustDrivers=true", "merge", "main")
	equal(t, git(t, d, "show", "HEAD:a.log"), "left")
}
