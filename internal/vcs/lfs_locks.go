package vcs

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

const lockRoute = "/repo.git/info/lfs/locks"

type lockOwner struct {
	Name string `json:"name"`
}
type fileLock struct {
	ID     string    `json:"id"`
	Path   string    `json:"path"`
	Locked string    `json:"locked_at"`
	Owner  lockOwner `json:"owner"`
}
type lockResult struct {
	Lock   *fileLock  `json:"lock,omitempty"`
	Locks  []fileLock `json:"locks"`
	Ours   []fileLock `json:"ours,omitempty"`
	Theirs []fileLock `json:"theirs,omitempty"`
	Cursor string     `json:"next_cursor,omitempty"`
}
type lockRequest struct {
	Path   string `json:"path,omitempty"`
	Force  bool   `json:"force,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

var errLocked = errors.New("path already locked")

func (r *repo) changeLocks(op, path, id, owner string, force bool) (res lockResult, err error) {
	if path != "" && safeName(path) != nil {
		return res, errors.New("invalid lock path")
	}
	g, e := r.guard()
	if e != nil {
		return res, e
	}
	defer g.Close()
	file := r.file("lfs/locks.json")
	var locks []fileLock
	if b, e := os.ReadFile(file); e == nil {
		if e = json.Unmarshal(b, &locks); e != nil {
			return res, e
		}
	} else if !os.IsNotExist(e) {
		return res, e
	}
	res.Locks = []fileLock{}
	found := -1
	for i, l := range locks {
		if path != "" && l.Path != path || id != "" && l.ID != id {
			continue
		}
		found = i
		switch op {
		case "locks":
			res.Locks = append(res.Locks, l)
		case "verify":
			if l.Owner.Name == owner {
				res.Ours = append(res.Ours, l)
			} else {
				res.Theirs = append(res.Theirs, l)
			}
		case "lock":
			res.Lock = &l
			return res, errLocked
		case "unlock":
			if l.Owner.Name != owner && !force {
				return res, errors.New("lock owned by another user")
			}
			res.Lock = &l
		}
	}
	switch op {
	case "locks", "verify":
		return res, nil
	case "lock":
		if path == "" {
			return res, errors.New("missing path")
		}
		var buf [16]byte
		if _, e = rand.Read(buf[:]); e != nil {
			return res, e
		}
		l := fileLock{hex.EncodeToString(buf[:]), path, time.Now().UTC().Format(time.RFC3339), lockOwner{owner}}
		locks = append(locks, l)
		res.Lock = &l
	case "unlock":
		if found < 0 || id == "" && path == "" {
			return res, errors.New("no matching lock")
		}
		locks = slices.Delete(locks, found, found+1)
	default:
		return res, errors.New("unknown lock action")
	}
	b, e := json.Marshal(locks)
	if e != nil {
		return res, e
	}
	return res, atomicFile(file, b)
}
func (r *repo) serveLocks(w http.ResponseWriter, req *http.Request, writable bool, auth *serviceAuth) {
	suffix := strings.TrimPrefix(req.URL.Path, lockRoute)
	op, id := "", ""
	q := req.URL.Query()
	p := lockRequest{Path: q.Get("path")}
	switch {
	case req.Method == "GET" && suffix == "":
		op = "locks"
		id = q.Get("id")
	case req.Method == "POST" && suffix == "/verify":
		op = "verify"
	case req.Method == "POST" && suffix == "":
		op = "lock"
	case req.Method == "POST" && strings.HasSuffix(suffix, "/unlock"):
		id = strings.TrimSuffix(strings.TrimPrefix(suffix, "/"), "/unlock")
		if id != "" && !strings.Contains(id, "/") {
			op = "unlock"
		}
	}
	if op == "" {
		http.NotFound(w, req)
		return
	}
	mutate := op == "lock" || op == "unlock"
	if !auth.allowed(w, req, mutate) {
		return
	}
	if mutate && (!writable || !r.bare) {
		http.Error(w, "read-only", 403)
		return
	}
	if req.Method == "POST" {
		if e := json.NewDecoder(http.MaxBytesReader(w, req.Body, 1<<20)).Decode(&p); e != nil {
			http.Error(w, "invalid lock request", 400)
			return
		}
	}
	res, e := r.changeLocks(op, p.Path, id, "Revfloe", p.Force)
	w.Header().Set("Content-Type", lfsMedia)
	switch {
	case errors.Is(e, errLocked):
		w.WriteHeader(409)
	case e != nil:
		http.Error(w, "lock request rejected", 400)
		return
	case op == "lock":
		w.WriteHeader(201)
	}
	json.NewEncoder(w).Encode(res)
}
func (h *httpPeer) requestLocks(op, path, id string, force bool) (lockResult, error) {
	var all lockResult
	if op == "unlock" && id == "" {
		list, e := h.requestLocks("locks", path, "", false)
		if e != nil {
			return all, e
		}
		if len(list.Locks) != 1 || list.Locks[0].Path != path {
			return all, errors.New("lock not found")
		}
		id = list.Locks[0].ID
	}
	cursor := ""
	for page := 0; page < 1000; page++ {
		method := "POST"
		target := h.location + "/locks"
		request := lockRequest{Cursor: cursor}
		switch op {
		case "lock":
			request.Path = path
		case "locks":
			method = "GET"
			q := url.Values{}
			if path != "" {
				q.Set("path", path)
			}
			if id != "" {
				q.Set("id", id)
			}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			if len(q) > 0 {
				target += "?" + q.Encode()
			}
		case "verify":
			target += "/verify"
		case "unlock":
			if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
				return all, errProtocol
			}
			target += "/" + url.PathEscape(id) + "/unlock"
			request.Force = force
		}
		var body []byte
		if method == "POST" {
			body, _ = json.Marshal(request)
		}
		resp, e := h.lfsRequest(method, lfsAction{Href: target, Header: map[string]string{"Accept": lfsMedia}}, body, nil, true)
		if e != nil {
			return all, e
		}
		var result lockResult
		e = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&result)
		resp.Body.Close()
		if e != nil {
			return all, e
		}
		if op == "lock" || op == "unlock" {
			if result.Lock == nil {
				return all, errProtocol
			}
			return result, nil
		}
		all.Locks = append(all.Locks, result.Locks...)
		all.Ours = append(all.Ours, result.Ours...)
		all.Theirs = append(all.Theirs, result.Theirs...)
		if result.Cursor == "" {
			return all, nil
		}
		if result.Cursor == cursor {
			return all, errProtocol
		}
		cursor = result.Cursor
	}
	return all, errors.New("too many lock pages")
}
func (r *repo) lfsLocks(op string, a []string, o options, w io.Writer) error {
	remote := o.get("--remote", r.defaultRemote())
	path, id := o["--path"], o["--id"]
	if len(a) == 1 && path == "" {
		path = a[0]
	} else if len(a) > 0 {
		return errors.New("expected a single lock path")
	}
	if op == "lock" && (path == "" || id != "") || op == "unlock" && (path == "") == (id == "") {
		return errors.New("provide lock path or unlock ID")
	}
	if path != "" {
		p, e := r.relative(path)
		if e != nil {
			return e
		}
		if safeName(p) != nil {
			return errors.New("invalid lock path")
		}
		path = p
	}
	if op == "locks" && o.has("--verify") {
		op = "verify"
	}
	target := r.config(remoteSection(remote), "lfsurl")
	if target == "" {
		target = r.config("lfs", "url")
	}
	override := target != ""
	if !override {
		loc, e := r.remoteLocation(remote, op == "lock" || op == "unlock")
		if e != nil {
			return e
		}
		target = loc
	}
	ep, e := remoteEndpoint(target)
	if e != nil {
		return e
	}
	var res lockResult
	force := o.has("-f") || o.has("--force")
	switch ep.scheme {
	case "":
		peer, e1 := openRepo(ep.location, false)
		if e1 != nil {
			return e1
		}
		owner := r.setting("user", "name")
		if owner == "" {
			owner = os.Getenv("GIT_AUTHOR_NAME")
		}
		if owner == "" {
			owner = "local"
		}
		res, e = peer.changeLocks(op, path, id, owner, force)
	case "ssh":
		if r.setting("lfs", "sshtransfer") == "never" {
			return errors.New("LFS SSH transport disabled")
		}
		e = withLFSSSH(ep, op != "locks", func(s *lfsWire) error {
			var err error
			res, err = s.sshLocks(op, path, id, force)
			return err
		})
	case "http", "https":
		h, e1 := newHTTPPeer(ep)
		if e1 != nil {
			return e1
		}
		if !override {
			h.location += "/info/lfs"
		}
		res, e = h.requestLocks(op, path, id, force)
	default:
		return errors.New("configure an HTTPS lfs.url for file locking")
	}
	if e != nil {
		return e
	}
	if o.has("--json") {
		return json.NewEncoder(w).Encode(res)
	}
	list := res.Locks
	if res.Lock != nil {
		list = []fileLock{*res.Lock}
	}
	for _, l := range append(append(list, res.Ours...), res.Theirs...) {
		fmt.Fprintf(w, "%s\t%s\tID:%s\n", l.Path, l.Owner.Name, l.ID)
	}
	return nil
}
