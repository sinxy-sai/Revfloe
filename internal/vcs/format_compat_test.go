package vcs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func hasTables(t *testing.T) bool {
	dir := t.TempDir()
	return exec.Command("git", "init", "-q", "--ref-format=reftable", dir).Run() == nil
}
func TestRepositoryFormats(t *testing.T) {
	for _, algo := range []string{"sha1", "sha256"} {
		for _, refs := range []string{"files", "reftable"} {
			for _, creator := range []string{"git", "revfloe"} {
				t.Run(algo+"/"+refs+"/"+creator, func(t *testing.T) {
					parent := lab(t)
					d := filepath.Join(parent, "source")
					native := refs == "files" || hasTables(t)
					if creator == "git" && !native {
						t.Skip("installed Git predates reftable")
					}
					if creator == "git" {
						args := []string{"init", "--object-format=" + algo, "-b", "main"}
						if refs != "files" {
							args = append(args, "--ref-format="+refs)
						}
						git(t, parent, append(args, d)...)
						save(t, d, "file", "initial\n")
						git(t, d, "add", ".")
						git(t, d, "commit", "-m", "initial")
					} else {
						runAt(t, parent, "init", "--git", "--object-format", algo, "--ref-format", refs, "-b", "main", d)
						recordFile(t, d, "file", "initial\n")
					}
					equal(t, runAt(t, d, "rev-parse", "--show-object-format"), algo)
					equal(t, runAt(t, d, "rev-parse", "--show-ref-format"), refs)
					recordFile(t, d, "folder/large", strings.Repeat("repeat\n", 1000))
					id := recordFile(t, d, "folder/large", strings.Repeat("repeat\n", 1000)+"end\n")
					equal(t, runAt(t, d, "hash-object", "file"), runAt(t, d, "rev-parse", ":file"))
					runAt(t, d, "tag", "v1")
					runAt(t, d, "branch", "remove")
					runAt(t, d, "branch", "-d", "remove")
					runAt(t, d, "repack", "-ad")
					runAt(t, d, "fsck", "--full")
					equal(t, runAt(t, d, "log", "--format=%H", "-1"), id)
					if native {
						equal(t, git(t, d, "rev-parse", "HEAD"), id)
						equal(t, git(t, d, "hash-object", "file"), runAt(t, d, "hash-object", "file"))
						equal(t, git(t, d, "status", "--porcelain"), "")
						equal(t, git(t, d, "rev-parse", "v1"), id)
						git(t, d, "fsck", "--strict")
						equal(t, runAt(t, d, "reflog", "--format=%H", "HEAD"), git(t, d, "reflog", "--format=%H", "HEAD"))
						git(t, d, "switch", "-c", "git-side")
						save(t, d, "file", "git-side\n")
						git(t, d, "commit", "-am", "native")
						git(t, d, "repack", "-ad")
						runAt(t, d, "fsck", "--full")
						equal(t, runAt(t, d, "show", "HEAD:file"), "git-side")
						recordFile(t, d, "file", "final\n")
						equal(t, git(t, d, "show", "HEAD:file"), "final")
						git(t, d, "fsck", "--strict")
						equal(t, runAt(t, d, "reflog", "--format=%H", "HEAD"), git(t, d, "reflog", "--format=%H", "HEAD"))
					}
					dst := filepath.Join(parent, "copy")
					runAt(t, parent, "clone", "--git", d, dst)
					equal(t, runAt(t, dst, "rev-parse", "HEAD"), runAt(t, d, "rev-parse", "HEAD"))
					equal(t, git(t, dst, "rev-parse", "--show-object-format"), algo)
					git(t, dst, "fsck", "--strict")
				})
			}
		}
	}
}
func TestNativeSparseWrite(t *testing.T) {
	_, d := projectFixture(t)
	recordFile(t, d, "hide/f", "f")
	recordFile(t, d, "visible/a", "a")
	runAt(t, d, "sparse-checkout", "set", "--cone", "--sparse-index", "visible")
	recordFile(t, d, "visible/a", "changed")
	if !strings.Contains(contents(t, d, ".git/index"), "hide/\x00") {
		t.Fatal("missing on-disk sparse directory")
	}
	equal(t, runAt(t, d, "ls-files", "--sparse", "-s"), git(t, d, "ls-files", "--sparse", "-s"))
	if !strings.Contains(git(t, d, "ls-files", "--sparse"), "hide/") {
		t.Fatal("not compact")
	}
	runAt(t, d, "sparse-checkout", "reapply", "--no-sparse-index")
	if strings.Contains(contents(t, d, ".git/index"), "sdir") {
		t.Fatal("did not expand")
	}
	git(t, d, "fsck", "--strict")
}
func TestTableGuard(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "--git", "--ref-format=reftable")
	path := filepath.Join(dir, ".git", "reftable", "tables.list")
	orig, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	save(t, dir, ".git/reftable/tables.list", "../config\n")
	reject(t, dir, "status")
	save(t, dir, ".git/reftable/tables.list", string(orig))
	file := ".git/reftable/" + strings.TrimSpace(string(orig))
	raw := []byte(contents(t, dir, file))
	raw[len(raw)-1] ^= 1
	save(t, dir, file, string(raw))
	reject(t, dir, "status")
}
