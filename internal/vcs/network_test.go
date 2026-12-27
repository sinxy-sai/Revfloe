package vcs

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test executable plays the role of an external helper, or of the
// decrypted side of an SSH connection. Git itself handles the other end.
func TestMain(m *testing.M) {
	if len(os.Args) >= 5 && os.Args[1] == "-C" && (os.Args[3] == monitorName || os.Args[3] == "maintenance") {
		if e := Run(os.Args[1:], os.Stdout); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		os.Exit(0)
	}
	switch os.Getenv("REVFLOE_TEST_PROCESS") {
	case "lfs-ssh":
		last := os.Args[len(os.Args)-1]
		if last == "-G" {
			os.Exit(0)
		}
		for _, op := range []string{"upload", "download"} {
			if (strings.HasPrefix(last, "git-lfs-transfer ") || strings.Contains(strings.Join(os.Args, " "), "git-lfs-transfer ")) && strings.HasSuffix(last, op) {
				if err := Run([]string{"lfs-transfer", os.Getenv("REVFLOE_TEST_BARE"), op}, os.Stdout); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(51)
				}
				os.Exit(0)
			}
		}
		fmt.Fprintf(os.Stderr, "unexpected fixture invocation %q\n", os.Args[1:])
		os.Exit(52)
	case "editor":
		testEditor()
	case "stdio":
		if err := Run(os.Args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "ssh":
		if len(os.Args) < 4 || os.Getenv("REVFLOE_HTTP_PASSWORD") != "" {
			os.Exit(31)
		}
		last := os.Args[len(os.Args)-1]
		service, _, _ := strings.Cut(last, " ")
		if service != uploadService && service != receiveService {
			os.Exit(32)
		}
		if os.Args[len(os.Args)-2] != "git.example.org" || !strings.Contains(last, "repo.git") {
			os.Exit(33)
		}
		cmd := exec.Command("git", strings.TrimPrefix(service, "git-"), os.Getenv("REVFLOE_TEST_BARE"))
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			os.Exit(34)
		}
		if os.Getenv("REVFLOE_TEST_EXIT") != "" {
			os.Exit(35)
		}
		os.Exit(0)
	case "credential":
		if len(os.Args) != 2 {
			os.Exit(41)
		}
		if os.Getenv("REVFLOE_HTTP_PASSWORD") != "" || os.Getenv("REVFLOE_SERVE_WRITE_TOKEN") != "" {
			os.Exit(42)
		}
		c, err := parseCredential(os.Stdin, credential{}, false)
		if err != nil {
			os.Exit(43)
		}
		file, err := os.OpenFile(os.Getenv("REVFLOE_TEST_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(44)
		}
		fmt.Fprintln(file, os.Args[1], c.host, c.path, c.user, c.ready())
		file.Close()
		if os.Args[1] == "get" {
			fmt.Print(os.Getenv("REVFLOE_TEST_REPLY"))
		}
		os.Exit(0)
	case "askpass":
		if strings.HasPrefix(os.Args[1], "Username") {
			fmt.Println("tester")
		} else {
			fmt.Println("test-password")
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func processFixture(t *testing.T, role string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REVFLOE_TEST_PROCESS", role)
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	return exe
}

func TestSSHGitService(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git required")
	}
	d := lab(t)
	bare := filepath.Join(d, "origin.git")
	git(t, d, "init", "--bare", "-b", "main", bare)
	t.Setenv("REVFLOE_SSH", processFixture(t, "ssh"))
	t.Setenv("REVFLOE_TEST_BARE", bare)
	t.Setenv("REVFLOE_HTTP_PASSWORD", "must not reach SSH")
	t.Setenv("REVFLOE_TEST_EXIT", "")
	runAt(t, d, "clone", "--git", "ssh://git@git.example.org:2222/team/repo.git", "local")
	a := filepath.Join(d, "local")
	equal(t, runAt(t, a, "branch", "--show-current"), "main")
	first := recordFile(t, a, "note", "version one")
	runAt(t, a, "push")
	runAt(t, a, "push")
	equal(t, git(t, bare, "rev-parse", "main"), first)
	git(t, a, "tag", "-a", "v1", "-m", "First")
	git(t, a, "push", bare, "v1")
	scp := "git@git.example.org:team/repo.git"
	runAt(t, d, "clone", scp)
	b := filepath.Join(d, "repo")
	equal(t, runAt(t, b, "remote", "get-url", "origin"), scp)
	equal(t, contents(t, b, "note"), "version one")
	equal(t, runAt(t, b, "ls-remote", "--symref"), git(t, a, "ls-remote", "--symref", bare))
	equal(t, runAt(t, b, "ls-remote", "--tags"), git(t, a, "ls-remote", "--tags", bare))
	equal(t, runAt(t, b, "ls-remote", "--refs", "--heads"), git(t, a, "ls-remote", "--heads", bare))
	runAt(t, b, "fetch")
	for _, v := range []string{"0", "1", "2"} {
		runAt(t, b, "config", "protocol.version", v)
		runAt(t, a, "config", "protocol.version", v)
		tip := recordFile(t, a, "note", strings.Repeat("v"+v+"\n", 2048))
		runAt(t, a, "push")
		runAt(t, b, "pull", "--ff-only")
		equal(t, runAt(t, b, "rev-parse", "HEAD"), tip)
	}
	git(t, bare, "fsck", "--strict")
	old := runAt(t, b, "rev-parse", "origin/main")
	recordFile(t, a, "note", "wait for exit")
	runAt(t, a, "push")
	t.Setenv("REVFLOE_TEST_EXIT", "fail after sending pack")
	reject(t, b, "fetch")
	equal(t, runAt(t, b, "rev-parse", "origin/main"), old)
}

func TestSSHAddressesAndArguments(t *testing.T) {
	for _, tc := range []struct{ raw, user, host, port, path string }{
		{"git@host:project/repo.git", "git", "host", "", "project/repo.git"},
		{"ssh://git@[::1]:22/~/repo.git", "git", "::1", "22", "~/repo.git"},
		{"git@[::1]:relative", "git", "::1", "", "relative"},
		{"ssh://example.com:2222/a%20b%27c.git", "", "example.com", "2222", "/a b'c.git"},
		{"host:/absolute/path", "", "host", "", "/absolute/path"},
	} {
		e, err := remoteEndpoint(tc.raw)
		if err != nil || e.scheme != "ssh" || e.user != tc.user || e.host != tc.host || e.port != tc.port || e.path != tc.path {
			t.Fatal(tc, e, err)
		}
	}
	for _, addr := range []string{"./local:path", "C:/dev/repo.git", "C:\\dev\\repo.git", "relative/path@host"} {
		if _, _, ok := scpParts(addr); ok {
			t.Fatal(addr)
		}
	}
	for _, addr := range []string{"ssh://user:pass@host/a", "ssh://-host/x", "ssh://user%0d@host/x", "ssh://host:0/x", "ssh://host:65536/x", "ssh://host/x%00x", "ssh://host/abc%0apath", "host:-flag", "-oOption:repo", "ssh://host", "https://name:token@host/repo", "https://host/repo?secret", "https://host/repo#frag", "git://user@host/test", "ssh://a b/test", "user@host:repo\nextra"} {
		if _, err := remoteEndpoint(addr); err == nil {
			t.Errorf("accepted %s", addr)
		}
	}
	e, _ := remoteEndpoint("ssh://git@example.org:5000/team/a%20b%27c.git")
	args := sshArgs(e, uploadService, 2)
	equal(t, args[len(args)-1], "git-upload-pack '/team/a b'\\''c.git'")
	equal(t, strings.Join(args[len(args)-7:len(args)-1], " "), "-p 5000 -l git -- example.org")
	t.Setenv("REVFLOE_SSH", "")
	t.Setenv("GIT_SSH_COMMAND", "ssh -F \"path with spaces\" -i 'my key'")
	words, err := sshCommand()
	if err != nil || len(words) != 5 || words[2] != "path with spaces" || words[4] != "my key" {
		t.Fatal(words, err)
	}
	t.Setenv("GIT_SSH_COMMAND", "ssh | another")
	if _, err := sshCommand(); err == nil {
		t.Fatal("shell syntax accepted")
	}
}

// A single loopback client speaks the git-daemon greeting followed by
// a real stateful Git upload-pack session. No daemon or sshd required.
func TestGitTransport(t *testing.T) {
	d := lab(t)
	git(t, d, "init", "-b", "main", "source")
	src := filepath.Join(d, "source")
	tip := recordFile(t, src, "file", strings.Repeat("abcd", 4000))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	addr := listener.Addr().String()
	result := make(chan error, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			result <- err
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(30 * time.Second))
		greeting, err := nextPacket(c)
		if err != nil || string(greeting) != "git-upload-pack /repo.git\x00host="+addr+"\x00\x00version=2\x00" {
			result <- fmt.Errorf("invalid greeting: %q %v", greeting, err)
			return
		}
		cmd := exec.Command("git", "upload-pack", src)
		cmd.Env = append(os.Environ(), "GIT_PROTOCOL=version=2")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = c, c, os.Stderr
		result <- cmd.Run()
	}()
	runAt(t, d, "clone", "git://"+addr+"/repo.git", "copy")
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	equal(t, runAt(t, filepath.Join(d, "copy"), "rev-parse", "HEAD"), tip)
	reject(t, filepath.Join(d, "copy"), "push")
}

func TestGitUsesRevfloeServices(t *testing.T) {
	d := lab(t)
	bare := filepath.Join(d, "endpoint.git")
	work := filepath.Join(d, "writer")
	git(t, d, "init", "-b", "main", work)
	runAt(t, d, "init", "--bare", "-b", "main", bare)
	tip := recordFile(t, work, "shared", "first")
	exe := filepath.ToSlash(processFixture(t, "stdio"))
	prefix := "'" + strings.ReplaceAll(exe, "'", "'\\''") + "' "
	upload := "--upload-pack=" + prefix + "upload-pack"
	receive := "--receive-pack=" + prefix + "receive-pack"
	git(t, work, "push", receive, bare, "main")
	equal(t, runAt(t, bare, "rev-parse", "HEAD"), tip)
	for _, v := range []string{"0", "1", "2"} {
		setting := "protocol.version=" + v
		copy := filepath.Join(d, "copy"+v)
		git(t, d, "-c", setting, "clone", "--no-local", upload, bare, copy)
		equal(t, git(t, copy, "rev-parse", "HEAD"), tip)
		tip = recordFile(t, work, "shared", "next "+v)
		git(t, work, "push", receive, bare, "main")
		git(t, copy, "-c", setting, "fetch", upload, "origin")
		equal(t, git(t, copy, "rev-parse", "origin/main"), tip)
		git(t, copy, "fsck", "--strict")
	}
	git(t, bare, "fsck", "--strict")
	reject(t, d, "upload-pack", "--advertise-refs", work)
}

func TestV2StatelessCommands(t *testing.T) {
	d := lab(t)
	bare := filepath.Join(d, "origin.git")
	runAt(t, d, "init", "--bare", "-b", "next", bare)
	t.Setenv("GIT_PROTOCOL", "version=2")
	opt := options{"--stateless-rpc": ""}
	ad := runAt(t, d, "upload-pack", "--stateless-rpc", "--advertise-refs", bare)
	if !strings.HasPrefix(ad, packet("version 2\n")) {
		t.Fatal("version not advertised")
	}
	var out bytes.Buffer
	cmd := packet("command=ls-refs\n") + "0001" + packet("unborn\n") + packet("symrefs\n") + "0000"
	if err := packService("upload-pack", bare, opt, strings.NewReader(cmd), &out); err != nil {
		t.Fatal(err)
	}
	equal(t, out.String(), packet("unborn HEAD symref-target:refs/heads/next\n")+"0000")
	fetch := packet("command=fetch\n") + "0001"
	for _, invalid := range []string{cmd + "trailing", fetch + packet("want "+strings.Repeat("f", 40)+"\n") + packet("done\n") + "0000", fetch + packet("deepen 1\n") + "0000", packet("command=ls-refs\n") + packet("object-format=sha256\n") + "00010000", packet("command=bad\n") + "00010000"} {
		if err := packService("upload-pack", bare, opt, strings.NewReader(invalid), io.Discard); err == nil {
			t.Errorf("bad request accepted %q", invalid)
		}
	}
}

func TestSmartHTTPProtocolVersions(t *testing.T) {
	d := lab(t)
	r, err := initRepo(filepath.Join(d, "bare.git"), "main", true, false)
	if err != nil {
		t.Fatal(err)
	}
	runAt(t, d, "init", "--git", "-b", "main", "writer")
	w := filepath.Join(d, "writer")
	recordFile(t, w, "story", "first")
	git(t, w, "tag", "-a", "v1", "-m", "test")
	git(t, w, "push", "--tags", r.dir, "main")
	srv := httptest.NewServer(r.handler(true))
	defer srv.Close()
	url := srv.URL + "/repo.git"
	for _, v := range []string{"0", "1", "2"} {
		save(t, d, ".gitconfig", "[protocol]\nversion="+v+"\n")
		client := filepath.Join(d, "client"+v)
		equal(t, runAt(t, d, "ls-remote", "--symref", url), git(t, d, "ls-remote", "--symref", url))
		runAt(t, d, "clone", "--git", url, client)
		equal(t, git(t, client, "rev-parse", "HEAD"), git(t, w, "rev-parse", "HEAD"))
		git(t, client, "fsck", "--strict")
	}
}

func TestSeparatePushURL(t *testing.T) {
	d := lab(t)
	for _, name := range []string{"read", "write"} {
		runAt(t, d, "init", "--bare", "-b", "main", name)
	}
	runAt(t, d, "init", "--git", "-b", "main", "work")
	w := filepath.Join(d, "work")
	runAt(t, w, "remote", "add", "origin", "git@example.org:repo.git")
	runAt(t, w, "remote", "set-url", "origin", "ssh://git@example.org:22/org/repo.git")
	equal(t, git(t, w, "remote", "get-url", "origin"), "ssh://git@example.org:22/org/repo.git")
	runAt(t, w, "remote", "set-url", "origin", filepath.Join(d, "read"))
	runAt(t, w, "remote", "set-url", "--push", "origin", filepath.Join(d, "write"))
	equal(t, runAt(t, w, "remote", "get-url", "--push", "origin"), git(t, w, "remote", "get-url", "--push", "origin"))
	equal(t, runAt(t, w, "remote", "-v"), git(t, w, "remote", "-v"))
	before := contents(t, w, ".git/config")
	reject(t, w, "remote", "set-url", "--push", "origin", "https://user:secret@example.org/repo")
	equal(t, contents(t, w, ".git/config"), before)
	tip := recordFile(t, w, "file", "contents")
	runAt(t, w, "push")
	equal(t, git(t, filepath.Join(d, "write"), "rev-parse", "main"), tip)
	equal(t, runAt(t, w, "ls-remote", "origin"), "")
}

func TestProtocolFailures(t *testing.T) {
	for _, bad := range []string{"0003", "ffff", "zzzz", "0001", "0002", "0007ab", "000", "0009ERR x"} {
		if _, err := nextPacket(strings.NewReader(bad)); err == nil {
			t.Errorf("bad packet accepted %q", bad)
		}
	}
	for _, bad := range []string{packet("\x01body"), packet("\x03fatal") + "0000", packet("\x04other") + "0000", "0004", "0001"} {
		if _, err := io.ReadAll(&bandReader{src: strings.NewReader(bad)}); err == nil {
			t.Errorf("bad side band %q", bad)
		}
	}
	var b bytes.Buffer
	b.WriteString(packet("\x02progress"))
	raw := bytes.Repeat([]byte("ab"), 130000)
	if _, err := (bandWriter{&b}).Write(raw); err != nil {
		t.Fatal(err)
	}
	b.WriteString("0000")
	got, err := io.ReadAll(&bandReader{src: &b})
	if err != nil || !bytes.Equal(raw, got) {
		t.Fatal(err, len(got))
	}
	ref := "refs/heads/main"
	ok := packet("ok " + ref + "\n")
	unpack := packet("unpack ok\n")
	for _, bad := range []string{ok + "0000", unpack + ok, unpack + ok + ok + "0000", unpack + packet("ok refs/heads/other\n") + "0000", unpack + packet("ng "+ref+" denied\n") + "0000", unpack + ok + "0000other"} {
		if pushReport(strings.NewReader(bad), ref) == nil {
			t.Error("accepted incomplete push status")
		}
	}
	for _, bad := range []string{packet("version 2\n") + packet("object-format=sha256\n") + "0000", packet("version 1\n") + packet(zeroID+" refs/heads/x\n") + "0000", packet("ERR refused\n") + "0000"} {
		s := wireSession{service: uploadService, caps: map[string]string{}, refs: map[string]string{}}
		if s.advertisement(strings.NewReader(bad)) == nil {
			t.Error("invalid advertisement accepted")
		}
	}
}
