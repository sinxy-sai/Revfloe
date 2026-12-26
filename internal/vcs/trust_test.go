package vcs

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLayeredConfig(t *testing.T) {
	d, src := projectFixture(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
	t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(d, "system"))
	save(t, d, "system", "[sample]\n key = system\n")
	save(t, d, "branch", "[sample]\n key = included\n")
	save(t, d, ".gitconfig", "[sample]\n key = global\n[includeIf \"onbranch:main\"]\n path = branch\n[alias]\n here = rev-parse HEAD\n")
	runAt(t, src, "config", "sample.key", "local")
	runAt(t, src, "config", "extensions.worktreeConfig", "true")
	runAt(t, src, "config", "--worktree", "sample.key", "tree")
	equal(t, runAt(t, src, "here"), git(t, src, "rev-parse", "HEAD"))
	equal(t, runAt(t, src, "-c", "sample.key=cmd", "config", "--get-all", "sample.key"), "system\nglobal\nincluded\nlocal\ntree\ncmd")
	equal(t, runAt(t, src, "config", "--show-scope", "--get-all", "sample.key"), git(t, src, "config", "--show-scope", "--get-all", "sample.key"))
	runAt(t, src, "config", "--add", "sample.key", "second")
	runAt(t, src, "config", "--unset", "sample.key", "^local$")
	equal(t, runAt(t, src, "config", "--local", "--get-all", "sample.key"), "second")
	equal(t, contents(t, d, "branch"), "[sample]\n key = included\n")
	t.Setenv("GIT_INDEX_FILE", filepath.Join(d, "alternate.index"))
	runAt(t, src, "add", "root")
	equal(t, git(t, src, "ls-files"), "root")
}
func signingFixture(t *testing.T, kind string) (string, string) {
	d, src := projectFixture(t)
	if kind == "ssh" {
		if _, e := exec.LookPath("ssh-keygen"); e != nil {
			t.Skip(e)
		}
		p := filepath.Join(d, "key")
		if b, e := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", p).CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
		save(t, d, "allowed", "author@example.org "+contents(t, d, "key.pub"))
		runAt(t, src, "config", "gpg.format", "ssh")
		runAt(t, src, "config", "gpg.ssh.allowedSignersFile", filepath.ToSlash(filepath.Join(d, "allowed")))
		runAt(t, src, "config", "user.signingKey", filepath.ToSlash(p))
	} else {
		if runtime.GOOS == "windows" {
			t.Skip("isolated GnuPG agent test on Unix")
		}
		if _, e := exec.LookPath("gpg"); e != nil {
			t.Skip(e)
		}
		home := filepath.Join(d, "gnupg")
		if e := os.Mkdir(home, 0700); e != nil {
			t.Fatal(e)
		}
		t.Setenv("GNUPGHOME", home)
		t.Cleanup(func() { _ = exec.Command("gpgconf", "--kill", "gpg-agent").Run() })
		if b, e := exec.Command("gpg", "--batch", "--pinentry-mode", "loopback", "--passphrase", "", "--quick-generate-key", "Test Author <author@example.org>", "ed25519", "sign", "0").CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
		runAt(t, src, "config", "user.signingKey", "author@example.org")
	}
	return d, src
}
func TestSigningInterop(t *testing.T) {
	for _, kind := range []string{"ssh", "openpgp"} {
		t.Run(kind, func(t *testing.T) {
			d, src := signingFixture(t, kind)
			reject(t, src, "verify-commit", "HEAD")
			runAt(t, src, "commit", "--allow-empty", "-S", "-m", "signed")
			runAt(t, src, "tag", "-s", "-m", "signed", "v1")
			git(t, src, "verify-commit", "HEAD")
			git(t, src, "verify-tag", "v1")
			git(t, src, "commit", "-S", "--allow-empty", "-m", "other")
			git(t, src, "tag", "-s", "-m", "other", "v2")
			runAt(t, src, "verify-commit", "HEAD")
			runAt(t, src, "verify-tag", "v2")
			if kind == "ssh" {
				save(t, d, "allowed", "")
				reject(t, src, "verify-commit", "HEAD")
			}
		})
	}
}
func installTestHook(t *testing.T, dir, name, script string) {
	t.Helper()
	p := filepath.Join("hooks", name)
	if exists(filepath.Join(dir, ".git")) {
		p = filepath.Join(".git", p)
	}
	save(t, dir, p, "#!/bin/sh\n"+script+"\n")
	if e := os.Chmod(filepath.Join(dir, p), 0755); e != nil {
		t.Fatal(e)
	}
}
func TestCommitAndRemoteHooks(t *testing.T) {
	d, src := projectFixture(t)
	old := git(t, src, "rev-parse", "HEAD")
	installTestHook(t, src, "pre-commit", "exit 1")
	reject(t, src, "commit", "--allow-empty", "-m", "bad")
	equal(t, git(t, src, "rev-parse", "HEAD"), old)
	runAt(t, src, "commit", "--allow-empty", "--no-verify", "-m", "skip")
	installTestHook(t, src, "pre-commit", "exit 0")
	installTestHook(t, src, "commit-msg", "echo edited >> \"$1\"")
	runAt(t, src, "commit", "--allow-empty", "-m", "hello")
	if !strings.Contains(git(t, src, "log", "-1", "--format=%B"), "edited") {
		t.Fatal("hook ignored")
	}
	dest := filepath.Join(d, "bare")
	runAt(t, d, "init", "--bare", "-b", "main", dest)
	runAt(t, src, "remote", "add", "peer", dest)
	installTestHook(t, src, "pre-push", "exit 1")
	reject(t, src, "push", "peer", "main")
	installTestHook(t, src, "pre-push", "cat > sent")
	installTestHook(t, dest, "update", "exit 2")
	reject(t, src, "push", "peer", "main")
	equal(t, git(t, dest, "for-each-ref"), "")
	installTestHook(t, dest, "update", "echo \"$1\" > updated")
	installTestHook(t, dest, "pre-receive", "cat > incoming")
	installTestHook(t, dest, "post-receive", "cat > accepted")
	runAt(t, src, "push", "peer", "main")
	equal(t, contents(t, dest, "incoming"), contents(t, dest, "accepted"))
	equal(t, strings.TrimSpace(contents(t, dest, "updated")), "refs/heads/main")
	if !strings.Contains(contents(t, src, "sent"), "refs/heads/main") {
		t.Fatal("missing hook input")
	}
}
