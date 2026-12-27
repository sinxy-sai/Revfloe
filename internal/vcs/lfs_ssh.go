package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// The SSH adapter uses Git packet lengths, but binary payloads (including
// bytes beginning with "ERR ") are not Git error packets.
type lfsWire struct {
	in      io.Reader
	out     io.Writer
	locking bool
}
type packetPayload struct {
	src  io.Reader
	left int
	done bool
}

func (p *packetPayload) Read(b []byte) (int, error) {
	if p.done {
		return 0, io.EOF
	}
	if p.left == 0 {
		var h [4]byte
		if _, e := io.ReadFull(p.src, h[:]); e != nil {
			return 0, io.ErrUnexpectedEOF
		}
		n, e := packetSize(h[:])
		if e != nil {
			return 0, e
		}
		if n == 0 {
			p.done = true
			return 0, io.EOF
		}
		if n <= 4 {
			return 0, errProtocol
		}
		p.left = n - 4
	}
	n, e := io.ReadFull(p.src, b[:min(len(b), p.left)])
	p.left -= n
	if e == io.EOF {
		e = io.ErrUnexpectedEOF
	}
	return n, e
}
func (s *lfsWire) send(head string, args []string, body io.Reader) error {
	var raw strings.Builder
	for _, line := range append([]string{head}, args...) {
		if line == "" || len(line) > maxPacket-5 || strings.ContainsAny(line, "\x00\n\r") {
			return errProtocol
		}
		raw.WriteString(packet(line + "\n"))
	}
	if body != nil {
		raw.WriteString("0001")
	}
	if _, e := io.WriteString(s.out, raw.String()); e != nil {
		return e
	}
	if body != nil {
		buf := make([]byte, 32<<10)
		for {
			n, e := body.Read(buf)
			if n > 0 {
				if _, err := io.WriteString(s.out, packet(string(buf[:n]))); err != nil {
					return err
				}
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				return e
			}
		}
	}
	_, e := io.WriteString(s.out, "0000")
	return e
}
func (s *lfsWire) receive() (string, map[string]string, io.Reader, error) {
	lim := &io.LimitedReader{R: s.in, N: maxControlBytes}
	args := map[string]string{}
	head := ""
	for {
		k, p, e := frame(lim)
		if e != nil {
			return "", nil, nil, e
		}
		if k == delimiterPacket && head != "" {
			return head, args, &packetPayload{src: s.in}, nil
		}
		if k == flushPacket && head != "" {
			return head, args, nil, nil
		}
		if k != dataPacket || len(p) == 0 {
			return "", nil, nil, errProtocol
		}
		line := strings.TrimSuffix(string(p), "\n")
		if strings.ContainsAny(line, "\x00\r\n") {
			return "", nil, nil, errProtocol
		}
		if head == "" {
			head = line
			continue
		}
		key, v, ok := strings.Cut(line, "=")
		if !ok {
			return "", nil, nil, errProtocol
		}
		args[key] = v
	}
}
func (s *lfsWire) request(cmd string, args []string, body io.Reader) (map[string]string, io.Reader, error) {
	if e := s.send(cmd, args, body); e != nil {
		return nil, nil, e
	}
	status, meta, data, e := s.receive()
	if e != nil {
		return nil, nil, e
	}
	switch status {
	case "status 200", "status 201":
		return meta, data, nil
	}
	return nil, nil, fmt.Errorf("LFS SSH: %s", status)
}
func readLFSControl(data io.Reader) (string, error) {
	if data == nil {
		return "", nil
	}
	b, e := io.ReadAll(io.LimitReader(data, maxControlBytes+1))
	if len(b) > maxControlBytes {
		return "", errProtocol
	}
	return string(b), e
}
func (s *lfsWire) control(cmd string, args []string, body io.Reader) (map[string]string, string, error) {
	meta, data, e := s.request(cmd, args, body)
	if e != nil {
		return nil, "", e
	}
	text, e := readLFSControl(data)
	return meta, text, e
}
func (s *lfsWire) start() error {
	supported := false
	e := readLines(s.in, func(v string) error {
		if v == "locking" {
			s.locking = true
		}
		if v == "version=1" {
			supported = true
		}
		return nil
	})
	if e != nil {
		return e
	}
	if !supported {
		return errors.New("missing LFS SSH v1 capability")
	}
	_, _, e = s.control("version 1", nil, nil)
	return e
}
func withLFSSSH(ep endpoint, upload bool, fn func(*lfsWire) error) error {
	args := sshArgs(ep, "git-lfs-transfer", 0)
	if upload {
		args[len(args)-1] += " upload"
	} else {
		args[len(args)-1] += " download"
	}
	d, e := openSSHArgs(args, 0)
	if e != nil {
		return e
	}
	ok := false
	defer func() {
		if !ok {
			d.end(true)
		}
	}()
	s := &lfsWire{in: d.src, out: d.dst}
	if e = s.start(); e != nil {
		return e
	}
	if e = fn(s); e != nil {
		return e
	}
	if _, _, e = s.control("quit", nil, nil); e != nil {
		return e
	}
	d.closeWrite()
	ok = true
	return d.end(false)
}
func (r *repo) sshObject(s *lfsWire, p lfsPointer, push bool) error {
	size := strconv.FormatInt(p.Size, 10)
	_, rows, e := s.control("batch", []string{"hash-algo=sha256"}, strings.NewReader(p.OID+" "+size+"\n"))
	if e != nil {
		return e
	}
	actions := map[string][]string{}
	for _, row := range strings.Split(strings.TrimSuffix(rows, "\n"), "\n") {
		f := strings.Fields(row)
		if len(f) < 3 || f[0] != p.OID || f[1] != size {
			return errProtocol
		}
		var items []string
		for _, v := range f[3:] {
			if strings.HasPrefix(v, "id=") || strings.HasPrefix(v, "token=") {
				items = append(items, v)
			}
		}
		actions[f[2]] = items
	}
	if push {
		if _, ok := actions["noop"]; ok {
			return nil
		}
		args, ok := actions["upload"]
		if !ok {
			return errors.New("LFS upload denied")
		}
		f, e := r.lfsOpen(p)
		if e != nil {
			return e
		}
		defer f.Close()
		if _, _, e = s.control("put-object "+p.OID, append(args, "size="+size), f); e != nil {
			return e
		}
		if args, ok = actions["verify"]; ok {
			_, _, e = s.control("verify-object "+p.OID, append(args, "size="+size), nil)
		}
		return e
	}
	args, ok := actions["download"]
	if !ok {
		return errors.New("missing remote LFS object")
	}
	meta, data, e := s.request("get-object "+p.OID, args, nil)
	if e != nil {
		return e
	}
	if data == nil || meta["size"] != size {
		return errProtocol
	}
	_, e = r.lfsIngest(data, &p, true)
	return e
}
func (r *repo) serveLFSSSH(s *lfsWire, upload bool) error {
	if e := s.send("version=1", []string{"locking"}, nil); e != nil {
		return e
	}
	v, _, payload, e := s.receive()
	if e != nil {
		return e
	}
	if v != "version 1" || payload != nil {
		return errProtocol
	}
	if e = s.send("status 200", nil, nil); e != nil {
		return e
	}
	for {
		head, args, body, e := s.receive()
		if e != nil {
			return e
		}
		cmd, id, _ := strings.Cut(head, " ")
		switch cmd {
		case "quit":
			return s.send("status 200", nil, nil)
		case "lock", "list-lock", "unlock":
			if body != nil {
				return errProtocol
			}
			if e = r.serveSSHLock(s, upload, cmd, id, args); e != nil {
				return e
			}
		case "batch":
			raw, e := readLFSControl(body)
			if e != nil {
				return e
			}
			var out strings.Builder
			for _, row := range strings.Split(strings.TrimSuffix(raw, "\n"), "\n") {
				f := strings.Fields(row)
				if len(f) < 2 || !digestName(f[0]) {
					return errProtocol
				}
				n, e := strconv.ParseInt(f[1], 10, 64)
				if e != nil || n < 0 || n >= 1<<63-1 {
					return errProtocol
				}
				p := lfsPointer{f[0], n}
				action := "download"
				if upload {
					action = "upload"
					if exists(r.lfsPath(p)) {
						file, e := r.lfsOpen(p)
						if e != nil {
							return e
						}
						file.Close()
						action = "noop"
					}
				} else if !exists(r.lfsPath(p)) {
					action = "noop"
				}
				fmt.Fprintf(&out, "%s %d %s\n", p.OID, n, action)
			}
			if e = s.send("status 200", nil, strings.NewReader(out.String())); e != nil {
				return e
			}
		case "get-object":
			if upload || body != nil || !digestName(id) {
				return errProtocol
			}
			p := lfsPointer{OID: id}
			stat, e := os.Lstat(r.lfsPath(p))
			if e != nil {
				return e
			}
			p.Size = stat.Size()
			f, e := r.lfsOpen(p)
			if e != nil {
				return e
			}
			st, e := f.Stat()
			if e == nil {
				e = s.send("status 200", []string{fmt.Sprintf("size=%d", st.Size())}, f)
			}
			f.Close()
			if e != nil {
				return e
			}
		case "put-object", "verify-object":
			if !upload || !digestName(id) {
				return errProtocol
			}
			size, e := strconv.ParseInt(args["size"], 10, 64)
			if e != nil || size < 0 || size >= 1<<63-1 {
				return errProtocol
			}
			p := lfsPointer{id, size}
			if cmd == "put-object" {
				if body == nil {
					return errProtocol
				}
				if _, e = r.lfsIngest(body, &p, true); e != nil {
					return e
				}
			} else {
				f, e := r.lfsOpen(p)
				if e != nil {
					return e
				}
				f.Close()
			}
			if e = s.send("status 200", nil, nil); e != nil {
				return e
			}
		default:
			return errProtocol
		}
	}
}
