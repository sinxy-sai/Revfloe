package vcs

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPatchInteractiveRoundTrip(t *testing.T) {
	_, d := projectFixture(t)
	middle := strings.Repeat("between\n", 11)
	recordFile(t, d, "parts", "A\n"+middle+"B\n")
	save(t, d, "parts", "first\n"+middle+"last\n")
	withInput(t, "u\n1\n", func() { runAt(t, d, "add", "-i") })
	equal(t, git(t, d, "show", ":parts"), "first\n"+middle+"last")
	withInput(t, "y\nn\n", func() { runAt(t, d, "reset", "-p", "HEAD", "--", "parts") })
	equal(t, git(t, d, "show", ":parts"), "A\n"+middle+"last")
	withInput(t, "y\n", func() { runAt(t, d, "restore", "--staged", "-p", "parts") })
	equal(t, git(t, d, "show", ":parts"), "A\n"+middle+"B")
	equal(t, contents(t, d, "parts"), "first\n"+middle+"last\n")
	save(t, d, "parts", "one\nsame\nthree\n")
	runAt(t, d, "add", "parts")
	save(t, d, "parts", "ONE\nsame\nTHREE\n")
	withInput(t, "s\ny\nq\n", func() { runAt(t, d, "add", "--patch", "parts") })
	equal(t, git(t, d, "show", ":parts"), "ONE\nsame\nthree")
}
func TestPullRebasePreservesStage(t *testing.T) {
	dir, src := projectFixture(t)
	client := filepath.Join(dir, "local")
	runAt(t, dir, "clone", "--git", src, client)
	recordFile(t, client, "local", "local")
	id := recordFile(t, src, "remote", "remote")
	save(t, client, "root", "staged\n")
	runAt(t, client, "add", "root")
	save(t, client, "root", "pending\n")
	runAt(t, client, "pull", "--rebase", "--autostash")
	equal(t, git(t, client, "rev-parse", "HEAD^"), id)
	equal(t, git(t, client, "show", ":root"), "staged")
	equal(t, contents(t, client, "root"), "pending\n")
	equal(t, git(t, client, "status", "--porcelain"), "MM root")
	git(t, client, "fsck", "--strict")
}
func TestPatchAMStopControls(t *testing.T) {
	_, d := projectFixture(t)
	base := git(t, d, "rev-parse", "HEAD")
	recordFile(t, d, "root", "edited\n")
	recordFile(t, d, "next", "yes")
	series := runAt(t, d, "format-patch", "--stdout", "-2", "HEAD") + "\n"
	runAt(t, d, "switch", "-c", "other", base)
	recordFile(t, d, "root", "main\n")
	withInput(t, series, func() { reject(t, d, "am") })
	runAt(t, d, "am", "--skip")
	equal(t, git(t, d, "show", "HEAD:next"), "yes")
	equal(t, git(t, d, "show", "HEAD:root"), "main")
}
func TestOctopusRefusesConflicts(t *testing.T) {
	_, d := projectFixture(t)
	base := git(t, d, "rev-parse", "HEAD")
	runAt(t, d, "switch", "-c", "one", base)
	recordFile(t, d, "root", "one\n")
	runAt(t, d, "switch", "-c", "two", base)
	recordFile(t, d, "root", "two\n")
	runAt(t, d, "switch", "main")
	reject(t, d, "merge", "one", "two")
	equal(t, git(t, d, "rev-parse", "HEAD"), base)
	equal(t, runAt(t, d, "status", "-s"), "")
	equal(t, contents(t, d, "root"), "base\n")
}
func TestRebaseExecTodo(t *testing.T) {
	_, d := projectFixture(t)
	base := git(t, d, "rev-parse", "HEAD")
	old := recordFile(t, d, "one", "one")
	plan := filepath.Join(d, ".git", "plan")
	save(t, d, ".git/plan", "pick "+old+"\nexec echo ok > .git/result\nbreak\n")
	runAt(t, d, "rebase", "-i", "--todo", plan, base)
	equal(t, strings.TrimSpace(contents(t, d, ".git/result")), "ok")
	runAt(t, d, "rebase", "--continue")
	equal(t, git(t, d, "branch", "--show-current"), "main")
}
func TestRebaseLabels(t *testing.T) {
	_, d := projectFixture(t)
	runAt(t, d, "switch", "-c", "topic")
	a := recordFile(t, d, "a", "A")
	runAt(t, d, "switch", "-c", "side")
	b := recordFile(t, d, "b", "B")
	runAt(t, d, "switch", "topic")
	c := recordFile(t, d, "c", "C")
	runAt(t, d, "merge", "side")
	m := git(t, d, "rev-parse", "HEAD")
	runAt(t, d, "switch", "main")
	up := recordFile(t, d, "up", "U")
	runAt(t, d, "switch", "topic")
	save(t, d, ".git/plan", "label onto\npick "+a+"\nlabel fork\npick "+b+"\nlabel second\nbreak\nreset fork\npick "+c+"\nmerge -C "+m+" second\n")
	runAt(t, d, "rebase", "-i", "-r", "--todo", filepath.Join(d, ".git", "plan"), "main")
	runAt(t, d, "rebase", "--continue")
	equal(t, git(t, d, "rev-parse", "HEAD^1^^"), up)
	equal(t, git(t, d, "rev-parse", "HEAD^2^^"), up)
	equal(t, git(t, d, "show", "HEAD^2:b"), "B")
	equal(t, git(t, d, "show", "HEAD^1:c"), "C")
}
func TestHistoryEquivalentChanges(t *testing.T) {
	_, d := projectFixture(t)
	base := git(t, d, "rev-parse", "HEAD")
	recordFile(t, d, "same", "change\n")
	recordFile(t, d, "a", "a\n")
	runAt(t, d, "switch", "-c", "side", base)
	recordFile(t, d, "b", "b\n")
	recordFile(t, d, "same", "change\n")
	for _, flag := range []string{"--cherry-mark", "--cherry-pick"} {
		a := []string{"rev-list", "--left-right", "--count", flag, "main...side"}
		equal(t, runAt(t, d, a...), git(t, d, a...))
	}
	equal(t, runAt(t, d, "rev-list", "--count", "--right-only", "--cherry-pick", "main...side"), "1")
}
func TestRerereManualAndForget(t *testing.T) {
	_, d := projectFixture(t)
	runAt(t, d, "switch", "-c", "other")
	recordFile(t, d, "root", "other\n")
	runAt(t, d, "switch", "main")
	recordFile(t, d, "root", "main\n")
	reject(t, d, "merge", "other")
	runAt(t, d, "config", "rerere.enabled", "true")
	runAt(t, d, "rerere")
	equal(t, runAt(t, d, "rerere", "remaining"), "root")
	save(t, d, "root", "manual\n")
	runAt(t, d, "rerere")
	runAt(t, d, "merge", "--abort")
	reject(t, d, "merge", "other")
	equal(t, contents(t, d, "root"), "manual\n")
	equal(t, runAt(t, d, "status", "-s"), "UU root")
	runAt(t, d, "rerere", "forget", "root")
	runAt(t, d, "merge", "--abort")
	reject(t, d, "merge", "other")
	if !strings.Contains(contents(t, d, "root"), "<<<<<<<") {
		t.Fatal("forgotten conflict reused")
	}
	runAt(t, d, "merge", "--abort")
}
func TestPatchZeroContextAndSpaceOptions(t *testing.T) {
	_, d := projectFixture(t)
	recordFile(t, d, "lines", "first\nmiddle\nlast\n")
	save(t, d, "lines", "first\nchanged\nlast\n")
	patch := runAt(t, d, "diff", "--unified=0") + "\n"
	withInput(t, patch, func() { reject(t, d, "apply", "-R") })
	withInput(t, patch, func() { runAt(t, d, "apply", "-R", "--unidiff-zero") })
	equal(t, contents(t, d, "lines"), "first\nmiddle\nlast\n")
	save(t, d, "lines", "first\nmiddle-end\nlast\n")
	for _, flag := range []string{"--word-diff=color", "--word-diff=porcelain", "--shortstat", "--numstat"} {
		if runAt(t, d, "diff", flag) == "" {
			t.Fatal(flag)
		}
	}
}
func TestDefaultMetadataHistoryWorkflow(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "-b", "main")
	base := recordFile(t, d, "f", "base\n")
	runAt(t, d, "switch", "-c", "move")
	recordFile(t, d, "f", "edit\n")
	series := runAt(t, d, "format-patch", "--stdout", "-1") + "\n"
	runAt(t, d, "switch", "main")
	withInput(t, series, func() { runAt(t, d, "am") })
	equal(t, runAt(t, d, "rev-list", "--count", base+"..HEAD"), "1")
	equal(t, runAt(t, d, "show", "HEAD:f"), "edit")
	runAt(t, d, "fsck", "--full")
}
