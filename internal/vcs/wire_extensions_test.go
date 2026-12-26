package vcs

import (
	"bufio"
	"io"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestFetchAcknowledgements(t *testing.T) {
	x, y := strings.Repeat("a", 40), strings.Repeat("b", 40)
	have := map[string]bool{x: true, y: true}
	ack := func(s string) string { return packet("ACK " + s + "\n") }
	for _, data := range []string{"PACK\x00\x00\x00\x02", packet("\x01PACK") + "0000"} {
		for _, tc := range []struct {
			response string
			detailed bool
		}{{ack(x) + ack(y), false}, {ack(y), false}, {packet("NAK\n"), false}, {ack(x+" common") + ack(y+" common") + ack(y), true}} {
			r := bufio.NewReader(strings.NewReader(tc.response + data))
			if e := readFetchACKs(r, have, tc.detailed); e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(r)
			if e != nil {
				t.Fatal(e)
			}
			equal(t, string(b), data)
		}
	}
	for _, response := range []string{ack(x) + ack(strings.Repeat("c", 40)), ack(x + " ready"), "0000", ack(x) + "0008ACK "} {
		if readFetchACKs(bufio.NewReader(strings.NewReader(response)), have, false) == nil {
			t.Fatal("invalid response accepted")
		}
	}
}
func TestMirrorAndMultiplePush(t *testing.T) {
	d, src := projectFixture(t)
	runAt(t, src, "update-ref", "refs/notes/testing", "HEAD")
	runAt(t, src, "branch", "side")
	runAt(t, src, "tag", "v1")
	mirror := filepath.Join(d, "mirror")
	runAt(t, d, "clone", "--mirror", src, mirror)
	equal(t, git(t, mirror, "show-ref"), git(t, src, "show-ref"))
	equal(t, git(t, mirror, "config", "remote.origin.fetch"), "+refs/*:refs/*")
	equal(t, git(t, mirror, "rev-parse", "--is-bare-repository"), "true")
	runAt(t, src, "branch", "-d", "side")
	runAt(t, mirror, "fetch", "--prune", "origin")
	equal(t, git(t, mirror, "show-ref"), git(t, src, "show-ref"))
	one, two := filepath.Join(d, "one"), filepath.Join(d, "two")
	runAt(t, mirror, "remote", "add", "backups", one)
	for _, dst := range []string{one, two} {
		runAt(t, d, "init", "--bare", "-b", "main", dst)
		runAt(t, mirror, "remote", "set-url", "--add", "--push", "backups", dst)
	}
	equal(t, runAt(t, mirror, "remote", "get-url", "--push", "--all", "backups"), git(t, mirror, "remote", "get-url", "--push", "--all", "backups"))
	runAt(t, mirror, "push", "--mirror", "backups")
	runAt(t, mirror, "update-ref", "-d", "refs/tags/v1")
	runAt(t, mirror, "push", "--mirror", "backups")
	for _, dst := range []string{one, two} {
		equal(t, git(t, dst, "show-ref"), git(t, mirror, "show-ref"))
		git(t, dst, "fsck", "--strict")
	}
}
func TestPushCertificates(t *testing.T) {
	d, src := signingFixture(t, "ssh")
	bare := filepath.Join(d, "bare")
	runAt(t, d, "init", "--bare", "-b", "main", bare)
	runAt(t, bare, "config", "gpg.ssh.allowedSignersFile", filepath.ToSlash(filepath.Join(d, "allowed")))
	runAt(t, bare, "config", "receive.certNonceSeed", "example-test-seed")
	runAt(t, bare, "config", "receive.requireSignedPush", "true")
	installTestHook(t, bare, "pre-receive", "echo \"$GIT_PUSH_CERT_STATUS $GIT_PUSH_CERT_NONCE_STATUS $GIT_PUSH_OPTION_COUNT $GIT_PUSH_OPTION_0 $GIT_PUSH_OPTION_1\" > received")
	server := httptest.NewServer(testRepo(t, bare).handler(true))
	defer server.Close()
	runAt(t, src, "remote", "add", "peer", server.URL+"/repo.git")
	reject(t, src, "push", "peer", "main")
	runAt(t, src, "push", "--signed", "-o", "ci.skip", "--push-option=test", "peer", "main")
	equal(t, strings.TrimSpace(contents(t, bare, "received")), "G OK 2 ci.skip test")
	equal(t, git(t, bare, "rev-parse", "main"), git(t, src, "rev-parse", "HEAD"))
	recordFile(t, src, "root", "two")
	git(t, src, "push", "--signed", "-o", "first", "-o", "second", "peer", "main")
	equal(t, strings.TrimSpace(contents(t, bare, "received")), "G OK 2 first second")
	git(t, bare, "fsck", "--strict")
}
