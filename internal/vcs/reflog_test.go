package vcs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReflogGitRoundTrip(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--git", "-b", "main")
	one := recordFile(t, dir, "story", "first")
	two := recordFile(t, dir, "story", "second")
	for _, ref := range []string{"HEAD", "main", "refs/heads/main"} {
		equal(t, git(t, dir, "rev-parse", ref+"@{1}"), one)
		equal(t, runAt(t, dir, "rev-parse", ref+"@{0}"), two)
		equal(t, runAt(t, dir, "reflog", "show", "--format=%H %gd %gs", ref), git(t, dir, "reflog", "show", "--format=%H %gd %gs", ref))
	}
	equal(t, runAt(t, dir, "rev-parse", "@{1}"), one)
	equal(t, runAt(t, dir, "rev-parse", "HEAD@{0}~1"), one)
	reject(t, dir, "rev-parse", "HEAD@{55}")
	reject(t, dir, "rev-parse", "HEAD@{bad}")
	save(t, dir, "story", "git edit")
	git(t, dir, "add", "story")
	git(t, dir, "commit", "-m", "from git")
	three := git(t, dir, "rev-parse", "HEAD")
	equal(t, runAt(t, dir, "reflog", "-n", "1", "--format=%H %gs"), three+" commit: from git")
	equal(t, runAt(t, dir, "rev-parse", "main@{1}"), two)
	runAt(t, dir, "reset", "--hard", "HEAD@{2}")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), one)
	equal(t, git(t, dir, "rev-parse", "HEAD@{1}"), three)
	runAt(t, dir, "branch", "rescue", "HEAD@{1}")
	equal(t, git(t, dir, "rev-parse", "rescue"), three)
	runAt(t, dir, "switch", "rescue")
	equal(t, runAt(t, dir, "rev-parse", "@{-1}"), one)
	runAt(t, dir, "switch", "-")
	equal(t, runAt(t, dir, "branch", "--show-current"), "main")
	runAt(t, dir, "switch", "@{-1}")
	equal(t, runAt(t, dir, "branch", "--show-current"), "rescue")
	equal(t, runAt(t, dir, "log", "-g", "-n", "2"), runAt(t, dir, "reflog", "-n", "2"))
	equal(t, runAt(t, dir, "rev-parse", "HEAD@{1}"), one)
	equal(t, runAt(t, dir, "rev-parse", "@{0}"), three)
	runAt(t, dir, "switch", "--detach", two)
	recordFile(t, dir, "story", "detached")
	equal(t, runAt(t, dir, "rev-parse", "rescue@{0}"), three)
	equal(t, git(t, dir, "rev-parse", "HEAD@{1}"), two)
	equal(t, runAt(t, dir, "reflog", "--format=%H %gs", "HEAD"), git(t, dir, "reflog", "--format=%H %gs", "HEAD"))
	git(t, dir, "fsck", "--strict")
}

func TestReflogMaintenance(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--git", "-b", "main")
	one := recordFile(t, dir, "f", "one")
	two := recordFile(t, dir, "f", "two")
	three := recordFile(t, dir, "f", "three")
	runAt(t, dir, "reflog", "exists", "main")
	equal(t, runAt(t, dir, "reflog", "list"), "HEAD\nrefs/heads/main")
	runAt(t, dir, "reflog", "write", "refs/heads/main", three, two, "  manually\n  added\t entry ")
	equal(t, runAt(t, dir, "reflog", "-n", "1", "--format=%gs", "main"), "manually added entry")
	equal(t, runAt(t, dir, "rev-parse", "main"), three)
	reject(t, dir, "reflog", "write", "main", three, one, "short ref")
	reject(t, dir, "reflog", "write", "refs/heads/main", zeroID, one, "missing")
	initial := contents(t, dir, ".git/logs/refs/heads/main")
	runAt(t, dir, "reflog", "delete", "--dry-run", "main@{0}")
	reject(t, dir, "reflog", "delete", "main@{0}", "HEAD@{50}")
	equal(t, contents(t, dir, ".git/logs/refs/heads/main"), initial)
	runAt(t, dir, "reflog", "delete", "--rewrite", "main@{0}", "main@{2}")
	equal(t, git(t, dir, "rev-parse", "main@{1}"), one)
	lines := strings.Split(contents(t, dir, ".git/logs/refs/heads/main"), "\n")
	if !strings.HasPrefix(lines[1], one+" "+three) {
		t.Fatal(lines)
	}
	runAt(t, dir, "reflog", "delete", "--updateref", "main@{0}")
	equal(t, git(t, dir, "rev-parse", "main"), one)
	before := contents(t, dir, ".git/logs/HEAD")
	runAt(t, dir, "reflog", "expire", "-n", "--all", "--expire=all")
	equal(t, contents(t, dir, ".git/logs/HEAD"), before)
	runAt(t, dir, "reflog", "expire", "--expire=never", "--expire-unreachable=all", "--rewrite", "HEAD")
	equal(t, runAt(t, dir, "reflog", "--format=%H"), one)
	runAt(t, dir, "reflog", "expire", "--expire=all", "--all")
	equal(t, runAt(t, dir, "reflog"), "")
	runAt(t, dir, "reflog", "drop", "main")
	reject(t, dir, "reflog", "exists", "main")
	runAt(t, dir, "reflog", "drop", "--all")
	equal(t, runAt(t, dir, "reflog", "list"), "")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), one)
}

func TestReflogDateAndRetention(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "-b", "main")
	first := recordFile(t, dir, "story", "past")
	second := recordFile(t, dir, "story", "present")
	p := ".revfloe/logs/HEAD"
	log, err := parseLog([]byte(contents(t, dir, p)))
	if err != nil {
		t.Fatal(err)
	}
	log[0].identity = "A B <a@example.org> 946684800 +0000"
	save(t, dir, p, log[0].line()+log[1].line())
	equal(t, runAt(t, dir, "rev-parse", "HEAD@{2001-01-01}"), first)
	equal(t, runAt(t, dir, "rev-parse", "HEAD@{1.day.ago}"), first)
	equal(t, runAt(t, dir, "rev-parse", "HEAD@{now}"), second)
	runAt(t, dir, "reflog", "expire", "--expire=2001-01-01", "HEAD")
	equal(t, runAt(t, dir, "reflog", "--format=%H"), second)
	reject(t, dir, "reflog", "expire", "--expire=nonsense", "--all")
	if _, err := logTime("invalid", time.Now()); err == nil {
		t.Fatal("accepted invalid time")
	}
	save(t, dir, p, "broken record")
	reject(t, dir, "reflog")
	reject(t, dir, "fsck")
	runAt(t, dir, "fsck", "--no-reflogs")
	reject(t, dir, "reset", "--hard", first)
	equal(t, contents(t, dir, "story"), "present")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), second)
}

func TestReflogPolicyAndSync(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--bare", "-b", "main", "remote")
	bare := filepath.Join(dir, "remote")
	runAt(t, dir, "clone", "remote", "a")
	a := filepath.Join(dir, "a")
	first := recordFile(t, a, "work", "a")
	runAt(t, a, "push")
	reject(t, bare, "reflog", "exists", "main")
	equal(t, runAt(t, a, "rev-parse", "origin/main@{0}"), first)
	runAt(t, bare, "config", "core.logAllRefUpdates", "true")
	runAt(t, dir, "clone", "remote", "b")
	b := filepath.Join(dir, "b")
	equal(t, runAt(t, b, "reflog", "--format=%H"), first)
	second := recordFile(t, a, "work", "b")
	runAt(t, a, "push")
	equal(t, runAt(t, bare, "rev-parse", "main@{0}"), second)
	runAt(t, b, "pull", "--ff-only")
	equal(t, runAt(t, b, "rev-parse", "origin/main@{1}"), first)
	equal(t, runAt(t, b, "rev-parse", "HEAD@{1}"), first)
	runAt(t, b, "config", "core.logAllRefUpdates", "false")
	runAt(t, b, "branch", "nolog")
	reject(t, b, "reflog", "exists", "nolog")
	runAt(t, b, "config", "core.logAllRefUpdates", "always")
	runAt(t, b, "tag", "release")
	runAt(t, b, "reflog", "exists", "refs/tags/release")
	runAt(t, b, "branch", "temp")
	runAt(t, b, "branch", "-d", "temp")
	if _, err := os.Stat(filepath.Join(b, ".revfloe/logs/refs/heads/temp")); !os.IsNotExist(err) {
		t.Fatal("deleted branch log retained")
	}
}
