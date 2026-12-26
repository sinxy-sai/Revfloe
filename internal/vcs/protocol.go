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
		if val != "sha1" {
			return errors.New("only SHA-1 repositories supported")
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

func (s *wireSession) addRef(name, id string) error {
	if !validOID(id) {
		return errProtocol
	}
	if name == "capabilities^{}" && id == zeroID || name == ".have" {
		return nil
	}
	m := s.refs
	if strings.HasSuffix(name, "^{}") {
		name = strings.TrimSuffix(name, "^{}")
		m = s.peeled
	}
	if id == zeroID || validRef(name) != nil || m[name] != "" {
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
		body.WriteString(packet("object-format=sha1\n"))
	}
	body.WriteString("0001")
	for _, v := range args {
		body.WriteString(packet(v + "\n"))
	}
	body.WriteString("0000")
	return sendString(body.String())
}

func (s *wireSession) fetch(r *repo, wants []string) error {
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
	firstHave := len(lines)
	for _, id := range keys(have) {
		lines = append(lines, "have "+id)
	}
	lines = append(lines, "done")
	if s.version == 2 {
		if !s.supports("fetch") {
			return errors.New("server lacks protocol v2 fetch")
		}
		args := append([]string{"thin-pack", "ofs-delta", "no-progress"}, lines...)
		return s.exchange(s.command("fetch", args), func(src io.Reader) error {
			// With 'done' and no shallow/filter options the only section is packfile.
			header, err := nextPacket(src)
			if err != nil {
				return err
			}
			if strings.TrimSuffix(string(header), "\n") != "packfile" {
				return errProtocol
			}
			_, err = r.readPack(&bandReader{src: src})
			return err
		}, true)
	}
	for _, cap := range []string{"ofs-delta", "thin-pack", "no-progress", "side-band-64k"} {
		if s.supports(cap) {
			lines[0] += " " + cap
		}
	}
	var body strings.Builder
	for i, line := range lines {
		if i == firstHave {
			body.WriteString("0000")
		}
		body.WriteString(packet(line + "\n"))
	}
	return s.exchange(sendString(body.String()), func(src io.Reader) error {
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

func (s *wireSession) push(r *repo, ref, old, tip string, ids []string) error {
	if old == "" {
		old = zeroID
	}
	if !s.supports("report-status") {
		return errors.New("server does not support push status reports")
	}
	caps := "report-status"
	opt := standardPack()
	opt.ofs = s.supports("ofs-delta")
	if opt.ofs {
		caps += " ofs-delta"
	}
	if s.supports("side-band-64k") {
		caps += " side-band-64k"
	}
	cmd := old + " " + tip + " " + ref + "\x00" + caps + "\n"
	if len(cmd) > maxPacket-4 {
		return errProtocol
	}
	return s.exchange(func(dst io.Writer) error {
		if _, err := io.WriteString(dst, packet(cmd)+"0000"); err != nil {
			return err
		}
		_, err := r.writePack(dst, ids, opt, nil)
		return err
	}, func(src io.Reader) error {
		if s.supports("side-band-64k") {
			src = &bandReader{src: src}
		}
		return pushReport(src, ref)
	}, true)
}

func pushReport(src io.Reader, ref string) error {
	// Both the unpacker and the requested ref must explicitly succeed.
	data, err := readControl(src)
	if err != nil {
		return err
	}
	b := bytes.NewReader(data)
	count := 0
	err = readLines(b, func(line string) error {
		count++
		switch {
		case count == 1 && line == "unpack ok", count == 2 && line == "ok "+ref:
			return nil
		case strings.HasPrefix(line, "ng "+ref+" "):
			return fmt.Errorf("push rejected for %s", ref)
		case strings.HasPrefix(line, "unpack "):
			return errors.New("remote failed to unpack objects")
		default:
			return errProtocol
		}
	})
	if err != nil {
		return err
	}
	if count != 2 || b.Len() != 0 {
		return errors.New("incomplete push status")
	}
	return nil
}
