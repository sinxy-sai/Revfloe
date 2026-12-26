package vcs

import (
	"bytes"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func authLab(t *testing.T) string {
	d := lab(t)
	for _, k := range []string{"REVFLOE_HTTP_HOST", "REVFLOE_HTTP_USER", "REVFLOE_HTTP_PASSWORD", "REVFLOE_HTTP_TOKEN", "REVFLOE_SERVE_READ_TOKEN", "REVFLOE_SERVE_WRITE_TOKEN", "REVFLOE_SSL_CAINFO", "GIT_SSL_CAINFO", "REVFLOE_ASKPASS", "GIT_ASKPASS"} {
		t.Setenv(k, "")
	}
	t.Setenv("REVFLOE_CREDENTIAL_HELPER", "")
	return d
}

func trustTestServer(t *testing.T, d string, srv *httptest.Server) string {
	t.Helper()
	save(t, d, "test-ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	t.Setenv("REVFLOE_SSL_CAINFO", filepath.Join(d, "test-ca.pem"))
	return strings.TrimPrefix(srv.URL, "https://")
}

func TestHTTPSAccess(t *testing.T) {
	d := authLab(t)
	opt := options{"--auth": "", "--allow-push": ""}
	if _, err := serveAuth(opt); err == nil {
		t.Fatal("authentication over plain HTTP")
	}
	opt["--tls-key"], opt["--tls-cert"] = "key", "cert"
	t.Setenv("REVFLOE_SERVE_READ_TOKEN", "read-test")
	if _, err := serveAuth(opt); err == nil {
		t.Fatal("absent write token accepted")
	}
	t.Setenv("REVFLOE_SERVE_WRITE_TOKEN", "read-test")
	if _, err := serveAuth(opt); err == nil {
		t.Fatal("identical tokens accepted")
	}
	t.Setenv("REVFLOE_SERVE_WRITE_TOKEN", "write-test")
	auth, err := serveAuth(opt)
	if err != nil {
		t.Fatal(err)
	}
	r, err := initRepo(filepath.Join(d, "repo.git"), "main", true, false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(r.serviceHandler(true, auth))
	defer srv.Close()
	location := srv.URL + "/repo.git"
	reject(t, d, "ls-remote", location)
	host := trustTestServer(t, d, srv)
	reject(t, d, "ls-remote", location)
	t.Setenv("REVFLOE_HTTP_HOST", host+"1")
	t.Setenv("REVFLOE_HTTP_TOKEN", "write-test")
	reject(t, d, "ls-remote", location)
	t.Setenv("REVFLOE_HTTP_HOST", host)
	t.Setenv("REVFLOE_HTTP_TOKEN", "read-test")
	runAt(t, d, "clone", location, "copy")
	a := filepath.Join(d, "copy")
	tip := recordFile(t, a, "note", "authenticated")
	reject(t, a, "push")
	if got, err := r.ref("refs/heads/main"); err != nil || got != "" {
		t.Fatal(got, err)
	}
	t.Setenv("REVFLOE_HTTP_TOKEN", "")
	t.Setenv("REVFLOE_HTTP_USER", "git")
	t.Setenv("REVFLOE_HTTP_PASSWORD", "write-test")
	runAt(t, a, "push")
	equal(t, runAt(t, d, "ls-remote", "--heads", location), tip+"\trefs/heads/main")
	if strings.Contains(contents(t, a, ".revfloe/config"), "write-test") {
		t.Fatal("secret stored in remote config")
	}
	t.Setenv("REVFLOE_HTTP_PASSWORD", "incorrect")
	reject(t, a, "fetch")
	t.Setenv("REVFLOE_HTTP_HOST", "")
	t.Setenv("REVFLOE_CREDENTIAL_HELPER", processFixture(t, "credential"))
	save(t, d, ".gitconfig", "[credential]\n useHttpPath=true\n")
	t.Setenv("REVFLOE_TEST_LOG", filepath.Join(d, "events"))
	t.Setenv("REVFLOE_TEST_REPLY", "username=reader\npassword=read-test\n\n")
	runAt(t, a, "fetch")
	reject(t, a, "push")
	t.Setenv("REVFLOE_TEST_REPLY", "username=reader\npassword=expired-test\n\n")
	reject(t, a, "fetch")
	t.Setenv("REVFLOE_TEST_REPLY", "authtype=Bearer\ncredential=write-test\nephemeral=true\n\n")
	runAt(t, a, "fetch")
	// The read-only account gets 403 for push. Only invalid credentials
	// (401) should be erased. Ephemeral bearer tokens are never persisted.
	equal(t, contents(t, d, "events"), fmt.Sprintf("get %s repo.git  false\nstore %s repo.git reader true\nget %s repo.git  false\nget %s repo.git  false\nerase %s repo.git reader true\nget %s repo.git  false\n", host, host, host, host, host, host))
}

func TestCredentialProtocol(t *testing.T) {
	d := authLab(t)
	helper := processFixture(t, "credential")
	t.Setenv("REVFLOE_TEST_LOG", filepath.Join(d, "events"))
	t.Setenv("REVFLOE_TEST_REPLY", "password=test-value\n\n")
	if err := os.Unsetenv("REVFLOE_CREDENTIAL_HELPER"); err != nil {
		t.Fatal(err)
	}
	save(t, d, ".gitconfig", "[credential]\n helper=wrong\n[credential \"https://example.org/team\"]\n username=tester\n useHttpPath=true\n helper=\n helper="+helper+"\n")
	input := "url=https://example.org/team/repo.git\n\n"
	var b bytes.Buffer
	if err := credentialCommand("fill", strings.NewReader(input), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "username=tester\npassword=test-value\n") {
		t.Fatal("credential not filled")
	}
	for _, op := range []string{"approve", "reject"} {
		if err := credentialCommand(op, strings.NewReader(b.String()), io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, contents(t, d, "events"), "get example.org team/repo.git tester false\nstore example.org team/repo.git tester true\nerase example.org team/repo.git tester true\n")
	for _, bad := range []string{"url=http://example.org\n", "url=https://user:secret@example.org\n", "url=https://example.org/%0dusername=foo\n", "host=bad/path\nprotocol=https\n", "host=bad\rexample\nprotocol=https\n", "protocol=https\nhost=host\nusername=one:two\n", "protocol=https\nhost=host\npassword=" + strings.Repeat("a", credentialLimit)} {
		if _, err := parseCredential(strings.NewReader(bad), credential{}, false); err == nil {
			t.Error("unsafe credential accepted")
		}
	}
	if _, _, err := helperProgram("!echo unsafe"); err == nil {
		t.Fatal("shell helper accepted")
	}
	if _, _, err := helperProgram("./helper"); err == nil {
		t.Fatal("relative helper accepted")
	}
	c := credential{host: "example.org", path: "team2/project"}
	cfg := credentialSettings(c)
	if cfg.usePath || cfg.user != "" || len(cfg.helpers) != 1 || cfg.helpers[0] != "wrong" {
		t.Fatal(cfg)
	}
	t.Setenv("REVFLOE_CREDENTIAL_HELPER", helper)
	t.Setenv("REVFLOE_TEST_REPLY", "username=tester\npassword=old\npassword_expiry_utc=1\n\n")
	if _, err := credentialSettings(c).fill(c); err == nil {
		t.Error("expired helper response accepted")
	}
	t.Setenv("REVFLOE_TEST_REPLY", "quit=true\n")
	if _, err := credentialSettings(c).fill(c); err == nil {
		t.Error("quit ignored")
	}
	t.Setenv("REVFLOE_CREDENTIAL_HELPER", "")
	t.Setenv("GIT_ASKPASS", processFixture(t, "askpass"))
	if _, err := credentialSettings(c).fill(c); err == nil {
		t.Error("interactive prompts enabled")
	}
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	got, err := credentialSettings(c).fill(c)
	if err != nil || got.user != "tester" || got.password != "test-password" {
		t.Fatal("askpass failure", err)
	}
}

func TestHTTPCredentialBoundaries(t *testing.T) {
	d := authLab(t)
	t.Setenv("REVFLOE_CREDENTIAL_HELPER", processFixture(t, "credential"))
	t.Setenv("REVFLOE_TEST_LOG", filepath.Join(d, "unexpected"))
	t.Setenv("REVFLOE_HTTP_TOKEN", "never-on-http")
	var leaks atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaks.Add(1)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer plain.Close()
	t.Setenv("REVFLOE_HTTP_HOST", strings.TrimPrefix(plain.URL, "http://"))
	reject(t, d, "ls-remote", plain.URL+"/test")
	if leaks.Load() != 0 || exists(filepath.Join(d, "unexpected")) {
		t.Fatal("credentials used over cleartext")
	}
	var redirects atomic.Int32
	dest := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
	defer dest.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	t.Setenv("REVFLOE_HTTP_HOST", trustTestServer(t, d, srv))
	reject(t, d, "ls-remote", srv.URL)
	if redirects.Load() != 0 {
		t.Fatal("redirect followed")
	}
	runAt(t, d, "init", "--git", "local")
	root := filepath.Join(d, "local")
	save(t, root, ".git/config", contents(t, root, ".git/config")+"\n[remote \"origin\"]\nurl=https://name:private-value@host/repo\n")
	if strings.Contains(runAt(t, root, "remote", "-v"), "private-value") {
		t.Fatal("URL leaked")
	}
	reject(t, root, "remote", "get-url", "origin")
}

// Exercise the actual Git helper protocol without using any personal
// keychain. Only synthetic data goes into a dedicated temporary file.
func TestGitCredentialHelper(t *testing.T) {
	d := authLab(t)
	if home, err := os.UserHomeDir(); err != nil || home != d {
		t.Fatal("helper home must be isolated")
	}
	execDir := git(t, d, "--exec-path")
	t.Setenv("GIT_EXEC_PATH", execDir)
	t.Setenv("REVFLOE_CREDENTIAL_HELPER", "store --file=revfloe-test.db")
	save(t, d, ".gitconfig", "[credential]\nuseHttpPath=true\n")
	scope := "protocol=https\nhost=example.org\npath=project/a.git\nusername=tester\n"
	if err := credentialCommand("approve", strings.NewReader(scope+"password=temporary-only\n\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := credentialCommand("fill", strings.NewReader(scope+"\n"), &b); err != nil || !strings.Contains(b.String(), "password=temporary-only\n") {
		t.Fatal("Git helper lookup failed", err)
	}
	if err := credentialCommand("fill", strings.NewReader(strings.Replace(scope, "a.git", "b.git", 1)+"\n"), io.Discard); err == nil {
		t.Fatal("matched a different repository")
	}
	if err := credentialCommand("reject", strings.NewReader(scope+"\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := credentialCommand("fill", strings.NewReader(scope+"\n"), io.Discard); err == nil {
		t.Fatal("Git helper did not erase credential")
	}
}

func TestHTTPAuthenticationSchemes(t *testing.T) {
	d := authLab(t)
	t.Setenv("REVFLOE_CREDENTIAL_HELPER", processFixture(t, "credential"))
	t.Setenv("REVFLOE_TEST_LOG", filepath.Join(d, "events"))
	t.Setenv("REVFLOE_TEST_REPLY", "username=reader\npassword=synthetic\n\n")
	var leaked atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
		w.Header().Set("WWW-Authenticate", "Digest realm=\"other\"")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	trustTestServer(t, d, srv)
	reject(t, d, "ls-remote", srv.URL)
	if leaked.Load() || exists(filepath.Join(d, "events")) {
		t.Fatal("unsupported authentication scheme used credentials")
	}
}

func TestHTTPSChallengeOnPost(t *testing.T) {
	d := authLab(t)
	r, err := initRepo(filepath.Join(d, "repo.git"), "main", true, false)
	if err != nil {
		t.Fatal(err)
	}
	handler := r.handler(true)
	var retries atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == "POST" && req.Header.Get("Authorization") != "Bearer test-token" {
			retries.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, req)
	}))
	defer srv.Close()
	trustTestServer(t, d, srv)
	t.Setenv("REVFLOE_CREDENTIAL_HELPER", processFixture(t, "credential"))
	t.Setenv("REVFLOE_TEST_LOG", filepath.Join(d, "events"))
	t.Setenv("REVFLOE_TEST_REPLY", "authtype=Bearer\ncredential=test-token\n\n")
	runAt(t, d, "init", "-b", "main", "local")
	root := filepath.Join(d, "local")
	runAt(t, root, "remote", "add", "origin", srv.URL+"/repo.git")
	tip := recordFile(t, root, "note", strings.Repeat("retry", 40000))
	runAt(t, root, "push")
	runAt(t, d, "clone", srv.URL+"/repo.git", "copy")
	equal(t, runAt(t, filepath.Join(d, "copy"), "rev-parse", "HEAD"), tip)
	if retries.Load() != 2 {
		t.Fatal(retries.Load())
	}
}
