package vcs

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHistoryRangesAndFilters(t *testing.T) {
	_, d := projectFixture(t)
	base := runAt(t, d, "rev-parse", "HEAD")
	recordFile(t, d, "one", "find me\n")
	runAt(t, d, "mv", "one", "two")
	runAt(t, d, "commit", "-m", "rename file")
	recordFile(t, d, "two", "change\n")
	for _, a := range [][]string{
		{"rev-list", "--count", "HEAD~2..HEAD"}, {"rev-list", "--parents", "HEAD"}, {"rev-list", "--reverse", "HEAD", "^" + base},
		{"log", "--oneline", "-2"}, {"log", "--format=%h %s %an <%ae> %P", "--author", "Test", "--since=2000-01-01"},
		{"log", "--format=%s", "--grep=rename"}, {"log", "--format=%s", "--follow", "--", "two"},
		{"log", "--format=%s", "-Sfind me"}, {"log", "--format=%s", "-Gchange", "--", "two"},
		{"log", "--format=%s", "--skip=1", "--max-count=1"}, {"show", "--format=%H", "-s", "HEAD"},
	} {
		t.Run(strings.Join(a, "_"), func(t *testing.T) { equal(t, runAt(t, d, a...), git(t, d, a...)) })
	}
	runAt(t, d, "switch", "-c", "side", base)
	recordFile(t, d, "topic", "new")
	a := []string{"rev-list", "--count", "--left-right", "main...side"}
	equal(t, runAt(t, d, a...), git(t, d, a...))
	equal(t, runAt(t, d, "diff", "--name-only", "main...side"), "topic")
	runAt(t, d, "merge", "main")
	for _, o := range []string{"--first-parent", "--merges", "--no-merges", "--all"} {
		equal(t, runAt(t, d, "rev-list", "--count", o, "HEAD"), git(t, d, "rev-list", "--count", o, "HEAD"))
	}
	graph := runAt(t, d, "log", "--oneline", "--graph", "--decorate", "--all")
	for _, s := range []string{"HEAD -> side", "main", "|\\", "* "} {
		if !strings.Contains(graph, s) {
			t.Fatal(graph)
		}
	}
	list := func(v string) string { x := strings.Split(v, "\n"); slices.Sort(x); return strings.Join(x, "\n") }
	equal(t, list(runAt(t, d, "rev-list", "--objects", "HEAD")), list(git(t, d, "rev-list", "--objects", "HEAD")))
	reject(t, d, "log", "--follow")
	reject(t, d, "log", "--grep=[")
	reject(t, d, "log", "--since=bad")
}
func TestDiffAlgorithmRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(92))
	random := func() []string {
		var s []string
		for i := rng.Intn(45); i > 0; i-- {
			s = append(s, fmt.Sprint(rng.Intn(8))+"\n")
		}
		return s
	}
	for i := 0; i < 400; i++ {
		a, b := random(), random()
		for _, alg := range []string{"myers", "patience", "histogram", "minimal"} {
			edits := changes(a, b, options{"--diff-algorithm": alg})
			var text strings.Builder
			text.WriteString("--- a/x\n+++ b/x\n")
			for _, h := range hunks(len(a), edits, i%5) {
				h.print(&text, a, nil)
			}
			if len(edits) == 0 {
				if !slices.Equal(a, b) {
					t.Fatal("lost change")
				}
				continue
			}
			p, e := parsePatch(text.String(), nil)
			if e != nil {
				t.Fatalf("%s %v\n%s", alg, e, text.String())
			}
			raw, e := p[0].apply([]byte(strings.Join(a, "")))
			if e != nil {
				t.Fatal(e)
			}
			equal(t, string(raw), strings.Join(b, ""))
		}
	}
}
func TestDiffHunksAndInteractiveIndex(t *testing.T) {
	dir, d := projectFixture(t)
	between := strings.Repeat("middle\n", 15)
	old, next := "one\n"+between+"last", "ONE\n"+between+"LAST"
	recordFile(t, d, "text file", old)
	save(t, d, "text file", next)
	for _, alg := range []string{"myers", "minimal", "patience", "histogram"} {
		patch := runAt(t, d, "diff", "--diff-algorithm="+alg)
		if strings.Count(patch, "@@ -") != 2 {
			t.Fatal(patch)
		}
		save(t, dir, "change.diff", patch+"\n")
		git(t, d, "apply", "--check", "-R", filepath.Join(dir, "change.diff"))
	}
	equal(t, runAt(t, d, "diff", "--numstat"), git(t, d, "diff", "--numstat"))
	if !strings.Contains(runAt(t, d, "diff", "--stat"), "2 insertions(+)") || !strings.Contains(runAt(t, d, "diff", "--word-diff"), "[-one-]{+ONE+}") || !strings.Contains(runAt(t, d, "diff", "--color"), "\x1b[") {
		t.Fatal("diff formats")
	}
	reject(t, d, "diff", "--exit-code")
	reject(t, d, "diff", "--diff-algorithm=wrong")
	withInput(t, "y\nn\n", func() { runAt(t, d, "add", "-p", "--", "text file") })
	equal(t, git(t, d, "show", ":text file"), "ONE\n"+between+"last")
	equal(t, contents(t, d, "text file"), next)
	runAt(t, d, "add", "text file")
	runAt(t, d, "commit", "-m", "both")
	save(t, d, "copy", next)
	runAt(t, d, "add", "copy")
	equal(t, runAt(t, d, "diff", "--cached", "--name-status", "--find-copies-harder"), "C100\ttext file\tcopy")
	save(t, d, "text file", "ONE \n"+between+"LAST")
	equal(t, runAt(t, d, "diff", "-w"), "")
}
func withInput(t *testing.T, data string, fn func()) {
	t.Helper()
	dir := t.TempDir()
	save(t, dir, "input", data)
	f, e := os.Open(filepath.Join(dir, "input"))
	if e != nil {
		t.Fatal(e)
	}
	old := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = old; f.Close() }()
	fn()
}
func TestPatchExchange(t *testing.T) {
	dir, d := projectFixture(t)
	recordFile(t, d, "bin", strings.Repeat("x\x00y", 1024))
	base := runAt(t, d, "rev-parse", "HEAD")
	runAt(t, d, "mv", "root", "file with space")
	save(t, d, "bin", strings.Repeat("x\x00y", 1023)+"zzz")
	save(t, d, "新文件", "no final newline")
	save(t, d, "empty", "")
	runAt(t, d, "add", "-A")
	runAt(t, d, "commit", "-m", "updated")
	want := git(t, d, "rev-parse", "HEAD^{tree}")
	for _, source := range []func(*testing.T, string, ...string) string{runAt, git} {
		patch := source(t, d, "diff", "--binary", base, "HEAD") + "\n"
		file := filepath.Join(dir, "fix.patch")
		save(t, dir, "fix.patch", patch)
		git(t, d, "apply", "--check", "--reverse", file)
		runAt(t, d, "apply", "--check", "--index", "-R", file)
		runAt(t, d, "apply", "--index", "-R", file)
		equal(t, git(t, d, "write-tree"), git(t, d, "rev-parse", base+"^{tree}"))
		runAt(t, d, "apply", "--cached", file)
		equal(t, git(t, d, "write-tree"), want)
		runAt(t, d, "apply", file)
		equal(t, runAt(t, d, "status", "-s"), "")
	}
	save(t, dir, "bad.patch", "--- a/empty\n+++ b/empty\n@@ -0,0 +1 @@\n+x\n--- a/bin\n+++ b/bin\n@@ -1 +1 @@\n-missing\n+y\n")
	reject(t, d, "apply", "--index", filepath.Join(dir, "bad.patch"))
	equal(t, runAt(t, d, "status", "-s"), "")
	for _, name := range []string{"a/../escape", "a/.git/config", "a/.revfloe/HEAD"} {
		withInput(t, "--- /dev/null\n+++ "+name+"\n@@ -0,0 +1 @@\n+x\n", func() { reject(t, d, "apply") })
	}
}
func TestPatchMailAndIDs(t *testing.T) {
	dir, d := projectFixture(t)
	base := runAt(t, d, "rev-parse", "HEAD")
	recordFile(t, d, "a", "one\n")
	save(t, d, "a", "two\n")
	save(t, d, "b", "b\n")
	runAt(t, d, "add", "-A")
	runAt(t, d, "commit", "-m", "第二次\n\nbody")
	want := git(t, d, "rev-parse", "HEAD^{tree}")
	patch := git(t, d, "diff", base, "HEAD") + "\n"
	for _, flag := range []string{"--stable", "--unstable"} {
		c := exec.Command("git", "patch-id", flag)
		c.Dir = d
		c.Stdin = strings.NewReader(patch)
		b, e := c.Output()
		if e != nil {
			t.Fatal(e)
		}
		withInput(t, patch, func() { equal(t, runAt(t, d, "patch-id", flag), strings.TrimSpace(string(b))) })
	}
	own := runAt(t, d, "format-patch", "--stdout", base+"..HEAD") + "\n"
	native := git(t, d, "format-patch", "--stdout", base+"..HEAD") + "\n"
	runAt(t, d, "switch", "-c", "native", base)
	save(t, dir, "series.mbox", own)
	git(t, d, "am", filepath.Join(dir, "series.mbox"))
	equal(t, git(t, d, "rev-parse", "HEAD^{tree}"), want)
	runAt(t, d, "switch", "-c", "imported", base)
	withInput(t, native, func() { runAt(t, d, "am") })
	equal(t, git(t, d, "rev-parse", "HEAD^{tree}"), want)
	equal(t, git(t, d, "log", "-2", "--format=%B"), git(t, d, "log", "-2", "--format=%B", "main"))
	git(t, d, "fsck", "--strict")
}
