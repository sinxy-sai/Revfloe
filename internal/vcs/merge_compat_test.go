package vcs

import (
	"bytes"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenameStatusDiffAndMerge(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	base := recordFile(t, d, "story", "first\nkeep1\nkeep2\nkeep3\nfinal\n")
	runAt(t, d, "switch", "-c", "topic")
	runAt(t, d, "mv", "story", "sub/moved")
	equal(t, runAt(t, d, "status", "-s"), git(t, d, "status", "-s"))
	equal(t, runAt(t, d, "diff", "--cached", "--name-status"), "R100\tstory\tsub/moved")
	if !strings.Contains(runAt(t, d, "diff", "--cached"), "rename from story\nrename to sub/moved") {
		t.Fatal("missing rename patch")
	}
	save(t, d, "sub/moved", "other\nkeep1\nkeep2\nkeep3\nfinal\n")
	runAt(t, d, "add", "-A")
	for _, flag := range []string{"-M", "-M90%", "--no-renames"} {
		equal(t, runAt(t, d, "diff", "--cached", "--name-status", flag), git(t, d, "diff", "--cached", "--name-status", flag))
	}
	runAt(t, d, "commit", "-m", "rename and edit")
	equal(t, runAt(t, d, "diff", base, "HEAD", "--name-status"), git(t, d, "diff", base, "HEAD", "--name-status"))
	runAt(t, d, "switch", "main")
	recordFile(t, d, "story", "first\nkeep1\nkeep2\nkeep3\nlocal\n")
	native := git(t, d, "merge-tree", "--write-tree", "main", "topic")
	runAt(t, d, "merge", "topic")
	equal(t, contents(t, d, "sub/moved"), "other\nkeep1\nkeep2\nkeep3\nlocal\n")
	equal(t, git(t, d, "rev-parse", "HEAD^{tree}"), native)
	equal(t, runAt(t, d, "status", "-s"), "")
	if exists(filepath.Join(d, "story")) {
		t.Fatal("old path remained")
	}
	save(t, d, "existing", "untouched")
	reject(t, d, "mv", "sub/moved", "existing")
	equal(t, contents(t, d, "existing"), "untouched")
	git(t, d, "fsck", "--strict")
}

func TestRenameConflicts(t *testing.T) {
	for _, op := range []string{"rename", "delete", "add"} {
		t.Run(op, func(t *testing.T) {
			d := lab(t)
			runAt(t, d, "init", "--git", "-b", "main")
			recordFile(t, d, "orig", "base\n")
			runAt(t, d, "switch", "-c", "topic")
			switch op {
			case "rename":
				runAt(t, d, "mv", "orig", "right")
			case "delete":
				runAt(t, d, "rm", "orig")
			case "add":
				save(t, d, "left", "independent\n")
				runAt(t, d, "add", "left")
			}
			runAt(t, d, "commit", "-m", op)
			runAt(t, d, "switch", "main")
			runAt(t, d, "mv", "orig", "left")
			runAt(t, d, "commit", "-m", "left rename")
			reject(t, d, "merge", "topic")
			equal(t, runAt(t, d, "ls-files", "-u"), git(t, d, "ls-files", "-u"))
			equal(t, runAt(t, d, "status", "-s"), git(t, d, "status", "--porcelain"))
			switch op {
			case "rename":
				equal(t, runAt(t, d, "status", "-s"), "AU left\nDD orig\nUA right")
				equal(t, contents(t, d, "right"), "base\n")
				equal(t, runAt(t, d, "show", ":1:orig"), "base")
			case "delete":
				equal(t, runAt(t, d, "status", "-s"), "UD left")
				equal(t, contents(t, d, "left"), "base\n")
				reject(t, d, "restore", "--theirs", "left")
			case "add":
				equal(t, runAt(t, d, "status", "-s"), "AA left")
				equal(t, runAt(t, d, "show", ":3:left"), "independent")
			}
			runAt(t, d, "merge", "--abort")
			equal(t, runAt(t, d, "status", "-s"), "")
			equal(t, contents(t, d, "left"), "base\n")
		})
	}
}

func TestMergeLocalizedConflictsAndUndo(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	base := "first\nkeep\nbase\nnext\nlast\n"
	ours := "first\nkeep\nours\nnext\nend\n"
	theirs := "start\nkeep\ntheirs\nnext\nlast\n"
	recordFile(t, d, "story", base)
	runAt(t, d, "switch", "-c", "other")
	right := recordFile(t, d, "story", theirs)
	runAt(t, d, "switch", "main")
	left := recordFile(t, d, "story", ours)
	runAt(t, d, "config", "merge.conflictStyle", "diff3")
	reject(t, d, "merge", "other")
	equal(t, runAt(t, d, "rev-parse", "MERGE_HEAD"), right)
	equal(t, contents(t, d, "story"), "start\nkeep\n<<<<<<< HEAD\nours\n||||||| base\nbase\n=======\ntheirs\n>>>>>>> other\nnext\nend\n")
	equal(t, runAt(t, d, "diff", "--name-only"), "story")
	equal(t, runAt(t, d, "diff", "--cached", "--name-status"), "U\tstory")
	for stage := 1; stage <= 3; stage++ {
		spec := fmt.Sprintf(":%d:story", stage)
		equal(t, runAt(t, d, "show", spec), git(t, d, "show", spec))
		equal(t, runAt(t, d, "rev-parse", spec), git(t, d, "rev-parse", spec))
	}
	reject(t, d, "merge", "--continue")
	runAt(t, d, "checkout", "--ours", "--", "story")
	equal(t, contents(t, d, "story"), ours)
	runAt(t, d, "restore", "--theirs", "story")
	equal(t, contents(t, d, "story"), theirs)
	equal(t, runAt(t, d, "status", "-s"), "UU story")
	stages := runAt(t, d, "ls-files", "-u")
	runAt(t, d, "add", "story")
	equal(t, runAt(t, d, "ls-files", "-u"), "")
	equal(t, git(t, d, "ls-files", "--resolve-undo"), stages)
	runAt(t, d, "restore", "--merge", "--conflict=merge", "story")
	equal(t, contents(t, d, "story"), "start\nkeep\n<<<<<<< ours\nours\n=======\ntheirs\n>>>>>>> theirs\nnext\nend\n")
	equal(t, git(t, d, "ls-files", "-u"), stages)
	save(t, d, "story", "start\nkeep\nresolved\nnext\nend\n")
	git(t, d, "add", "story")
	runAt(t, d, "merge", "--continue")
	equal(t, git(t, d, "rev-parse", "HEAD^1"), left)
	equal(t, git(t, d, "rev-parse", "HEAD^2"), right)
	equal(t, git(t, d, "status", "--porcelain"), "")
	reject(t, d, "merge", "--continue")
	git(t, d, "fsck", "--strict")
}

func TestMergeDriverAndStrategy(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	recordFile(t, d, ".gitattributes", "*.log merge=union\n*.txt conflict-marker-size=10\n")
	for _, f := range []string{"story.txt", "both.log", "gone"} {
		recordFile(t, d, f, "base\n")
	}
	runAt(t, d, "switch", "-c", "other")
	recordFile(t, d, "both.log", "remote\n")
	recordFile(t, d, "story.txt", "remote\n")
	recordFile(t, d, "gone", "edited\n")
	runAt(t, d, "switch", "main")
	recordFile(t, d, "both.log", "ours\n")
	recordFile(t, d, "story.txt", "ours\n")
	runAt(t, d, "rm", "gone")
	runAt(t, d, "commit", "-m", "deleted")
	reject(t, d, "merge", "other")
	equal(t, contents(t, d, "both.log"), "ours\nremote\n")
	equal(t, contents(t, d, "gone"), "edited\n")
	if !strings.Contains(contents(t, d, "story.txt"), "<<<<<<<<<< HEAD") {
		t.Fatal("custom markers ignored")
	}
	runAt(t, d, "merge", "--abort")
	reject(t, d, "merge", "-Xtheirs", "other")
	equal(t, runAt(t, d, "ls-files", "--unmerged", "story.txt"), "")
	equal(t, contents(t, d, "story.txt"), "remote\n")
	runAt(t, d, "rm", "gone")
	runAt(t, d, "merge", "--continue")
	if exists(filepath.Join(d, "gone")) {
		t.Fatal("delete resolution lost")
	}
	git(t, d, "fsck", "--strict")
}

func TestMergeNoCommitAndRecursiveBase(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	root := recordFile(t, d, "a", "root")
	runAt(t, d, "switch", "-c", "next")
	next := recordFile(t, d, "b", "next")
	runAt(t, d, "switch", "main")
	runAt(t, d, "merge", "--no-ff", "--no-commit", "next")
	equal(t, runAt(t, d, "rev-parse", "HEAD"), root)
	runAt(t, d, "merge", "--abort")
	equal(t, runAt(t, d, "status", "-s"), "")
	runAt(t, d, "merge", "--no-ff", "next")
	equal(t, runAt(t, d, "rev-parse", "HEAD^2"), next)
	runAt(t, d, "switch", "-c", "right", root)
	left := recordFile(t, d, "c", "C")
	runAt(t, d, "merge", "next")
	recordFile(t, d, "b", "B")
	runAt(t, d, "switch", "next")
	runAt(t, d, "merge", left)
	recordFile(t, d, "c", "CC")
	bases := runAt(t, d, "merge-base", "--all", "right", "next")
	if !strings.Contains(bases, left) || !strings.Contains(bases, next) || strings.Count(bases, "\n") != 1 {
		t.Fatal(bases)
	}
	runAt(t, d, "merge", "right")
	equal(t, contents(t, d, "b"), "B")
	equal(t, contents(t, d, "c"), "CC")
	git(t, d, "fsck", "--strict")
}

func TestRebaseThroughRenameAgainstGit(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	recordFile(t, d, "old", "start\nkeep1\nkeep2\nkeep3\nlast\n")
	runAt(t, d, "switch", "-c", "topic")
	recordFile(t, d, "old", "local\nkeep1\nkeep2\nkeep3\nlast\n")
	runAt(t, d, "branch", "control")
	runAt(t, d, "switch", "main")
	runAt(t, d, "mv", "old", "new")
	recordFile(t, d, "new", "start\nkeep1\nkeep2\nkeep3\nincoming\n")
	git(t, d, "switch", "control")
	git(t, d, "rebase", "main")
	expected := git(t, d, "rev-parse", "HEAD^{tree}")
	runAt(t, d, "switch", "topic")
	runAt(t, d, "rebase", "main")
	equal(t, git(t, d, "rev-parse", "HEAD^{tree}"), expected)
	equal(t, contents(t, d, "new"), "local\nkeep1\nkeep2\nkeep3\nincoming\n")
	if exists(filepath.Join(d, "old")) {
		t.Fatal("recreated old path")
	}
	git(t, d, "fsck", "--strict")
}

func TestMergeModeAndContent(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	runAt(t, d, "config", "core.filemode", "false")
	recordFile(t, d, "tool", "original\n")
	runAt(t, d, "switch", "-c", "executable")
	runAt(t, d, "update-index", "--chmod=+x", "tool")
	runAt(t, d, "commit", "-m", "mode change")
	runAt(t, d, "switch", "main")
	recordFile(t, d, "tool", "content\n")
	runAt(t, d, "merge", "executable")
	equal(t, contents(t, d, "tool"), "content\n")
	if !strings.HasPrefix(git(t, d, "ls-files", "-s"), "100755 ") {
		t.Fatal("executable bit lost")
	}
	equal(t, runAt(t, d, "status", "-s"), "")
}

func TestReviewOneResolution(t *testing.T) {
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	recordFile(t, d, "f", "old\n")
	recordFile(t, d, "other", "untouched\n")
	runAt(t, d, "switch", "-c", "topic")
	recordFile(t, d, "f", "topic\n")
	runAt(t, d, "switch", "main")
	recordFile(t, d, "f", "main\n")
	reject(t, d, "merge", "topic")
	save(t, d, "other", "local change\n")
	patch := runAt(t, d, "diff", "--theirs", "--", "f")
	// A minimal diff keeps the selected stage as context between markers.
	if !strings.Contains(patch, "\n topic\n") || !strings.Contains(patch, "\n+main\n") || strings.Contains(patch, "other") {
		t.Fatal(patch)
	}
	equal(t, runAt(t, d, "diff", "--name-only", "--", "other"), "other")
	reject(t, d, "diff", "--check", "--", "f")
	runAt(t, d, "add", "f")
	reject(t, d, "diff", "--cached", "--check")
	save(t, d, "f", "ok\n")
	runAt(t, d, "add", "f")
	runAt(t, d, "diff", "--cached", "--check")
	runAt(t, d, "merge", "--quit")
	equal(t, git(t, d, "status", "--porcelain"), "M  f\n M other")
	reject(t, d, "merge", "--continue")
}

func TestTextGroupsAgainstGit(t *testing.T) {
	d := lab(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git required")
	}
	common, ours, theirs := "begin\n", "begin\n", "begin\n"
	for i := range 2 {
		gap := fmt.Sprintf("m%d\nn%d\no%d\np%d\nq%d\nr%d\ns%d\n", i, i, i, i, i, i, i)
		common += "base\n" + gap
		ours += "one\n" + gap
		theirs += "two\n" + gap
	}
	common += "final"
	ours += "final"
	theirs += "final"
	save(t, d, "common", common)
	save(t, d, "ours", ours)
	save(t, d, "theirs", theirs)
	for _, style := range []string{"merge", "diff3", "zdiff3"} {
		args := []string{"merge-file", "-p"}
		if style != "merge" {
			args = append(args, "--"+style)
		}
		cmd := exec.Command("git", append(args, "ours", "common", "theirs")...)
		cmd.Dir = d
		output, err := cmd.Output()
		if err == nil || cmd.ProcessState.ExitCode() != 2 {
			t.Fatal(err, string(output))
		}
		merged, clean := mergeText([]byte(common), []byte(ours), []byte(theirs), mergeTextOptions{ours: "ours", base: "common", theirs: "theirs", style: style})
		if clean || !bytes.Equal(merged, output) {
			t.Fatalf("different %s markers\n%s\n%s", style, merged, output)
		}
	}
	var buf strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&buf, "unique %d\n", i)
	}
	base := buf.String()
	a := strings.ReplaceAll(strings.ReplaceAll(base, "unique 1\n", "changed\n"), "unique 4999\n", "last\n")
	b := strings.Replace(base, "unique 2500\n", "middle\n", 1)
	got, ok := mergeLines([]byte(base), []byte(a), []byte(b))
	if !ok || string(got) != strings.Replace(a, "unique 2500\n", "middle\n", 1) {
		t.Fatal("independent edits in large file")
	}
}
