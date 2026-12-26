package vcs

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"strings"
)

// TLS is required for tokens even for a loopback-only listener. The
// write token also grants read access; --allow-push is a separate gate.
type serviceAuth struct {
	read, write string
}

func serveAuth(o options) (*serviceAuth, error) {
	if o.has("--tls-cert") != o.has("--tls-key") || o.has("--tls-cert") && (o["--tls-key"] == "" || o["--tls-cert"] == "") {
		return nil, errors.New("supply both TLS certificate and key")
	}
	if !o.has("--auth") {
		return nil, nil
	}
	if !o.has("--tls-cert") {
		return nil, errors.New("--auth requires --tls-cert and --tls-key")
	}
	a := &serviceAuth{read: os.Getenv("REVFLOE_SERVE_READ_TOKEN"), write: os.Getenv("REVFLOE_SERVE_WRITE_TOKEN")}
	if a.read == "" || o.has("--allow-push") && a.write == "" || a.read == a.write || unsafeText(a.read+a.write) || strings.Contains(a.read+a.write, " ") {
		return nil, errors.New("set a read token and a distinct write token for writable service")
	}
	return a, nil
}

func tokenMatch(value, expected string) bool {
	a, b := sha256.Sum256([]byte(value)), sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1 && expected != ""
}

func (a *serviceAuth) allowed(w http.ResponseWriter, req *http.Request, write bool) bool {
	if a == nil {
		return true
	}
	if req.TLS == nil {
		http.Error(w, "TLS required", http.StatusForbidden)
		return false
	}
	_, value, basic := req.BasicAuth()
	if !basic {
		method, data, _ := strings.Cut(req.Header.Get("Authorization"), " ")
		if strings.EqualFold(method, "Bearer") {
			value = data
		}
	}
	canRead, canWrite := tokenMatch(value, a.read), tokenMatch(value, a.write)
	if !canRead && !canWrite {
		w.Header().Add("WWW-Authenticate", "Basic realm=\"Revfloe\"")
		w.Header().Add("WWW-Authenticate", "Bearer realm=\"Revfloe\"")
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return false
	}
	if write && !canWrite {
		http.Error(w, "push access denied", http.StatusForbidden)
		return false
	}
	return true
}
