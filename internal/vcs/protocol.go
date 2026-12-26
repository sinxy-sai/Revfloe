package vcs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

type wireSession struct {
	service      string
	version      int
	stream       *duplex
	http         *httpPeer
	caps         map[string]string
	refs, peeled map[string]string
	head         string
	shallow      boundary
}

func (r *repo) connect(e endpoint, service string) (*wireSession, error) {
	s := &wireSession{service: service, caps: map[string]string{}, refs: map[string]string{}, peeled: map[string]string{}}
	switch r.setting("protocol", "version") {
	case "", "2":
		s.version = 2
	case "1":
		s.version = 1
	case "0":
	default:
		return nil, errors.New("protocol.version must be 0, 1 or 2")
	}
	// Protocol v2 currently defines upload-pack commands only.
	if service == receiveService && s.version == 2 {
		s.version = 0
	}
	var err error
	switch e.scheme {
	case "ssh":
		s.stream, err = openSSH(e, service, s.version)
	case "git":
		if service != uploadService {
			return nil, errors.New("git:// is read-only; use SSH or HTTPS to push")
		}
		s.stream, err = openGit(e, s.version)
	case "http", "https":
		s.http, err = newHTTPPeer(e)
	default:
		return nil, errRemote
	}
	if err != nil {
		return nil, err
	}
	if err = s.exchange(nil, s.advertisement, false); err == nil && s.version == 2 {
		if !s.supports("ls-refs") {
			err = errors.New("server lacks protocol v2 ls-refs")
		} else {
			args := []string{"symrefs", "peel"}
			if s.feature("ls-refs", "unborn") {
				args = append(args, "unborn")
			}
			err = s.exchange(s.command("ls-refs", args), s.lsRefs, false)
		}
	}
	if err != nil {
		s.abort()
		if e.scheme == "ssh" && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			return nil, errors.New("SSH closed before Git negotiation completed; check host key, authentication and repository access")
		}
		return nil, err
	}
	if s.head == "" && s.refs["HEAD"] != "" {
		for _, ref := range keys(s.refs) {
			if strings.HasPrefix(ref, "refs/heads/") && s.refs[ref] == s.refs["HEAD"] {
				s.head = ref
				break
			}
		}
	}
	return s, nil
}

func (s *wireSession) supports(k string) bool { _, ok := s.caps[k]; return ok }
func (s *wireSession) feature(k, feature string) bool {
	for _, v := range strings.Fields(s.caps[k]) {
		if v == feature {
			return true
		}
	}
	return false
}

func (s *wireSession) setHead(name string) error {
	if validRef(name) != nil || !strings.HasPrefix(name, "refs/heads/") || s.head != "" && s.head != name {
		return errProtocol
	}
	s.head = name
	return nil
}

func (s *wireSession) capability(c string) error {
	name, val, _ := strings.Cut(c, "=")
	switch name {
	case "object-format":
		if val != "sha1" && val != "sha256" || s.supports(name) && s.caps[name] != val {
			return errors.New("unsupported or conflicting object format")
		}
	case "symref":
		if v, ok := strings.CutPrefix(val, "HEAD:"); ok {
			return s.setHead(v)
		}
	}
	if name == "" || unsafeText(c) {
		return errProtocol
	}
	s.caps[name] = val
	return nil
}

func (s *wireSession) algorithm() string {
	if s.caps["object-format"] == "sha256" {
		return "sha256"
	}
	return "sha1"
}
func (s *wireSession) validID(id string) bool {
	return validOID(id) && (len(id) == 64) == (s.algorithm() == "sha256")
}
func (s *wireSession) addRef(name, id string) error {
	if !s.validID(id) {
		return errProtocol
	}
	if name == "capabilities^{}" && isZero(id) || name == ".have" {
		return nil
	}
	m := s.refs
	if strings.HasSuffix(name, "^{}") {
		name = strings.TrimSuffix(name, "^{}")
		m = s.peeled
	}
	if isZero(id) || validRef(name) != nil || m[name] != "" {
		return errProtocol
	}
	m[name] = id
	return nil
}

func (s *wireSession) advertisement(src io.Reader) error {
	// Some HTTP servers prefix even a v2 response with the legacy header.
	// A server that ignored the version hint can answer directly in v0.
	if s.http != nil {
		b := bufio.NewReader(src)
		if prefix, _ := b.Peek(5); len(prefix) == 5 && prefix[4] == '#' {
			row, err := nextPacket(b)
			if err != nil || strings.TrimSuffix(string(row), "\n") != "# service="+s.service {
				return errProtocol
			}
			if row, err = nextPacket(b); err != nil || row != nil {
				return errProtocol
			}
		}
		src = b
	}
	first := true
	s.version = 0
	err := readLines(src, func(line string) error {
		if first {
			first = false
			switch line {
			case "version 1":
				s.version = 1
				return nil
			case "version 2":
				if s.service != uploadService {
					return errProtocol
				}
				s.version = 2
				return nil
			}
		}
		if s.version == 2 {
			return s.capability(line)
		}
		if id, ok := strings.CutPrefix(line, "shallow "); ok {
			if !s.validID(id) || isZero(id) {
				return errProtocol
			}
			if s.shallow == nil {
				s.shallow = boundary{}
			}
			s.shallow[id] = true
			return nil
		}
		record, caps, _ := strings.Cut(line, "\x00")
		for _, c := range strings.Fields(caps) {
			if err := s.capability(c); err != nil {
				return err
			}
		}
		id, ref, ok := strings.Cut(record, " ")
		if !ok {
			return errProtocol
		}
		return s.addRef(ref, id)
	})
	if err == nil && s.version == 2 && !s.supports("ls-refs") {
		return errProtocol
	}
	if err == nil && s.http != nil {
		return responseTail(src, s.version == 2)
	}
	return err
}

func (s *wireSession) lsRefs(src io.Reader) error {
	return readLines(src, func(line string) error {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return errProtocol
		}
		id, name := fields[0], fields[1]
		if id == "unborn" {
			if name != "HEAD" || !s.feature("ls-refs", "unborn") {
				return errProtocol
			}
		} else if err := s.addRef(name, id); err != nil {
			return err
		}
		for _, attr := range fields[2:] {
			k, val, _ := strings.Cut(attr, ":")
			switch k {
			case "symref-target":
				if name == "HEAD" {
					if err := s.setHead(val); err != nil {
						return err
					}
				}
			case "peeled":
				if err := s.addRef(name+"^{}", val); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func sendString(body string) func(io.Writer) error {
	return func(w io.Writer) error {
		if len(body) > maxControlBytes {
			return errors.New("Git request exceeds control message limit")
		}
		_, err := io.WriteString(w, body)
		return err
	}
}

func (s *wireSession) command(name string, args []string) func(io.Writer) error {
	var body strings.Builder
	body.WriteString(packet("command=" + name + "\n"))
	if s.supports("agent") {
		body.WriteString(packet("agent=Revfloe/" + version + "\n"))
	}
	if s.supports("object-format") {
		body.WriteString(packet("object-format=" + s.algorithm() + "\n"))
	}
	body.WriteString("0001")
	for _, v := range args {
		body.WriteString(packet(v + "\n"))
	}
	body.WriteString("0000")
	return sendString(body.String())
}

func (s *wireSession) fetch(r *repo, wants []string, d depthRequest, b boundary, followTags bool) error {
	if len(r.shallow) > 0 || d.requested() {
		if s.version == 2 && !s.feature("fetch", "shallow") || s.version != 2 && !s.supports("shallow") {
			return errors.New("remote does not support shallow fetch")
		}
		if s.version != 2 && d.relative && !s.supports("deepen-relative") {
			return errors.New("remote does not support relative deepening")
		}
	}
	want, have := map[string]bool{}, map[string]bool{}
	for _, id := range wants {
		want[id] = true
	}
	refs, err := r.refs()
	if err != nil {
		return err
	}
	for name, id := range refs {
		if strings.HasPrefix(name, "refs/heads/") || strings.HasPrefix(name, "refs/remotes/") {
			have[id] = true
		}
	}
	var lines []string
	for _, id := range keys(want) {
		lines = append(lines, "want "+id)
	}
	for _, id := range keys(r.shallow) {
		lines = append(lines, "shallow "+id)
	}
	if d.depth > 0 {
		lines = append(lines, fmt.Sprintf("deepen %d", d.depth))
		if d.relative && s.version == 2 {
			lines = append(lines, "deepen-relative")
		}
	}
	if d.since > 0 {
		if s.version != 2 && !s.supports("deepen-since") {
			return errors.New("server lacks deepen-since")
		}
		lines = append(lines, fmt.Sprintf("deepen-since %d", d.since))
	}
	for _, ref := range d.exclude {
		if s.version != 2 && !s.supports("deepen-not") {
			return errors.New("server lacks deepen-not")
		}
		lines = append(lines, "deepen-not "+ref)
	}
	if d.filter != "" {
		if s.version == 2 && !s.feature("fetch", "filter") || s.version != 2 && !s.supports("filter") {
			return errors.New("remote does not support partial clone filters")
		}
		if s.version != 2 {
			lines[0] += " filter"
		}
		lines = append(lines, "filter "+d.filter)
	}
	if d.fresh {
		clear(have)
	}
	firstHave := len(lines)
	for _, id := range keys(have) {
		lines = append(lines, "have "+id)
	}
	lines = append(lines, "done")
	if s.version == 2 {
		if !s.supports("fetch") {
			return errors.New("server lacks protocol v2 fetch")
		}
		args := []string{"thin-pack", "ofs-delta", "no-progress"}
		if followTags {
			args = append(args, "include-tag")
		}
		args = append(args, lines...)
		return s.exchange(s.command("fetch", args), func(src io.Reader) error {
			header, err := nextPacket(src)
			if err != nil {
				return err
			}
			if strings.TrimSuffix(string(header), "\n") == "shallow-info" {
				if err = b.readChanges(src, r.shallow, delimiterPacket); err != nil {
					return err
				}
				if header, err = nextPacket(src); err != nil {
					return err
				}
			}
			if strings.TrimSuffix(string(header), "\n") != "packfile" {
				return errProtocol
			}
			_, err = r.readPack(&bandReader{src: src})
			return err
		}, true)
	}
	for _, cap := range []string{"ofs-delta", "thin-pack", "no-progress", "side-band-64k", "include-tag"} {
		if s.supports(cap) && (cap != "include-tag" || followTags) {
			lines[0] += " " + cap
		}
	}
	if s.supports("object-format") {
		lines[0] += " object-format=" + r.hashName()
	}
	if d.relative {
		lines[0] += " deepen-relative"
	}
	var request, negotiation strings.Builder
	for _, line := range lines[:firstHave] {
		request.WriteString(packet(line + "\n"))
	}
	request.WriteString("0000")
	for _, line := range lines[firstHave:] {
		negotiation.WriteString(packet(line + "\n"))
	}
	// A stateful server answers the depth request before reading haves.
	// HTTP carries both phases of this one-round negotiation in one RPC.
	prefix := request.String()
	if d.requested() && s.stream != nil {
		if err = s.exchange(sendString(prefix), func(src io.Reader) error { return b.readChanges(src, r.shallow, flushPacket) }, false); err != nil {
			return err
		}
		prefix = ""
	}
	return s.exchange(sendString(prefix+negotiation.String()), func(src io.Reader) error {
		if d.requested() && s.http != nil {
			if err := b.readChanges(src, r.shallow, flushPacket); err != nil {
				return err
			}
		}
		ack, err := nextPacket(src)
		if err != nil {
			return err
		}
		a := strings.TrimSuffix(string(ack), "\n")
		if a != "NAK" && !(strings.HasPrefix(a, "ACK ") && have[a[4:]]) {
			return errors.New("invalid upload-pack acknowledgement")
		}
		if s.supports("side-band-64k") {
			src = &bandReader{src: src}
		}
		_, err = r.readPack(src)
		return err
	}, true)
}

func (s *wireSession) push(r *repo, updates []refUpdate, ids []string, atomic bool) error {
	if !s.supports("report-status") {
		return errors.New("server does not support push status reports")
	}
	caps := "report-status"
	if s.supports("object-format") {
		caps += " object-format=" + r.hashName()
	}
	if atomic || len(updates) > 1 {
		if !s.supports("atomic") {
			return errors.New("server lacks atomic push support")
		}
		caps += " atomic"
	}
	opt := standardPack()
	opt.ofs = s.supports("ofs-delta")
	if opt.ofs {
		caps += " ofs-delta"
	}
	if s.supports("side-band-64k") {
		caps += " side-band-64k"
	}
	var req strings.Builder
	for _, id := range keys(r.shallow) {
		req.WriteString(packet("shallow " + id + "\n"))
	}
	var refs []string
	pack := false
	for i, u := range updates {
		if u.tip == "" && !s.supports("delete-refs") {
			return errors.New("server does not support ref deletion")
		}
		cmd := r.logOID(u.old) + " " + r.logOID(u.tip) + " " + u.ref
		if i == 0 {
			cmd += "\x00" + caps
		}
		if len(cmd) > maxPacket-5 || req.Len()+len(cmd)+9 > maxControlBytes {
			return errProtocol
		}
		req.WriteString(packet(cmd + "\n"))
		refs = append(refs, u.ref)
		pack = pack || u.tip != ""
	}
	req.WriteString("0000")
	return s.exchange(func(dst io.Writer) error {
		if _, err := io.WriteString(dst, req.String()); err != nil {
			return err
		}
		if !pack {
			return nil
		}
		_, err := r.writePack(dst, ids, opt, nil)
		return err
	}, func(src io.Reader) error {
		if s.supports("side-band-64k") {
			src = &bandReader{src: src}
		}
		return pushReport(src, refs...)
	}, true)
}

func pushReport(src io.Reader, refs ...string) error {
	data, err := readControl(src)
	if err != nil {
		return err
	}
	pending := map[string]bool{}
	for _, ref := range refs {
		pending[ref] = true
	}
	b := bytes.NewReader(data)
	unpacked := false
	err = readLines(b, func(line string) error {
		if !unpacked {
			if line != "unpack ok" {
				return errors.New("remote failed to unpack objects")
			}
			unpacked = true
			return nil
		}
		status, rest, ok := strings.Cut(line, " ")
		if !ok {
			return errProtocol
		}
		if status == "ng" {
			name, _, _ := strings.Cut(rest, " ")
			if !pending[name] {
				return errProtocol
			}
			return fmt.Errorf("push rejected for %s", name)
		}
		if status != "ok" || !pending[rest] {
			return errProtocol
		}
		delete(pending, rest)
		return nil
	})
	if err != nil {
		return err
	}
	if !unpacked || len(pending) != 0 || b.Len() != 0 {
		return errors.New("incomplete push status")
	}
	return nil
}
