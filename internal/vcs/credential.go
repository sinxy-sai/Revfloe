package vcs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const credentialLimit = 64 << 10

var errCredential = errors.New("invalid HTTPS credential or helper response")

type credential struct {
	host, path, user, password, token string
	expires                           int64
	ephemeral                         bool
}

func (c credential) ready() bool {
	return (c.user != "" && c.password != "" || c.token != "") && (c.expires == 0 || c.expires > time.Now().Unix())
}

func (c credential) encode() string {
	var b strings.Builder
	b.WriteString("capability[]=authtype\nprotocol=https\nhost=" + c.host + "\n")
	for _, entry := range [][2]string{{"path", c.path}, {"username", c.user}, {"password", c.password}} {
		if entry[1] != "" {
			b.WriteString(entry[0] + "=" + entry[1] + "\n")
		}
	}
	if c.token != "" {
		b.WriteString("authtype=Bearer\ncredential=" + c.token + "\n")
	}
	if c.ephemeral {
		b.WriteString("ephemeral=true\n")
	}
	if c.expires > 0 {
		fmt.Fprintf(&b, "password_expiry_utc=%d\n", c.expires)
	}
	b.WriteString("\n")
	return b.String()
}

func newCredential(raw string) (credential, error) {
	e, err := remoteEndpoint(raw)
	if err != nil || e.scheme != "https" {
		return credential{}, errCredential
	}
	u, _ := url.Parse(e.location)
	return credential{host: u.Host, path: strings.TrimPrefix(u.Path, "/")}, nil
}

// Read Git's blank-line terminated format. Helper output is allowed to
// supply secrets, never to redirect their destination or change its scope.
func parseCredential(src io.Reader, base credential, helper bool) (credential, error) {
	scan := bufio.NewScanner(io.LimitReader(src, credentialLimit+1))
	c := base
	var scheme, auth, raw string
	var size int
	for scan.Scan() {
		line := scan.Text()
		size += len(line) + 1
		if size > credentialLimit || unsafeText(line) {
			return credential{}, errCredential
		}
		if line == "" {
			break
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" {
			return credential{}, errCredential
		}
		switch k {
		case "protocol":
			scheme = v
		case "url":
			raw = v
		case "host":
			if !helper {
				c.host = v
			}
		case "path":
			if !helper {
				c.path = v
			}
		case "username":
			c.user = v
		case "password":
			c.password = v
		case "authtype":
			auth = v
		case "credential":
			c.token = v
		case "ephemeral":
			c.ephemeral = v == "true" || v == "1"
		case "password_expiry_utc":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n <= 0 {
				return credential{}, errCredential
			}
			c.expires = n
		case "quit":
			if helper && (v == "1" || strings.EqualFold(v, "true")) {
				return credential{}, errors.New("credential helper cancelled authentication")
			}
		}
	}
	if scan.Err() != nil {
		return credential{}, errCredential
	}
	if helper {
		if raw != "" || scheme != "" && scheme != "https" {
			return credential{}, errCredential
		}
	} else if raw != "" {
		u, err := newCredential(raw)
		if err != nil {
			return credential{}, err
		}
		c.host, c.path = u.host, u.path
	} else {
		if scheme != "https" || c.host == "" || strings.ContainsAny(c.host, "/%@?#") || strings.HasPrefix(c.path, "/") {
			return credential{}, errCredential
		}
		if addr, err := newCredential("https://" + c.host); err != nil || addr.host != c.host {
			return credential{}, errCredential
		}
	}
	if strings.Contains(c.user, ":") || c.token != "" && (!strings.EqualFold(auth, "Bearer") || c.password != "" || strings.Contains(c.token, " ")) {
		return credential{}, errCredential
	}
	return c, nil
}

type credentials struct {
	helpers []string
	user    string
	usePath bool
}

func credentialSection(section string, c credential) bool {
	area, scope, found := strings.Cut(section, " ")
	if !strings.EqualFold(area, "credential") {
		return false
	}
	if !found {
		return true
	}
	if len(scope) < 3 || scope[0] != '"' || scope[len(scope)-1] != '"' {
		return false
	}
	u, err := newCredential(scope[1 : len(scope)-1])
	return err == nil && strings.EqualFold(c.host, u.host) && (u.path == "" || c.path == u.path || strings.HasPrefix(c.path, u.path+"/"))
}

// Only system/global config and explicit environment variables may name
// executables. Never accept helper commands from a repository or the wire.
func credentialSettings(c credential) credentials {
	var cfg credentials
	paths := configPaths()
	for i := len(paths) - 1; i >= 0; i-- {
		f, err := os.Open(paths[i])
		if err != nil {
			continue
		}
		scan := bufio.NewScanner(f)
		match := false
		for scan.Scan() {
			l := strings.TrimSpace(scan.Text())
			if strings.HasPrefix(l, "[") {
				match = strings.HasSuffix(l, "]") && credentialSection(strings.TrimSpace(l[1:len(l)-1]), c)
				continue
			}
			if !match {
				continue
			}
			k, v, ok := strings.Cut(l, "=")
			if !ok {
				v = "true"
			}
			v = strings.TrimSpace(v)
			if strings.HasPrefix(v, "\"") && strings.HasSuffix(v, "\"") && len(v) >= 2 {
				v = v[1 : len(v)-1]
			}
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "username":
				if !unsafeText(v) && !strings.Contains(v, ":") {
					cfg.user = v
				}
			case "usehttppath":
				cfg.usePath = gitTrue(v)
			case "helper":
				if v == "" {
					cfg.helpers = nil
				} else {
					cfg.helpers = append(cfg.helpers, v)
				}
			}
		}
		f.Close()
	}
	if h, ok := os.LookupEnv("REVFLOE_CREDENTIAL_HELPER"); ok {
		cfg.helpers = nil
		if h != "" {
			cfg.helpers = []string{h}
		}
	}
	return cfg
}

func gitTrue(v string) bool {
	switch strings.ToLower(v) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

func (cfg credentials) scope(c credential) credential {
	if !cfg.usePath {
		c.path = ""
	}
	if c.user == "" {
		c.user = cfg.user
	}
	return c
}

func helperProgram(spec string) (string, []string, error) {
	// No shell, command expansions, relative filenames or automatic search
	// in the worktree. A full path can contain spaces.
	if filepath.IsAbs(spec) && !unsafeText(spec) {
		return spec, nil, nil
	}
	fields := strings.Fields(spec)
	if len(fields) == 0 || !validHost(fields[0]) || strings.ContainsAny(fields[0], ":.") || unsafeText(spec) {
		return "", nil, errors.New("unsupported credential helper; use a Git helper name or absolute executable path")
	}
	name := "git-credential-" + fields[0]
	if program, err := exec.LookPath(name); err == nil && filepath.IsAbs(program) {
		return program, fields[1:], nil
	}
	if dir := os.Getenv("GIT_EXEC_PATH"); filepath.IsAbs(dir) {
		if program, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return program, fields[1:], nil
		}
	}
	if runtime.GOOS == "windows" {
		root := filepath.Dir(systemConfigDir())
		for _, folder := range []string{"mingw64/bin", "mingw64/libexec/git-core", "mingw32/bin", "mingw32/libexec/git-core"} {
			if program, err := exec.LookPath(filepath.Join(root, folder, name)); err == nil && filepath.IsAbs(program) {
				return program, fields[1:], nil
			}
		}
	}
	// Some Git distributions install cache and store as built-ins only.
	// Fall back only for these explicitly configured standard helpers.
	if fields[0] == "cache" || fields[0] == "store" {
		if git, err := exec.LookPath("git"); err == nil && filepath.IsAbs(git) {
			return git, append([]string{"credential-" + fields[0]}, fields[1:]...), nil
		}
	}
	return "", nil, errors.New("configured Git credential helper not found")
}

func credentialProgram(program string, args []string, input string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = childEnv()
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	cmd.Stdin = strings.NewReader(input)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", errCredential
	}
	if cmd.Start() != nil {
		return "", errors.New("could not launch credential program")
	}
	data, err := io.ReadAll(io.LimitReader(stdout, credentialLimit+1))
	if err != nil || len(data) > credentialLimit {
		cancel()
		cmd.Wait()
		return "", errCredential
	}
	if cmd.Wait() != nil {
		return "", errors.New("credential program failed")
	}
	return string(data), nil
}

func runHelper(spec, operation string, c credential) (string, error) {
	exe, args, err := helperProgram(spec)
	if err != nil {
		return "", err
	}
	return credentialProgram(exe, append(args, operation), c.encode())
}

func (cfg credentials) fill(c credential) (credential, error) {
	c = cfg.scope(c)
	var last error
	for _, h := range cfg.helpers {
		if c.ready() {
			return c, nil
		}
		output, err := runHelper(h, "get", c)
		if err != nil {
			last = err
			continue
		}
		c, err = parseCredential(strings.NewReader(output), c, true)
		if err != nil {
			return credential{}, err
		}
		if c.expires != 0 && c.expires <= time.Now().Unix() {
			c.password, c.token, c.expires = "", "", 0
		}
	}
	if !c.ready() {
		ask := os.Getenv("REVFLOE_ASKPASS")
		if ask == "" {
			ask = os.Getenv("GIT_ASKPASS")
		}
		if ask != "" && os.Getenv("GIT_TERMINAL_PROMPT") != "0" {
			for _, p := range []struct {
				label string
				dst   *string
			}{{"Username", &c.user}, {"Password", &c.password}} {
				if *p.dst != "" {
					continue
				}
				v, err := credentialProgram(ask, []string{p.label + " for https://" + c.host + ": "}, "")
				if err != nil {
					return credential{}, err
				}
				v = strings.TrimRight(v, "\r\n")
				if v == "" || unsafeText(v) || p.dst == &c.user && strings.Contains(v, ":") {
					return credential{}, errCredential
				}
				*p.dst = v
			}
		}
	}
	if c.ready() {
		return c, nil
	}
	if last != nil {
		return credential{}, last
	}
	return credential{}, errors.New("HTTPS authentication required; configure a credential helper or host-scoped credentials")
}

func (cfg credentials) notify(op string, c credential) error {
	if c.ephemeral {
		return nil
	}
	var result error
	for _, h := range cfg.helpers {
		if _, err := runHelper(h, op, c); err != nil {
			result = err
		}
	}
	return result
}

func credentialCommand(op string, src io.Reader, out io.Writer) error {
	if op != "fill" && op != "approve" && op != "reject" && op != "capability" {
		return errors.New("expected credential fill, approve, reject or capability")
	}
	if op == "capability" {
		_, err := fmt.Fprint(out, "version 0\ncapability authtype\n")
		return err
	}
	c, err := parseCredential(src, credential{}, false)
	if err != nil {
		return err
	}
	cfg := credentialSettings(c)
	switch op {
	case "fill":
		c, err = cfg.fill(c)
		if err != nil {
			return err
		}
		_, err = io.WriteString(out, c.encode())
		return err
	case "approve":
		if !c.ready() {
			return errCredential
		}
		return cfg.notify("store", cfg.scope(c))
	default:
		return cfg.notify("erase", cfg.scope(c))
	}
}
