package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Delegate secret-key handling and trust decisions to the user's tools.
// Programs and arguments are passed separately, without a shell.
func toolPath(name string) string {
	if p, e := exec.LookPath(name); e == nil {
		return p
	}
	if runtime.GOOS == "windows" && filepath.Base(name) == name {
		root := filepath.Dir(systemConfigDir())
		for _, dir := range []string{"usr/bin", "bin"} {
			if p := filepath.Join(root, dir, name+".exe"); exists(p) {
				return p
			}
		}
	}
	return name
}
func (r *repo) signTool(ssh bool) string {
	name := "gpg"
	if ssh {
		name = "ssh-keygen"
	}
	// Only user-controlled configuration may choose a program.
	for i := len(r.configItems()) - 1; i >= 0; i-- {
		v := r.configItems()[i]
		if v.scope == "local" || v.scope == "worktree" {
			continue
		}
		if ssh && v.key == "gpg.ssh.program" || !ssh && (v.key == "gpg.program" || v.key == "gpg.openpgp.program") {
			return toolPath(v.value)
		}
	}
	return toolPath(name)
}
func signProcess(prog string, data []byte, args ...string) ([]byte, string, error) {
	c := exec.Command(prog, args...)
	c.Stdin = bytes.NewReader(data)
	var diag bytes.Buffer
	c.Stderr = &diag
	b, e := c.Output()
	if e != nil {
		return nil, diag.String(), fmt.Errorf("%s failed: %w: %s", filepath.Base(prog), e, strings.TrimSpace(diag.String()))
	}
	return b, diag.String(), nil
}
func (r *repo) wantSign(kind string) bool {
	o := r.runOpts
	return !o.has("--no-gpg-sign") && (o.has("-S") || o.has("--gpg-sign") || kind == "tag" && (o.has("-s") || o.has("--sign") || o.has("-u")) || r.boolean(kind, "gpgsign", false))
}
func (r *repo) sign(data []byte) ([]byte, error) {
	key := r.runOpts.get("--sign-key", r.setting("user", "signingkey"))
	var sig []byte
	var e error
	switch r.setting("gpg", "format") {
	case "", "openpgp":
		args := []string{"--armor", "--detach-sign", "--output", "-"}
		if key != "" {
			args = append(args, "--local-user", key)
		}
		sig, _, e = signProcess(r.signTool(false), data, args...)
	case "ssh":
		if key == "" {
			return nil, errors.New("set user.signingKey for SSH signing")
		}
		sig, _, e = signProcess(r.signTool(true), data, "-Y", "sign", "-n", "git", "-f", homePath(key), "-")
	default:
		return nil, errors.New("expected gpg.format openpgp or ssh")
	}
	if e != nil {
		return nil, e
	}
	sig = bytes.ReplaceAll(sig, []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(sig, []byte("-----BEGIN ")) {
		return nil, errors.New("signer did not produce an armored signature")
	}
	return append(bytes.TrimRight(sig, "\n"), '\n'), nil
}
func (r *repo) storeCommit(data []byte) (string, error) {
	if r.wantSign("commit") {
		sig, e := r.sign(data)
		if e != nil {
			return "", e
		}
		i := bytes.Index(data, []byte("\n\n"))
		if i < 0 {
			return "", errors.New("invalid commit headers")
		}
		key := "gpgsig"
		if r.sha256 {
			key += "-sha256"
		}
		header := key + " " + strings.ReplaceAll(strings.TrimRight(string(sig), "\n"), "\n", "\n ")
		data = bytes.Join([][]byte{data[:i+1], []byte(header), data[i:]}, nil)
	}
	return r.put(object{"commit", data})
}
func (r *repo) storeTag(data []byte) (string, error) {
	if r.wantSign("tag") {
		sig, e := r.sign(data)
		if e != nil {
			return "", e
		}
		data = append(data, sig...)
	}
	return r.put(object{"tag", data})
}
func splitSigned(data []byte) ([]byte, []byte, error) {
	off := -1
	for _, s := range []string{"-----BEGIN SSH SIGNATURE-----", "-----BEGIN PGP SIGNATURE-----"} {
		if i := bytes.LastIndex(data, []byte("\n"+s)); i >= 0 && i+1 > off {
			off = i + 1
		}
	}
	if off < 0 {
		return nil, nil, errors.New("missing signature")
	}
	return data[:off], data[off:], nil
}
func commitSignature(b []byte) ([]byte, []byte, error) {
	lines := bytes.SplitAfter(b, []byte("\n"))
	var plain, sig []byte
	headers, in := true, false
	for _, row := range lines {
		if headers && in && bytes.HasPrefix(row, []byte(" ")) {
			sig = append(sig, row[1:]...)
			continue
		}
		in = false
		if headers && (bytes.HasPrefix(row, []byte("gpgsig ")) || bytes.HasPrefix(row, []byte("gpgsig-sha256 "))) {
			if sig != nil {
				return nil, nil, errors.New("multiple commit signatures")
			}
			_, v, _ := bytes.Cut(row, []byte(" "))
			sig = append(sig, v...)
			in = true
			continue
		}
		if len(row) == 1 && row[0] == '\n' {
			headers = false
		}
		plain = append(plain, row...)
	}
	if sig == nil {
		return nil, nil, errors.New("unsigned commit")
	}
	return plain, sig, nil
}
func (r *repo) verifyBytes(data, sig []byte, raw bool) (string, error) {
	f, e := os.CreateTemp("", "revfloe-signature-*")
	if e != nil {
		return "", e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(sig)
	e = errors.Join(e, f.Close())
	if e != nil {
		return "", e
	}
	if bytes.HasPrefix(sig, []byte("-----BEGIN SSH SIGNATURE-----")) {
		allowed := homePath(r.setting("gpg \"ssh\"", "allowedsignersfile"))
		if allowed == "" {
			return "", errors.New("SSH verification requires gpg.ssh.allowedSignersFile")
		}
		if !filepath.IsAbs(allowed) {
			allowed = filepath.Join(r.root, allowed)
		}
		program := r.signTool(true)
		principals, _, e := signProcess(program, nil, "-Y", "find-principals", "-f", allowed, "-s", f.Name())
		if e != nil {
			return "", e
		}
		for _, user := range strings.Split(strings.TrimSpace(string(principals)), "\n") {
			if user == "" {
				continue
			}
			args := []string{"-Y", "verify", "-f", allowed, "-I", strings.TrimSpace(user), "-n", "git", "-s", f.Name()}
			if revoked := r.setting("gpg \"ssh\"", "revocationfile"); revoked != "" {
				args = append(args, "-r", homePath(revoked))
			}
			out, diag, err := signProcess(program, data, args...)
			if err == nil {
				return string(out) + diag, nil
			}
		}
		return "", errors.New("SSH signature not verified by an allowed signer")
	}
	if !bytes.HasPrefix(sig, []byte("-----BEGIN PGP SIGNATURE-----")) {
		return "", errors.New("unsupported signature")
	}
	status, diag, e := signProcess(r.signTool(false), data, "--batch", "--no-auto-key-retrieve", "--status-fd=1", "--verify", f.Name(), "-")
	if e != nil {
		return "", e
	}
	if !bytes.Contains(status, []byte("[GNUPG:] VALIDSIG ")) {
		return "", errors.New("missing OpenPGP verification result")
	}
	if raw {
		return string(status), nil
	}
	return diag, nil
}
func (r *repo) verifyObject(kind, id string, opt options, w io.Writer) error {
	o, e := r.read(id)
	if e != nil {
		return e
	}
	if o.kind != kind {
		return fmt.Errorf("expected a %s", kind)
	}
	var plain, sig []byte
	if kind == "commit" {
		plain, sig, e = commitSignature(o.data)
	} else {
		plain, sig, e = splitSigned(o.data)
	}
	if e != nil {
		return e
	}
	info, e := r.verifyBytes(plain, sig, opt.has("--raw"))
	if e != nil {
		return e
	}
	if opt.has("-v") || opt.has("--verbose") {
		w.Write(plain)
	}
	_, e = io.WriteString(w, info)
	return e
}
