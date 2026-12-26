package vcs

import (
	"errors"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

const (
	uploadService  = "git-upload-pack"
	receiveService = "git-receive-pack"
)

var errRemote = errors.New("invalid remote address (omit passwords, HTTP userinfo, queries and fragments)")

type endpoint struct {
	location, scheme, user, host, port, path string
}

// A colon before the first slash denotes an scp-like name, except for
// drive prefixes. Brackets keep an IPv6 literal's colons out of this test.
func scpParts(s string) (string, string, bool) {
	n := 0
	if i := strings.IndexByte(s, '['); i == 0 || i > 0 && s[i-1] == '@' {
		if end := strings.IndexByte(s, ']'); end >= 0 {
			n = end + 1
		}
	}
	i := strings.IndexAny(s[n:], ":/\\")
	if i < 0 {
		return "", "", false
	}
	i += n
	if s[i] != ':' || i == 1 && asciiLetter(s[0]) {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

func asciiLetter(b byte) bool  { return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' }
func unsafeText(v string) bool { return strings.IndexFunc(v, unicode.IsControl) >= 0 }

func remoteEndpoint(location string) (endpoint, error) {
	var e endpoint
	if location == "" || unsafeText(location) || strings.TrimSpace(location) != location {
		return e, errRemote
	}
	e.location = location
	if strings.Contains(location, "://") {
		u, err := url.Parse(location)
		if err != nil || u.Opaque != "" || strings.ContainsAny(location, "?#\"\\;") || unsafeText(u.Path) || strings.Contains(u.Path, "\\") || u.User != nil && u.Scheme != "ssh" {
			return endpoint{}, errRemote
		}
		if u.Scheme == "file" {
			if u.Host != "" && u.Host != "localhost" || !strings.HasPrefix(u.Path, "/") {
				return endpoint{}, errRemote
			}
			location = u.Path
			if len(location) > 3 && location[2] == ':' && asciiLetter(location[1]) {
				location = location[1:]
			}
		} else {
			if u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ssh" && u.Scheme != "git" {
				return endpoint{}, errors.New("supported transports: local path, file, http, https, ssh and git")
			}
			e.scheme, e.host, e.port, e.path = u.Scheme, u.Hostname(), u.Port(), u.Path
			if strings.HasSuffix(u.Host, ":") {
				return endpoint{}, errRemote
			}
			if u.User != nil {
				if _, ok := u.User.Password(); ok || u.User.Username() == "" {
					return endpoint{}, errRemote
				}
				e.user = u.User.Username()
			}
			if e.scheme == "http" || e.scheme == "https" {
				e.location = strings.TrimRight(u.String(), "/")
			} else if strings.HasPrefix(e.path, "/~") {
				e.path = e.path[1:]
			}
		}
	} else if lhs, p, ok := scpParts(location); ok {
		if strings.ContainsAny(location, "#;\"\\") {
			return endpoint{}, errRemote
		}
		e.scheme, e.path = "ssh", p
		if user, h, hasUser := strings.Cut(lhs, "@"); hasUser {
			if user == "" {
				return endpoint{}, errRemote
			}
			e.user, lhs = user, h
		}
		if strings.HasPrefix(lhs, "[") && strings.HasSuffix(lhs, "]") {
			lhs = lhs[1 : len(lhs)-1]
		}
		e.host = lhs
	}
	if e.scheme == "" {
		abs, err := filepath.Abs(location)
		if err != nil {
			return endpoint{}, err
		}
		e.location = filepath.ToSlash(abs)
		e.path = e.location
		return e, nil
	}
	if e.host == "" || !validHost(e.host) || strings.HasPrefix(e.user, "-") || strings.IndexFunc(e.user, func(c rune) bool {
		return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || strings.ContainsRune("._+-", c))
	}) >= 0 {
		return endpoint{}, errRemote
	}
	if e.port != "" {
		if n, err := strconv.ParseUint(e.port, 10, 16); err != nil || n == 0 {
			return endpoint{}, errRemote
		}
	}
	if (e.scheme == "ssh" || e.scheme == "git") && (e.path == "" || strings.HasPrefix(e.path, "-") || len(e.path) > 64000) {
		return endpoint{}, errRemote
	}
	return e, nil
}

func validHost(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") {
		return false
	}
	if strings.Contains(s, ":") {
		return net.ParseIP(s) != nil
	}
	for i := range len(s) {
		if c := s[i]; !asciiLetter(c) && (c < '0' || c > '9') && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func (e endpoint) cloneName() (string, error) {
	name := strings.TrimSuffix(path.Base(e.path), ".git")
	if name == "" || name == "." || name == ".." || !filepath.IsLocal(name) || strings.ContainsAny(name, "/\\:") {
		return "", errors.New("specify a clone directory")
	}
	return name, nil
}

func remotePath(location string) (string, error) {
	e, err := remoteEndpoint(location)
	return e.location, err
}

func remoteDisplay(raw string) string {
	if _, err := remoteEndpoint(raw); err != nil {
		return "[invalid remote URL]"
	}
	return raw
}
