package vcs

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// serve is for local interoperability and development. Bind only to loopback,
// accept no cross-origin browser calls, and require explicit opt-in to writes.
func (r *repo) serve(port string, writable bool, out io.Writer) error {
	if !r.bare {
		return errors.New("serve requires a bare repository")
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return errors.New("invalid port")
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", n))
	if err != nil {
		return err
	}
	defer listener.Close()
	s := http.Server{Handler: r.handler(writable), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 30 * time.Second}
	fmt.Fprintf(out, "Serving http://%s/repo.git (local only, push=%t)\n", listener.Addr(), writable)
	return s.Serve(listener)
}

func (r *repo) handler(writable bool) http.Handler {
	var lock sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		host, _, _ := net.SplitHostPort(req.Host)
		if host != "127.0.0.1" || req.Header.Get("Origin") != "" {
			http.Error(w, "local clients only", http.StatusForbidden)
			return
		}
		adv := req.Method == "GET" && req.URL.Path == "/repo.git/info/refs"
		var service string
		if adv {
			service = req.URL.Query().Get("service")
		} else if req.Method == "POST" && strings.HasPrefix(req.URL.Path, "/repo.git/") {
			service = strings.TrimPrefix(req.URL.Path, "/repo.git/")
		}
		if service != "git-upload-pack" && service != "git-receive-pack" {
			http.NotFound(w, req)
			return
		}
		if service == "git-receive-pack" && (!writable || !r.bare) {
			http.Error(w, "read-only repository", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		lock.Lock()
		defer lock.Unlock()
		// Reopen between requests so externally repacked objects remain readable.
		local, err := openRepo(r.dir, false)
		if err != nil {
			http.Error(w, "cannot read repository", 500)
			return
		}
		var data []byte
		suffix := "advertisement"
		if adv {
			data, err = local.advertisement(service)
		} else {
			if req.Header.Get("Content-Type") != "application/x-"+service+"-request" {
				http.Error(w, "expected Git request", 415)
				return
			}
			suffix = "result"
			src := http.MaxBytesReader(w, req.Body, maxObject)
			if req.Header.Get("Content-Encoding") == "gzip" {
				z, err := gzip.NewReader(src)
				if err != nil {
					http.Error(w, "invalid gzip request", 400)
					return
				}
				defer z.Close()
				src = http.MaxBytesReader(w, z, maxObject)
			}
			body, e := io.ReadAll(src)
			if e != nil {
				http.Error(w, "bad request body", 400)
				return
			}
			if service == "git-upload-pack" {
				data, err = local.upload(body)
			} else {
				data, err = local.receive(body)
			}
		}
		if err != nil {
			http.Error(w, "invalid Git request or repository", 400)
			return
		}
		w.Header().Set("Content-Type", "application/x-"+service+"-"+suffix)
		w.Write(data)
	})
}

const zeroID = "0000000000000000000000000000000000000000"

func (r *repo) publicRefs(includeHEAD bool) (map[string]string, string, error) {
	refs, err := r.refs()
	if err != nil {
		return nil, "", err
	}
	for name := range refs {
		if !strings.HasPrefix(name, "refs/heads/") && !strings.HasPrefix(name, "refs/tags/") {
			delete(refs, name)
		}
	}
	head, tip, err := r.head()
	if err != nil {
		return nil, "", err
	}
	if includeHEAD && tip != "" {
		refs["HEAD"] = tip
	}
	return refs, head, nil
}

func (r *repo) advertisement(service string) ([]byte, error) {
	upload := service == "git-upload-pack"
	refs, head, err := r.publicRefs(upload)
	if err != nil {
		return nil, err
	}
	caps := "report-status ofs-delta"
	if upload {
		caps = "multi_ack_detailed ofs-delta"
		if head != "HEAD" {
			caps += " symref=HEAD:" + head
		}
	}
	var out strings.Builder
	out.WriteString(packet("# service="+service+"\n") + "0000")
	if len(refs) == 0 {
		refs["capabilities^{}"] = zeroID
	}
	for i, name := range keys(refs) {
		line := refs[name] + " " + name
		if i == 0 {
			line += "\x00" + caps
		}
		out.WriteString(packet(line + "\n"))
	}
	out.WriteString("0000")
	return []byte(out.String()), nil
}

// Every request is independent. Only advertised tips may be requested.
func (r *repo) upload(body []byte) ([]byte, error) {
	refs, _, err := r.publicRefs(true)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, id := range refs {
		allowed[id] = true
	}
	var wants []string
	have := map[string]bool{}
	var reply strings.Builder
	var common string
	done, detailed := false, false
	for len(body) > 0 {
		var row []byte
		row, body, err = readPacket(body)
		if err != nil {
			return nil, err
		}
		if row == nil {
			continue
		}
		fields := strings.Fields(string(row))
		if len(fields) == 1 && fields[0] == "done" {
			done = true
			break
		}
		if len(fields) < 2 || !validOID(fields[1]) {
			return nil, errPack
		}
		id := fields[1]
		switch fields[0] {
		case "want":
			if !allowed[id] {
				return nil, errPack
			}
			wants = append(wants, id)
			for _, cap := range fields[2:] {
				if cap == "multi_ack_detailed" {
					detailed = true
				}
			}
		case "have":
			if _, err := r.getCommit(id); err == nil && !have[id] {
				have[id] = true
				common = id
				if detailed {
					reply.WriteString(packet("ACK " + id + " common\n"))
				}
			}
		default:
			return nil, errPack
		}
	}
	if len(wants) == 0 {
		return nil, errPack
	}
	if common != "" && done {
		reply.WriteString(packet("ACK " + common + "\n"))
	} else {
		reply.WriteString(packet("NAK\n"))
	}
	if !done {
		return []byte(reply.String()), nil
	}
	ids, err := r.reachable(wants, have)
	if err != nil {
		return nil, err
	}
	pack, err := r.pack(ids)
	if err != nil {
		return nil, err
	}
	return append([]byte(reply.String()), pack...), nil
}

// Receive one branch per request. Refuse deletes, force pushes, and updates
// whose old ID no longer matches the advertised value.
func (r *repo) receive(body []byte) ([]byte, error) {
	line, body, err := readPacket(body)
	if err != nil {
		return nil, err
	}
	command, _, _ := strings.Cut(strings.TrimSuffix(string(line), "\n"), "\x00")
	fields := strings.Fields(command)
	if len(fields) != 3 || !validOID(fields[0]) || !validOID(fields[1]) {
		return nil, errPack
	}
	old, tip, ref := fields[0], fields[1], fields[2]
	if !strings.HasPrefix(ref, "refs/heads/") || validRef(ref) != nil || tip == zeroID {
		return nil, errPack
	}
	if old == zeroID {
		old = ""
	}
	flush, pack, err := readPacket(body)
	if err != nil || flush != nil {
		return nil, errPack
	}
	report := func(msg string) ([]byte, error) {
		return []byte(packet("unpack ok\n") + packet(msg+"\n") + "0000"), nil
	}
	if err := r.unpack(pack); err != nil {
		return nil, err
	}
	ancestors, err := r.ancestors(tip)
	if err != nil {
		return nil, err
	}
	if _, ok := ancestors[old]; old != "" && !ok {
		return report("ng " + ref + " non-fast-forward")
	}
	if _, err = r.reachable([]string{tip}, nil); err != nil {
		return nil, err
	}
	if err = r.update(ref, old, tip, "push: "+ref); err != nil {
		return report("ng " + ref + " ref changed")
	}
	return report("ok " + ref)
}
