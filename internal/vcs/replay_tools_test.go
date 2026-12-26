package vcs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSequenceRecovery(t *testing.T) {
	for _, act := range []string{"--continue", "--skip", "--abort", "--quit"} {
		t.Run(act, func(t *testing.T) {
			_, d := projectFixture(t)
			base := runAt(t, d, "rev-parse", "HEAD")
			runAt(t, d, "switch", "-c", "topic")
			recordFile(t, d, "one", "first\n")
			clash := recordFile(t, d, "root", "other\n")
			recordFile(t, d, "last", "last\n")
			runAt(t, d, "switch", "main")
			start := recordFile(t, d, "root", "main\n")
			reject(t, d, "cherry-pick", "-x", base+"..topic")
			equal(t, git(t, d, "rev-parse", "CHERRY_PICK_HEAD"), clash)
			equal(t, contents(t, d, "one"), "first\n")
			reject(t, d, "cherry-pick", "--continue")
			reject(t, d, "switch", "topic")
			reject(t, d, "revert", "--abort")
			if act == "--continue" {
				save(t, d, "root", "solved\n")
				runAt(t, d, "add", "root")
			}
			runAt(t, d, "cherry-pick", act)
			if exists(filepath.Join(d, ".git", sequenceFile)) || exists(filepath.Join(d, ".git", "CHERRY_PICK_HEAD")) {
				t.Fatal("stale sequence")
			}
			switch act {
			case "--continue":
				equal(t, contents(t, d, "root"), "solved\n")
				equal(t, contents(t, d, "last"), "last\n")
				equal(t, git(t, d, "rev-list", "--count", start+"..HEAD"), "3")
			case "--abort":
				equal(t, git(t, d, "rev-parse", "HEAD"), start)
				equal(t, runAt(t, d, "status", "-s"), "")
			case "--skip":
				equal(t, contents(t, d, "root"), "main\n")
				equal(t, contents(t, d, "last"), "last\n")
				equal(t, git(t, d, "rev-list", "--count", start+"..HEAD"), "2")
			case "--quit":
				equal(t, runAt(t, d, "status", "-s"), "UU root")
			}
			git(t, d, "fsck", "--strict")
		})
	}
}
func TestSequenceMainlineAndRevert(t *testing.T) {
	_, d := projectFixture(t)
	base := git(t, d, "rev-parse", "HEAD")
	a := recordFile(t, d, "a", "a\n")
	b := recordFile(t, d, "b", "b\n")
	runAt(t, d, "revert", "-n", base+"..HEAD")
	equal(t, git(t, d, "rev-parse", "HEAD"), b)
	equal(t, git(t, d, "write-tree"), git(t, d, "rev-parse", base+"^{tree}"))
	runAt(t, d, "commit", "-m", "undo")
	runAt(t, d, "cherry-pick", a, b)
	runAt(t, d, "switch", "-c", "topic")
	recordFile(t, d, "side", "yes")
	runAt(t, d, "switch", "main")
	recordFile(t, d, "extra", "ok")
	runAt(t, d, "merge", "topic")
	merge := git(t, d, "rev-parse", "HEAD")
	reject(t, d, "revert", merge)
	runAt(t, d, "revert", "-m", "1", merge)
	if exists(filepath.Join(d, "side")) {
		t.Fatal("merge change survived revert")
	}
	runAt(t, d, "cherry-pick", "-m1", merge)
	equal(t, contents(t, d, "side"), "yes")
	change := recordFile(t, d, "root", "version two\n")
	head := recordFile(t, d, "root", "version three\n")
	reject(t, d, "revert", change)
	equal(t, git(t, d, "rev-parse", "REVERT_HEAD"), change)
	runAt(t, d, "revert", "--abort")
	equal(t, runAt(t, d, "rev-parse", "HEAD"), head)
	reject(t, d, "revert", change)
	save(t, d, "root", "resolved\n")
	runAt(t, d, "add", "root")
	runAt(t, d, "revert", "--continue")
	equal(t, git(t, d, "show", "HEAD:root"), "resolved")
}
func TestOctopusAndDirectoryMoves(t *testing.T) {
	_, d := projectFixture(t)
	base := git(t, d, "rev-parse", "HEAD")
	for _, b := range []string{"one", "two", "three"} {
		runAt(t, d, "switch", "-c", b, base)
		recordFile(t, d, b, b)
	}
	runAt(t, d, "switch", "main")
	recordFile(t, d, "mine", "mine")
	runAt(t, d, "merge", "-s", "octopus", "--no-commit", "one", "two", "three")
	runAt(t, d, "merge", "--continue")
	if len(strings.Fields(git(t, d, "show", "-s", "--format=%P"))) != 4 {
		t.Fatal("parents")
	}
	recordFile(t, d, "old/child", "data")
	runAt(t, d, "switch", "-c", "moved")
	runAt(t, d, "mv", "old/child", "new/child")
	runAt(t, d, "commit", "-m", "move")
	runAt(t, d, "switch", "main")
	recordFile(t, d, "old/new", "addition")
	runAt(t, d, "config", "merge.directoryrenames", "true")
	runAt(t, d, "merge", "moved")
	equal(t, contents(t, d, "new/new"), "addition")
	git(t, d, "fsck", "--strict")
}
func TestSquashAndOurs(t *testing.T) {
	_, d := projectFixture(t)
	base := git(t, d, "rev-parse", "HEAD")
	runAt(t, d, "switch", "-c", "topic")
	recordFile(t, d, "extra", "new")
	runAt(t, d, "switch", "main")
	runAt(t, d, "merge", "--squash", "topic")
	equal(t, git(t, d, "rev-parse", "HEAD"), base)
	equal(t, runAt(t, d, "status", "-s"), "A  extra")
	runAt(t, d, "reset", "--hard", base)
	runAt(t, d, "merge", "-s", "ours", "topic")
	equal(t, git(t, d, "rev-parse", "HEAD^{tree}"), git(t, d, "rev-parse", base+"^{tree}"))
}
func TestRerereExchange(t *testing.T) {
	for _, native := range []bool{false, true} {
		_, d := projectFixture(t)
		runAt(t, d, "config", "rerere.enabled", "true")
		runAt(t, d, "switch", "-c", "topic")
		recordFile(t, d, "root", "topic\n")
		runAt(t, d, "switch", "main")
		start := recordFile(t, d, "root", "main\n")
		reject(t, d, "merge", "topic")
		equal(t, runAt(t, d, "rerere", "status"), "root")
		equal(t, git(t, d, "rerere", "status"), "root")
		save(t, d, "root", "combined\n")
		if !strings.Contains(runAt(t, d, "rerere", "diff"), "+combined") {
			t.Fatal("missing diff")
		}
		if native {
			git(t, d, "rerere")
		}
		runAt(t, d, "add", "root")
		runAt(t, d, "merge", "--continue")
		runAt(t, d, "reset", "--hard", start)
		runAt(t, d, "config", "rerere.autoupdate", "true")
		if native {
			reject(t, d, "merge", "topic")
		} else {
			git(t, d, "config", "rerere.enabled", "false")
			reject(t, d, "merge", "topic")
			git(t, d, "config", "rerere.enabled", "true")
			git(t, d, "rerere")
		}
		equal(t, contents(t, d, "root"), "combined\n")
		equal(t, git(t, d, "show", ":root"), "combined")
		runAt(t, d, "merge", "--abort")
		equal(t, contents(t, d, "root"), "main\n")
	}
}
func TestRebaseMergeGraphAndExec(t *testing.T) {
	_, d := projectFixture(t)
	runAt(t, d, "switch", "-c", "topic")
	recordFile(t, d, "a", "a\n")
	runAt(t, d, "switch", "-c", "side")
	recordFile(t, d, "b", "b\n")
	runAt(t, d, "switch", "topic")
	recordFile(t, d, "c", "c\n")
	runAt(t, d, "merge", "side")
	runAt(t, d, "switch", "main")
	up := recordFile(t, d, "up", "up\n")
	runAt(t, d, "switch", "topic")
	save(t, d, "root", "staged\n")
	runAt(t, d, "add", "root")
	save(t, d, "root", "dirty\n")
	runAt(t, d, "rebase", "--rebase-merges", "--autostash", "--exec", "echo step >> .git/executed", "main")
	equal(t, git(t, d, "rev-parse", "HEAD^1^^"), up)
	equal(t, git(t, d, "rev-parse", "HEAD^2^^"), up)
	equal(t, git(t, d, "show", ":root"), "staged")
	equal(t, contents(t, d, "root"), "dirty\n")
	equal(t, runAt(t, d, "stash", "list"), "")
	if strings.Count(contents(t, d, ".git/executed"), "step") != 4 {
		t.Fatal("exec count")
	}
	runAt(t, d, "reset", "--hard", "HEAD")
	runAt(t, d, "rebase", "-f", "main")
	equal(t, git(t, d, "rev-list", "--merges", "--count", "main..HEAD"), "0")
	for _, p := range []string{"a", "b", "c", "up"} {
		equal(t, contents(t, d, p), p+"\n")
	}
	git(t, d, "fsck", "--strict")
}
func TestRebaseExecFailureAndAutoAbort(t *testing.T) {
	_, d := projectFixture(t)
	base := git(t, d, "rev-parse", "HEAD")
	end := recordFile(t, d, "one", "1")
	reject(t, d, "rebase", "-x", "exit 1", base)
	if !strings.Contains(runAt(t, d, "status"), "(exec)") {
		t.Fatal("missing pause")
	}
	runAt(t, d, "rebase", "--continue")
	equal(t, git(t, d, "branch", "--show-current"), "main")
	runAt(t, d, "switch", "-c", "topic", base)
	recordFile(t, d, "one", "other")
	runAt(t, d, "switch", "main")
	save(t, d, "root", "dirty\n")
	reject(t, d, "rebase", "--autostash", "topic")
	runAt(t, d, "rebase", "--abort")
	equal(t, contents(t, d, "root"), "dirty\n")
	equal(t, git(t, d, "rev-parse", "HEAD^{tree}"), git(t, d, "rev-parse", end+"^{tree}"))
}
func TestApplyAndAMThreeWay(t *testing.T) {
	dir, d := projectFixture(t)
	base := runAt(t, d, "rev-parse", "HEAD")
	recordFile(t, d, "root", "topic\n")
	mail := git(t, d, "format-patch", "-1", "--stdout") + "\n"
	patch := git(t, d, "diff", base, "HEAD") + "\n"
	runAt(t, d, "switch", "-c", "other", base)
	ours := recordFile(t, d, "root", "local\n")
	file := filepath.Join(dir, "change.patch")
	save(t, dir, "change.patch", patch)
	reject(t, d, "apply", "--3way", file)
	equal(t, runAt(t, d, "status", "-s"), "UU root")
	runAt(t, d, "reset", "--hard", ours)
	withInput(t, mail, func() { reject(t, d, "am", "-3") })
	equal(t, runAt(t, d, "status", "-s"), "UU root")
	runAt(t, d, "am", "--abort")
	equal(t, contents(t, d, "root"), "local\n")
	withInput(t, mail, func() { reject(t, d, "am", "-3") })
	save(t, d, "root", "combined\n")
	runAt(t, d, "add", "root")
	runAt(t, d, "am", "--continue")
	equal(t, git(t, d, "show", "HEAD:root"), "combined")
	if _, e := os.Stat(filepath.Join(d, ".git", sequenceFile)); !os.IsNotExist(e) {
		t.Fatal("stale am")
	}
}
