package vcs

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Exit without running deferred cleanup. A fresh process must be able to
// recover with only the repository files, even after a second interruption.
func TestTransactionCrashProcess(t *testing.T) {
	point := os.Getenv("REVFLOE_TEST_EXIT_AT")
	if point == "" {
		return
	}
	if !exists(".git/revfloe-test-fixture") {
		t.Fatal("not an isolated test repository")
	}
	r, err := discover(".", false, true)
	if err != nil {
		t.Fatal(err)
	}
	r.onCheckpoint = func(stage string) {
		if point == stage {
			os.Exit(83)
		}
	}
	switch os.Getenv("REVFLOE_TEST_ACTION") {
	case "migrate-refs":
		err = r.migrateRefs(options{"--ref-format": "reftable"}, io.Discard)
	case "rename-branch":
		err = r.mutate("branch", func() error { return r.renameBranch("main", "topic", false) })
	case "deepen":
		_, err = r.fetch("origin", nil, options{"--deepen": "2"}, io.Discard)
	case "rebase":
		err = r.mutate("rebase", func() error { return r.rebase([]string{"main"}, nil, io.Discard) })
	case "reset":
		err = r.mutate("reset", func() error { return r.reset("HEAD~1", false, true) })
	case "resume":
		err = r.recoverTransaction(false, true, io.Discard)
	case "rollback":
		err = r.recoverTransaction(false, false, io.Discard)
	case "switch":
		err = r.mutate("switch", func() error { return r.switchBranch("base", "", false, false) })
	case "commit":
		err = r.mutate("commit", func() error { return r.commitIndex("interrupted", io.Discard) })
	}
	t.Fatalf("did not stop at %s: %v", point, err)
}

func crashAt(t *testing.T, dir, action, stage string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestTransactionCrashProcess$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "REVFLOE_TEST_ACTION="+action, "REVFLOE_TEST_EXIT_AT="+stage)
	out, err := cmd.CombinedOutput()
	var e *exec.ExitError
	if !errors.As(err, &e) || e.ExitCode() != 83 {
		t.Fatalf("unexpected exit for %s: %v %s", stage, err, out)
	}
}

func crashLab(t *testing.T) (string, string, string) {
	t.Helper()
	d := lab(t)
	runAt(t, d, "init", "--git", "-b", "main")
	save(t, d, ".git/revfloe-test-fixture", "1")
	a := recordFile(t, d, "file", "base\n")
	b := recordFile(t, d, "file", "next\n")
	return d, a, b
}

func verifyCleanRecovery(t *testing.T, dir string) {
	t.Helper()
	if exists(filepath.Join(dir, ".git", journalDir)) {
		t.Fatal("transaction scratch directory retained")
	}
	if err := filepath.WalkDir(filepath.Join(dir, ".git"), func(path string, e os.DirEntry, err error) error {
		if strings.HasSuffix(path, ".lock") {
			return fmt.Errorf("stale Git lock: %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	equal(t, runAt(t, dir, "recover"), "No pending transaction.")
}

func TestCrashRollbackPhases(t *testing.T) {
	d, one, two := crashLab(t)
	save(t, d, "unrelated", "new")
	save(t, d, "file", "staged\x00bytes\r\n")
	runAt(t, d, "add", "file")
	save(t, d, "file", "local\x00edits")
	before := map[string]string{}
	for _, path := range []string{"file", "unrelated", ".git/HEAD", ".git/index", ".git/refs/heads/main", ".git/logs/HEAD", ".git/logs/refs/heads/main"} {
		before[path] = contents(t, d, path)
	}
	for _, point := range []string{"prepared", "active", "applied:file", "applied:index", "applied:ORIG_HEAD", "applied:logs/HEAD", "applied:refs/heads/main"} {
		t.Run(point, func(t *testing.T) {
			crashAt(t, d, "reset", point)
			status := runAt(t, d, "recover", "--status")
			if point != "prepared" {
				if !strings.Contains(status, "reset") || !strings.Contains(status, "worktree file") {
					t.Fatalf("missing status: %s", status)
				}
				reject(t, d, "commit", "-m", "unsafe")
				reject(t, d, "add", ".")
			}
			runAt(t, d, "recover")
			for path, data := range before {
				equal(t, contents(t, d, path), data)
			}
			if exists(filepath.Join(d, ".git/ORIG_HEAD")) {
				t.Fatal("ORIG_HEAD left behind")
			}
			equal(t, runAt(t, d, "rev-parse", "HEAD"), two)
			equal(t, runAt(t, d, "rev-parse", "HEAD@{1}"), one)
			verifyCleanRecovery(t, d)
		})
	}
}

func TestCrashContinueAndCommitPoint(t *testing.T) {
	for _, point := range []string{"active", "applied:file", "done"} {
		t.Run(point, func(t *testing.T) {
			dir, one, two := crashLab(t)
			crashAt(t, dir, "reset", point)
			if point == "active" {
				crashAt(t, dir, "resume", "applied:logs/HEAD")
			}
			if point == "done" {
				runAt(t, dir, "recover", "--abort")
			} else {
				runAt(t, dir, "recover", "--continue")
			}
			equal(t, runAt(t, dir, "rev-parse", "HEAD"), one)
			equal(t, contents(t, dir, "file"), "base\n")
			equal(t, runAt(t, dir, "rev-parse", "ORIG_HEAD"), two)
			equal(t, runAt(t, dir, "reflog", "--format=%H"), strings.Join([]string{one, two, one}, "\n"))
			verifyCleanRecovery(t, dir)
			equal(t, git(t, dir, "rev-parse", "main@{1}"), two)
			equal(t, git(t, dir, "status", "--porcelain"), "")
			git(t, dir, "fsck", "--strict")
		})
	}
}

func TestCrashSwitchAndCommit(t *testing.T) {
	dir, one, two := crashLab(t)
	runAt(t, dir, "branch", "base", one)
	crashAt(t, dir, "switch", "applied:HEAD")
	crashAt(t, dir, "rollback", "applied:logs/HEAD")
	runAt(t, dir, "recover", "--abort")
	equal(t, runAt(t, dir, "branch", "--show-current"), "main")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), two)
	equal(t, contents(t, dir, "file"), "next\n")
	save(t, dir, "extra", "x")
	runAt(t, dir, "add", "extra")
	crashAt(t, dir, "commit", "applied:logs/HEAD")
	runAt(t, dir, "recover", "--continue")
	equal(t, runAt(t, dir, "show", "HEAD:extra"), "x")
	equal(t, runAt(t, dir, "rev-parse", "HEAD@{1}"), two)
	equal(t, runAt(t, dir, "rev-parse", "main@{1}"), two)
	verifyCleanRecovery(t, dir)
}

func TestRecoveryRefusesChangedOrCorruptState(t *testing.T) {
	dir, _, two := crashLab(t)
	crashAt(t, dir, "reset", "applied:index")
	active := ".git/" + journalDir + "/active"
	original := contents(t, dir, active)
	save(t, dir, active, original+"!")
	reject(t, dir, "recover")
	save(t, dir, active, original)
	var manifest transaction
	if err := json.Unmarshal([]byte(original[sha256.Size:]), &manifest); err != nil {
		t.Fatal(err)
	}
	for _, c := range manifest.Changes {
		if !c.Work {
			continue
		}
		path := ".git/" + journalDir + "/" + c.Before.Hash
		backup := contents(t, dir, path)
		save(t, dir, path, "tampered")
		reject(t, dir, "recover", "--continue")
		save(t, dir, path, backup)
		c.Name = "../unsafe"
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	save(t, dir, active, string(append(sum[:], data...)))
	reject(t, dir, "recover")
	save(t, dir, active, original)
	saved := contents(t, dir, ".git/index")
	save(t, dir, "file", "edited after crash")
	reject(t, dir, "recover")
	reject(t, dir, "recover", "--continue")
	equal(t, contents(t, dir, "file"), "edited after crash")
	equal(t, contents(t, dir, ".git/index"), saved)
	save(t, dir, "file", "base\n")
	runAt(t, dir, "recover")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), two)
	verifyCleanRecovery(t, dir)
}

func TestForeignLocksAndConcurrentWrites(t *testing.T) {
	dir, one, two := crashLab(t)
	r, err := openRepo(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	f, err := r.guard()
	if err != nil {
		t.Fatal(err)
	}
	reject(t, dir, "reset", "--hard", one)
	reject(t, dir, "recover")
	f.Close()
	save(t, dir, ".git/logs/HEAD.lock", "held by Git")
	reject(t, dir, "reset", "--hard", one)
	equal(t, contents(t, dir, ".git/logs/HEAD.lock"), "held by Git")
	equal(t, contents(t, dir, "file"), "next\n")
	equal(t, runAt(t, dir, "rev-parse", "HEAD"), two)
	if err = os.Remove(filepath.Join(dir, ".git/logs/HEAD.lock")); err != nil {
		t.Fatal(err)
	}
	verifyCleanRecovery(t, dir)
	if err = r.mutate("stale", func() error {
		if err := r.setMeta("ORIG_HEAD", []byte(one+"\n")); err != nil {
			return err
		}
		save(t, dir, ".git/ORIG_HEAD", two+"\n")
		return nil
	}); err == nil {
		t.Fatal("overwrote concurrent edit")
	}
	equal(t, contents(t, dir, ".git/ORIG_HEAD"), two+"\n")
	before := contents(t, dir, ".git/index")
	var out bytes.Buffer
	if err = Run([]string{"-C", dir, "reset", "--hard", "missing"}, &out); err == nil {
		t.Fatal("reset succeeded")
	}
	equal(t, contents(t, dir, ".git/index"), before)
}

func TestRecoveryRequiresUnpublishedObjects(t *testing.T) {
	dir, _, tip := crashLab(t)
	save(t, dir, "new", "not yet committed")
	runAt(t, dir, "add", "new")
	before := contents(t, dir, ".git/logs/HEAD")
	crashAt(t, dir, "commit", "applied:logs/HEAD")
	log, err := parseLog([]byte(contents(t, dir, ".git/logs/HEAD")))
	if err != nil {
		t.Fatal(err)
	}
	id := log[len(log)-1].new
	if err = os.Remove(filepath.Join(dir, ".git", "objects", id[:2], id[2:])); err != nil {
		t.Fatal(err)
	}
	reject(t, dir, "recover", "--continue")
	equal(t, contents(t, dir, ".git/refs/heads/main"), tip+"\n")
	runAt(t, dir, "recover")
	equal(t, contents(t, dir, ".git/logs/HEAD"), before)
	equal(t, runAt(t, dir, "status", "-s"), "A  new")
	verifyCleanRecovery(t, dir)
}

func TestRecoveryDistinguishesMissingAndEmpty(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--git", "-b", "main")
	save(t, dir, ".git/revfloe-test-fixture", "1")
	recordFile(t, dir, "original/sub", "original")
	runAt(t, dir, "rm", "original/sub")
	recordFile(t, dir, "empty", "")
	crashAt(t, dir, "reset", "applied:index")
	if exists(filepath.Join(dir, "empty")) {
		t.Fatal("expected deletion during reset")
	}
	equal(t, contents(t, dir, "original/sub"), "original")
	runAt(t, dir, "recover", "--abort")
	if exists(filepath.Join(dir, "original/sub")) {
		t.Fatal("rollback left a newly created file")
	}
	equal(t, contents(t, dir, "empty"), "")
	equal(t, runAt(t, dir, "status", "-s"), "")
	verifyCleanRecovery(t, dir)
}

func TestFetchAllOrNothing(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "-b", "main", "a")
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	first := recordFile(t, a, "item", "one")
	runAt(t, dir, "clone", "a", "b")
	before := contents(t, b, ".revfloe/FETCH_HEAD")
	beforeLog := contents(t, b, ".revfloe/logs/refs/remotes/origin/main")
	second := recordFile(t, a, "item", "two")
	runAt(t, a, "branch", "topic")
	const lock = ".revfloe/refs/remotes/origin/topic.lock"
	save(t, b, lock, "external")
	reject(t, b, "fetch", "origin")
	equal(t, runAt(t, b, "rev-parse", "origin/main"), first)
	reject(t, b, "rev-parse", "origin/topic")
	equal(t, contents(t, b, ".revfloe/FETCH_HEAD"), before)
	equal(t, contents(t, b, ".revfloe/logs/refs/remotes/origin/main"), beforeLog)
	equal(t, contents(t, b, lock), "external")
	if err := os.Remove(filepath.Join(b, lock)); err != nil {
		t.Fatal(err)
	}
	runAt(t, b, "fetch", "origin")
	equal(t, runAt(t, b, "rev-parse", "origin/main"), second)
	equal(t, runAt(t, b, "rev-parse", "origin/topic"), second)
	equal(t, runAt(t, b, "rev-parse", "origin/main@{1}"), first)
	equal(t, contents(t, b, "item"), "one")
}
