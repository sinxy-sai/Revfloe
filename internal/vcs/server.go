package vcs

import (
	"bytes"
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
func (r *repo) serve(opt options, out io.Writer) error {
	port, writable := opt.get("--port", "9418"), opt.has("--allow-push")
	auth, err := serveAuth(opt)
	if err != nil {
		return err
	}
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
	s := http.Server{Handler: r.serviceHandler(writable, auth), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Minute, WriteTimeout: 30 * time.Minute, IdleTimeout: 30 * time.Second}
	scheme := "http"
	if opt.has("--tls-cert") {
		scheme = "https"
	}
	fmt.Fprintf(out, "Serving %s://%s/repo.git (local only, push=%t, auth=%t)\n", scheme, listener.Addr(), writable, auth != nil)
	if opt.has("--tls-cert") {
		return s.ServeTLS(listener, opt["--tls-cert"], opt["--tls-key"])
	}
	return s.Serve(listener)
}

func (r *repo) handler(writable bool) http.Handler { return r.serviceHandler(writable, nil) }
func (r *repo) serviceHandler(writable bool, auth *serviceAuth) http.Handler {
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
		if !auth.allowed(w, req, service == receiveService) {
			return
		}
		version := serverVersion(req.Header.Get("Git-Protocol"), service)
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
			data, err = local.advertisement(service, version)
			if version != 2 {
				data = append([]byte(packet("# service="+service+"\n")+"0000"), data...)
			}
		} else {
			if req.Header.Get("Content-Type") != "application/x-"+service+"-request" {
				http.Error(w, "expected Git request", 415)
				return
			}
			suffix = "result"
			src := http.MaxBytesReader(w, req.Body, maxPackBytes+65536)
			if req.Header.Get("Content-Encoding") == "gzip" {
				z, err := gzip.NewReader(src)
				if err != nil {
					http.Error(w, "invalid gzip request", 400)
					return
				}
				defer z.Close()
				src = http.MaxBytesReader(w, z, maxPackBytes+65536)
			}
			if service == "git-upload-pack" {
				body, e := readControl(src)
				if e != nil {
					http.Error(w, "bad request body", 400)
					return
				}
				w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
				response := &uploadResponse{dst: w}
				if version == 2 {
					err = local.serveV2(body, response)
				} else {
					err = local.uploadTo(body, response)
				}
				if err != nil {
					if response.started {
						panic(http.ErrAbortHandler)
					}
					http.Error(w, "invalid upload request", 400)
				}
				return
			}
			data, err = local.receiveFrom(src)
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

func (r *repo) advertisement(service string, wireVersion int) ([]byte, error) {
	if wireVersion == 2 {
		return []byte(packet("version 2\n") + packet("agent=Revfloe/"+version+"\n") + packet("ls-refs=unborn\n") + packet("fetch\n") + packet("object-format=sha1\n") + "0000"), nil
	}
	upload := service == "git-upload-pack"
	refs, head, err := r.publicRefs(upload)
	if err != nil {
		return nil, err
	}
	caps := "report-status ofs-delta"
	if upload {
		caps = "multi_ack_detailed ofs-delta side-band-64k no-progress"
		if head != "HEAD" {
			caps += " symref=HEAD:" + head
		}
	}
	var out strings.Builder
	if wireVersion == 1 {
		out.WriteString(packet("version 1\n"))
	}
	if len(refs) == 0 {
		refs["capabilities^{}"] = zeroID
	}
	for i, name := range keys(refs) {
		line := refs[name] + " " + name
		if i == 0 {
			line += "\x00" + caps
		}
		out.WriteString(packet(line + "\n"))
		if upload && strings.HasPrefix(name, "refs/tags/") {
			p, err := r.peeledTag(refs[name])
			if err != nil {
				return nil, err
			}
			if p != "" {
				out.WriteString(packet(p + " " + name + "^{}\n"))
			}
		}
	}
	out.WriteString("0000")
	return []byte(out.String()), nil
}

func (r *repo) uploadTo(body []byte, dst io.Writer) error {
	return r.uploadRequest(bytes.NewReader(body), dst, false)
}

// Receive one branch per request. Refuse deletes, force pushes, and updates
// whose old ID no longer matches the advertised value.
func (r *repo) receiveFrom(body io.Reader) ([]byte, error) {
	return r.receiveRequest(body, true)
}
func (r *repo) receiveRequest(body io.Reader, requireEOF bool) ([]byte, error) {
	line, err := nextPacket(body)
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
	flush, err := nextPacket(body)
	if err != nil || flush != nil {
		return nil, errPack
	}
	report := func(msg string) ([]byte, error) {
		return []byte(packet("unpack ok\n") + packet(msg+"\n") + "0000"), nil
	}
	status := "ok " + ref
	err = r.mutate("receive-pack", func() error {
		if _, err := r.consumePack(body, requireEOF); err != nil {
			return err
		}
		ok, err := r.fastForward(old, tip)
		if err != nil {
			return err
		}
		if !ok {
			status = "ng " + ref + " non-fast-forward"
			return nil
		}
		if _, err = r.reachable([]string{tip}, nil); err != nil {
			return err
		}
		return r.update(ref, old, tip, "push: "+ref)
	})
	if err != nil {
		return nil, err
	}
	return report(status)
}

type uploadResponse struct {
	dst     io.Writer
	started bool
}

func (w *uploadResponse) Write(b []byte) (int, error) {
	w.started = true
	return w.dst.Write(b)
}
