package vcs

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
)

const lfsRoute = "/repo.git/info/lfs/objects/"

func (r *repo) serveLFS(w http.ResponseWriter, req *http.Request, writable bool, auth *serviceAuth) {
	if !auth.allowed(w, req, false) {
		return
	}
	writeAllowed := func() bool {
		if !writable || !r.bare {
			http.Error(w, "read-only repository", http.StatusForbidden)
			return false
		}
		return auth.allowed(w, req, true)
	}
	w.Header().Set("Cache-Control", "no-store")
	key := strings.TrimPrefix(req.URL.Path, lfsRoute)
	if key == "batch" && req.Method == "POST" {
		var b struct {
			Operation string
			Transfers []string
			Objects   []lfsPointer
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 2<<20)).Decode(&b); err != nil || len(b.Objects) == 0 || len(b.Objects) > 1000 || (b.Operation != "upload" && b.Operation != "download") {
			http.Error(w, "invalid batch", 400)
			return
		}
		upload := b.Operation == "upload"
		if upload && !writeAllowed() {
			return
		}
		basic := len(b.Transfers) == 0
		for _, v := range b.Transfers {
			basic = basic || v == "basic"
		}
		if !basic {
			http.Error(w, "basic transfers required", 406)
			return
		}
		scheme := "http"
		if req.TLS != nil {
			scheme = "https"
		}
		objects := make([]map[string]any, 0, len(b.Objects))
		for _, p := range b.Objects {
			if !digestName(p.OID) || p.Size < 0 || p.Size > maxPackBytes {
				http.Error(w, "invalid object", 400)
				return
			}
			item := map[string]any{"oid": p.OID, "size": p.Size, "authenticated": false}
			st, err := os.Lstat(r.lfsPath(p))
			present := err == nil && st.Mode().IsRegular() && st.Size() == p.Size
			switch {
			case !upload && !present:
				item["error"] = map[string]any{"code": 404, "message": "object not found"}
			case upload && present:
			default:
				href := fmt.Sprintf("%s://%s%s%s/%d", scheme, req.Host, lfsRoute, p.OID, p.Size)
				item["actions"] = map[string]any{b.Operation: map[string]string{"href": href}}
			}
			objects = append(objects, item)
		}
		w.Header().Set("Content-Type", lfsMedia)
		json.NewEncoder(w).Encode(map[string]any{"transfer": "basic", "objects": objects})
		return
	}
	oid, n, _ := strings.Cut(key, "/")
	size, err := strconv.ParseInt(n, 10, 64)
	if !digestName(oid) || err != nil || size < 0 || size > maxPackBytes {
		http.NotFound(w, req)
		return
	}
	p := lfsPointer{oid, size}
	switch req.Method {
	case "GET":
		f, err := r.lfsOpen(p)
		if err != nil {
			http.NotFound(w, req)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Length", n)
		w.Header().Set("Content-Type", "application/octet-stream")
		if _, err = io.Copy(w, f); err != nil {
			panic(http.ErrAbortHandler)
		}
	case "PUT":
		if !writeAllowed() {
			return
		}
		if _, err = r.lfsIngest(req.Body, &p, true); err != nil {
			http.Error(w, "invalid LFS payload", 422)
			return
		}
		w.WriteHeader(http.StatusOK)
	default:
		http.NotFound(w, req)
	}
}
