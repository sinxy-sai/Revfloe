package vcs

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLFSSSHExternalProcess(t *testing.T) {
	dir, repo := projectFixture(t)
	bare := filepath.Join(dir, "server.git")
	runAt(t, dir, "init", "--bare", bare)
	helper := processFixture(t, "lfs-ssh")
	t.Setenv("REVFLOE_SSH", helper)
	t.Setenv("REVFLOE_TEST_BARE", bare)
	runAt(t, repo, "remote", "add", "origin", "ssh://git@git.example.org/team/repo.git")
	runAt(t, repo, "lfs", "track", "*.bin")
	runAt(t, repo, "add", ".gitattributes")
	recordFile(t, repo, "data.bin", strings.Repeat("raw\x00", 30000))
	runAt(t, repo, "lfs", "push", "origin", "main")
	runAt(t, repo, "lfs", "lock", "path with space.bin")
	reject(t, repo, "lfs", "lock", "path with space.bin")
	if !strings.Contains(runAt(t, repo, "lfs", "locks", "--verify", "--json"), "path with space.bin") {
		t.Fatal("missing SSH lock")
	}
	runAt(t, repo, "lfs", "unlock", "path with space.bin")
	equal(t, runAt(t, repo, "lfs", "locks"), "")
	value, ok := parseLFS([]byte(git(t, repo, "show", "HEAD:data.bin") + "\n"))
	if !ok {
		t.Fatal("invalid pointer")
	}
	remote, e := openRepo(bare, false)
	if e != nil {
		t.Fatal(e)
	}
	f, e := remote.lfsOpen(value)
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
	dst := filepath.Join(dir, "dest")
	runAt(t, dir, "init", "--git", dst)
	runAt(t, dst, "remote", "add", "origin", "git@git.example.org:team/repo.git")
	target, e := openRepo(dst, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = target.lfsTransfer(value, "origin", false); e != nil {
		t.Fatal(e)
	}
	if exec.Command("git", "lfs", "version").Run() != nil {
		return
	}
	t.Setenv("GIT_SSH", helper)
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH_VARIANT", "ssh")
	git(t, repo, "config", "lfs.ssh.automultiplex", "false")
	git(t, repo, "config", "lfs.sshtransfer", "always")
	recordFile(t, repo, "data.bin", "native payload\n")
	ptr, ok := parseLFS([]byte(git(t, repo, "show", "HEAD:data.bin") + "\n"))
	if !ok {
		t.Fatal("missing pointer")
	}
	git(t, repo, "lfs", "push", "--object-id", "origin", ptr.OID)
	f, e = remote.lfsOpen(ptr)
	if e != nil {
		t.Fatal(e)
	}
	f.Close()
}
