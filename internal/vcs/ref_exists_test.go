package vcs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestRefPredicatesAndCeiling(t *testing.T) {
	d := pairedRepo(t)
	id := recordFile(t, d, "docs/a", "x")
	runAt(t, d, "tag", "-a", "-m", "v1", "ver")
	equal(t, runAt(t, d, "rev-parse", "ver^0"), id)
	compareGit(t, d, "ls-tree", "-r", "-t", "HEAD")
	runAt(t, d, "symbolic-ref", "refs/heads/broken", "refs/heads/absent")
	runAt(t, d, "show-ref", "--exists", "refs/heads/broken")
	if e := Run([]string{"-C", d, "show-ref", "--exists", "main"}, io.Discard); !errors.Is(e, ErrMissingRef) {
		t.Fatal(e)
	}
	runAt(t, d, "update-ref", "CHERRY_PICK_HEAD", "HEAD")
	equal(t, runAt(t, d, "show-ref", "--verify", "-s", "CHERRY_PICK_HEAD"), id)
	runAt(t, d, "update-ref", "-d", "CHERRY_PICK_HEAD")
	name := "refs/heads/bad...name"
	reject(t, d, "update-ref", name, id)
	save(t, d, ".git/"+name, id+"\n")
	runAt(t, d, "show-ref", "--exists", name)
	runAt(t, d, "update-ref", "-d", name)
	reject(t, d, "show-ref", "--exists", name)
	for _, unsafe := range []string{"refs/heads/../main", "refs/../config", "refs/heads/.bad..name", "refs/heads/bad..name.lock"} {
		reject(t, d, "update-ref", "-d", unsafe)
	}
	equal(t, git(t, d, "rev-parse", "HEAD"), id)
	t.Setenv("GIT_CEILING_DIRECTORIES", d)
	if _, e := os.Stat(filepath.Join(d, "docs")); e != nil {
		t.Fatal(e)
	}
	reject(t, filepath.Join(d, "docs"), "rev-parse", "HEAD")
}
