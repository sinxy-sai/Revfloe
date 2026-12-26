package vcs

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The nonce must work across separate stateless advertisement and POST
// processes. Bind it to this repository, the server's seed and a short window.
func (r *repo) certNonce(stamp int64) string {
	seed := r.setting("receive", "certnonceseed")
	if seed == "" {
		return ""
	}
	h := hmac.New(sha256.New, []byte(seed))
	fmt.Fprintf(h, "%s\x00%d", r.commonDir(), stamp)
	return fmt.Sprintf("%d-%x", stamp, h.Sum(nil))
}
func (r *repo) validNonce(nonce string) bool {
	stamp, _, ok := strings.Cut(nonce, "-")
	n, e := strconv.ParseInt(stamp, 10, 64)
	now := time.Now().Unix()
	return ok && e == nil && n <= now+30 && n >= now-600 && hmac.Equal([]byte(r.certNonce(n)), []byte(nonce))
}
func (r *repo) pushOptions() ([]string, error) {
	o := r.runOpts
	if o.has("--push-option") {
		return strings.Split(o["--push-option"], "\n"), nil
	}
	var args []string
	for _, item := range r.configItems() {
		if item.key == "push.pushoption" {
			if item.value == "" {
				args = nil
				continue
			}
			if unsafeText(item.value) || len(item.value) > maxPacket-5 {
				return nil, errors.New("invalid configured push option")
			}
			args = append(args, item.value)
		}
	}
	return args, nil
}
func (r *repo) pushCert(updates []refUpdate, opts []string, nonce string, supported bool) ([]byte, error) {
	mode := r.runOpts.get("--signed", r.setting("push", "gpgsign"))
	if r.runOpts.has("--no-signed") || mode == "false" || mode == "no" || mode == "0" || mode == "" && !r.runOpts.has("--signed") {
		return nil, nil
	}
	if !supported {
		if mode == "if-asked" {
			return nil, nil
		}
		return nil, errors.New("remote did not advertise push-cert")
	}
	if unsafeText(nonce) || len(nonce) > 1024 {
		return nil, errProtocol
	}
	identity, e := r.signature("COMMITTER")
	if e != nil {
		return nil, e
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "certificate version 0.1\npusher %s\n", identity)
	if r.pushURL != "" && !unsafeText(r.pushURL) {
		fmt.Fprintln(&b, "pushee", r.pushURL)
	}
	if nonce != "" {
		fmt.Fprintln(&b, "nonce", nonce)
	}
	for _, v := range opts {
		fmt.Fprintln(&b, "push-option", v)
	}
	b.WriteByte('\n')
	b.Write(r.hookUpdates(updates, false).Bytes())
	sig, e := r.sign(b.Bytes())
	if e != nil {
		return nil, e
	}
	b.Write(sig)
	return b.Bytes(), nil
}
func (r *repo) acceptCertificate(cert []byte, updates []refUpdate, opts []string) error {
	r.pushEnv = nil
	if opts != nil {
		r.pushEnv = append(r.pushEnv, fmt.Sprintf("GIT_PUSH_OPTION_COUNT=%d", len(opts)))
		for i, v := range opts {
			r.pushEnv = append(r.pushEnv, fmt.Sprintf("GIT_PUSH_OPTION_%d=%s", i, v))
		}
	}
	if len(cert) == 0 {
		if r.boolean("receive", "requiresignedpush", false) {
			return errors.New("signed push required")
		}
		return nil
	}
	msg, sig, e := splitSigned(cert)
	if e != nil {
		return e
	}
	header, body, ok := bytes.Cut(msg, []byte("\n\n"))
	if !ok || !bytes.Equal(body, r.hookUpdates(updates, false).Bytes()) {
		return errProtocol
	}
	lines := strings.Split(string(header), "\n")
	if len(lines) < 3 || lines[0] != "certificate version 0.1" || !strings.HasPrefix(lines[1], "pusher ") {
		return errProtocol
	}
	var nonce string
	var options []string
	for _, line := range lines[2:] {
		k, v, _ := strings.Cut(line, " ")
		switch k {
		case "pushee":
		case "nonce":
			if nonce != "" {
				return errProtocol
			}
			nonce = v
		case "push-option":
			options = append(options, v)
		default:
			return errProtocol
		}
	}
	if !slices.Equal(options, opts) || !r.validNonce(nonce) {
		return errors.New("push certificate options or nonce mismatch")
	}
	status, e := r.verifyBytes(msg, sig, true)
	if e != nil {
		return e
	}
	id, e := r.put(object{"blob", cert})
	if e != nil {
		return e
	}
	r.pushEnv = append(r.pushEnv, "GIT_PUSH_CERT="+id, "GIT_PUSH_CERT_STATUS=G", "GIT_PUSH_CERT_NONCE="+nonce, "GIT_PUSH_CERT_NONCE_STATUS=OK")
	for _, line := range strings.Split(status, "\n") {
		if rec, ok := strings.CutPrefix(line, "[GNUPG:] GOODSIG "); ok {
			key, signer, _ := strings.Cut(rec, " ")
			r.pushEnv = append(r.pushEnv, "GIT_PUSH_CERT_SIGNER="+signer, "GIT_PUSH_CERT_KEY="+key)
		}
	}
	return nil
}

func (r *repo) parsePush(src io.Reader) ([]refUpdate, []string, []byte, error) {
	var cmds, opts []string
	var cert bytes.Buffer
	lim := &io.LimitedReader{R: src, N: maxControlBytes}
	signed, ended, options := false, false, false
	for {
		b, e := nextPacket(lim)
		if e != nil {
			return nil, nil, nil, e
		}
		if b == nil {
			break
		}
		line := strings.TrimSuffix(string(b), "\n")
		if strings.ContainsAny(line, "\r\n") {
			return nil, nil, nil, errProtocol
		}
		if signed {
			if ended || strings.ContainsRune(line, 0) {
				return nil, nil, nil, errProtocol
			}
			if line == "push-cert-end" {
				ended = true
				continue
			}
			if !bytes.HasSuffix(b, []byte("\n")) {
				return nil, nil, nil, errProtocol
			}
			cert.Write(b)
			continue
		}
		if id, ok := strings.CutPrefix(line, "shallow "); ok && len(cmds) == 0 {
			if !r.validID(id) || isZero(id) {
				return nil, nil, nil, errProtocol
			}
			continue
		}
		cmd, features, has := strings.Cut(line, "\x00")
		if has && len(cmds) > 0 {
			return nil, nil, nil, errProtocol
		}
		for _, cap := range strings.Fields(features) {
			if alg, ok := strings.CutPrefix(cap, "object-format="); ok && alg != r.hashName() {
				return nil, nil, nil, errProtocol
			}
			if cap == "push-options" {
				options = true
			}
		}
		if cmd == "push-cert" {
			if len(cmds) > 0 || !has || r.setting("receive", "certnonceseed") == "" {
				return nil, nil, nil, errProtocol
			}
			signed = true
			continue
		}
		cmds = append(cmds, cmd)
	}
	if signed {
		if !ended {
			return nil, nil, nil, errProtocol
		}
		plain, _, e := splitSigned(cert.Bytes())
		if e != nil {
			return nil, nil, nil, e
		}
		_, body, ok := strings.Cut(string(plain), "\n\n")
		if !ok {
			return nil, nil, nil, errProtocol
		}
		cmds = strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	}
	if len(cmds) == 0 {
		return nil, nil, nil, errProtocol
	}
	var updates []refUpdate
	seen := map[string]bool{}
	for _, cmd := range cmds {
		fields := strings.Split(cmd, " ")
		if len(fields) != 3 || !r.validID(fields[0]) || !r.validID(fields[1]) || !pushDestination(fields[2]) || seen[fields[2]] {
			return nil, nil, nil, errProtocol
		}
		u := refUpdate{old: fields[0], tip: fields[1], ref: fields[2]}
		if isZero(u.old) {
			u.old = ""
		}
		if isZero(u.tip) {
			u.tip = ""
		}
		if u.old == "" && u.tip == "" {
			return nil, nil, nil, errProtocol
		}
		seen[u.ref] = true
		updates = append(updates, u)
	}
	if options {
		if !r.boolean("receive", "advertisepushoptions", true) {
			return nil, nil, nil, errProtocol
		}
		opts = []string{}
		if e := readLines(lim, func(v string) error {
			if unsafeText(v) || len(opts) >= 1024 {
				return errProtocol
			}
			opts = append(opts, v)
			return nil
		}); e != nil {
			return nil, nil, nil, e
		}
	}
	return updates, opts, cert.Bytes(), nil
}
