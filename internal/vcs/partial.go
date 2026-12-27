package vcs

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

func blobLimit(filter string) (int64, error) {
	if raw, ok := strings.CutPrefix(filter, "tree:"); ok {
		n, e := strconv.ParseUint(raw, 10, 31)
		if e != nil {
			return 0, errors.New("expected non-negative tree depth")
		}
		return int64(n), nil
	}
	if filter == "blob:none" {
		return 0, nil
	}
	raw, ok := strings.CutPrefix(filter, "blob:limit=")
	if !ok || len(raw) == 0 {
		return 0, errors.New("expected tree:<depth>, blob:none or blob:limit=<size>[k|m|g]")
	}
	scale := int64(1)
	if i := strings.IndexByte("kmg", raw[len(raw)-1]|0x20); i >= 0 {
		scale <<= 10 * (i + 1)
		raw = raw[:len(raw)-1]
	}
	n, err := strconv.ParseUint(raw, 10, 63)
	if err != nil || n > (1<<63-1)/uint64(scale) {
		return 0, errors.New("invalid object filter size")
	}
	return int64(n) * scale, nil
}

func (r *repo) repositoryExtensions() error {
	b, err := os.ReadFile(r.file("config"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	section := ""
	for _, row := range strings.Split(string(b), "\n") {
		row = strings.TrimSpace(row)
		if row == "" || row[0] == '#' || row[0] == ';' {
			continue
		}
		if strings.HasPrefix(row, "[") {
			section = strings.Trim(row, "[] ")
			continue
		}
		k, v, _ := strings.Cut(row, "=")
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.Trim(strings.TrimSpace(v), "\"")
		if strings.EqualFold(section, "extensions") {
			switch k {
			case "worktreeconfig", "noop":
			case "objectformat":
				switch v {
				case "sha1":
					r.sha256 = false
				case "sha256":
					r.sha256 = true
				default:
					return errors.New("unsupported object format")
				}
			case "refstorage":
				switch v {
				case "files":
					r.tables = false
				case "reftable":
					r.tables = true
				default:
					return errors.New("unsupported reference format")
				}
			case "partialclone":
				r.promisor = v
			default:
				if r.config("core", "repositoryformatversion") == "1" {
					return fmt.Errorf("unsupported repository extension %s", k)
				}
			}
		}
		if strings.HasPrefix(section, "remote \"") && strings.HasSuffix(section, "\"") && k == "promisor" && strings.EqualFold(v, "true") {
			r.promisor = strings.TrimSuffix(strings.TrimPrefix(section, "remote \""), "\"")
		}
	}
	if r.promisor != "" {
		if !validRemoteName(r.promisor) {
			return errors.New("invalid promisor remote")
		}
		r.filter = r.config(remoteSection(r.promisor), "partialclonefilter")
		if r.filter != "" {
			_, err = blobLimit(r.filter)
		}
	}
	return err
}

// A configured remote alone never turns an arbitrary missing object into
// a promise. Only object edges from a marked pack may be deferred.
func (r *repo) promised(id string) bool {
	if os.Getenv("GIT_NO_LAZY_FETCH") == "1" || r.promisor == "" || r.fetching || !validOID(id) {
		return false
	}
	if r.promises == nil {
		if r.loadPacks() != nil {
			return false
		}
		r.promises = map[string]bool{}
		for _, p := range r.packs {
			if !exists(strings.TrimSuffix(p.path, ".pack") + ".promisor") {
				continue
			}
			for i := 0; i < p.n; i++ {
				o, err := r.readLocal(hex.EncodeToString(p.oid(i)))
				if err == nil && o.kind == "commit" {
					if c, e := decodeCommit(o); e == nil {
						r.promises[c.tree] = true
					}
				}
				if err != nil || o.kind != "tree" {
					continue
				}
				entries, err := r.decodeTree(o.data)
				if err != nil {
					continue
				}
				for _, e := range entries {
					if blobMode(e.mode) || e.mode == 040000 {
						r.promises[e.id] = true
					}
				}
			}
		}
	}
	return r.promises[id]
}
func blobMode(mode uint32) bool { return mode == 0100644 || mode == 0100755 || mode == 0120000 }
func (r *repo) prefetchFiles(files snapshot, changed map[string]bool) error {
	if r.promisor == "" {
		return nil
	}
	ids := map[string]bool{}
	for name, e := range files {
		if (changed != nil && !changed[name]) || !blobMode(e.mode) {
			continue
		}
		found, err := r.hasObject(e.id)
		if err != nil {
			return err
		}
		if !found && r.promised(e.id) {
			ids[e.id] = true
		}
	}
	return r.hydrate(keys(ids))
}
func (r *repo) hydrate(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if r.fetching || os.Getenv("GIT_NO_LAZY_FETCH") == "1" {
		return errors.New("lazy object fetching disabled")
	}
	was := r.receiving
	r.receiving = true
	r.fetching = true
	defer func() { r.receiving = was; r.fetching = false }()
	for len(ids) > 0 {
		n := min(1024, len(ids))
		batch := ids[:n]
		ids = ids[n:]
		a, err := r.advertiseRemote(r.promisor, false)
		if err != nil {
			return err
		}
		if a.local != nil {
			for _, id := range batch {
				o, err := a.local.readLocal(id)
				if err != nil || (o.kind != "blob" && o.kind != "tree") {
					return fmt.Errorf("missing promised object %s", id)
				}
			}
			_, err = r.storePack(a.local, batch, standardPack())
		} else {
			err = a.peer.fetch(r, batch, depthRequest{fresh: true}, boundary{}, false)
		}
		a.close()
		if err != nil {
			return err
		}
		for _, id := range batch {
			o, err := r.readLocal(id)
			if err != nil || (o.kind != "blob" && o.kind != "tree") {
				return fmt.Errorf("remote did not supply object %s", id)
			}
		}
	}
	return nil
}
func (r *repo) promisorCommand(args []string, w io.Writer) error {
	if len(args) != 1 || (args[0] != "list" && args[0] != "fetch") {
		return errors.New("expected promisor list or fetch")
	}
	if r.promisor == "" {
		return errors.New("no promisor remote")
	}
	for layer := 0; layer <= 258; layer++ {
		r.promised(r.zero())
		var ids []string
		for _, id := range keys(r.promises) {
			ok, err := r.hasObject(id)
			if err != nil {
				return err
			}
			if !ok {
				ids = append(ids, id)
			}
		}
		if args[0] == "fetch" {
			if len(ids) == 0 {
				return nil
			}
			if err := r.hydrate(ids); err != nil {
				return err
			}
			continue
		}
		for _, id := range ids {
			fmt.Fprintln(w, id)
		}
		return nil
	}
	return errors.New("excessive missing tree depth")
}

// Only advertise individual trees and blobs reachable from public heads or tags.
// A guessed object name must not grant access to private/dangling data.
func (r *repo) allowWant(id string, allowed map[string]bool) bool {
	if allowed[id] {
		return true
	}
	if !allowed["scanned"] {
		ids, err := r.walkObjects(keys(allowed), nil, nil, false)
		if err != nil {
			return false
		}
		allowed["scanned"] = true
		for _, oid := range ids {
			allowed["reachable:"+oid] = true
		}
	}
	if !allowed["reachable:"+id] {
		return false
	}
	o, err := r.readLocal(id)
	return err == nil && (o.kind == "blob" || o.kind == "tree")
}
func (r *repo) filtered(filter string) (*repo, error) {
	if filter == "" {
		return r, nil
	}
	n, err := blobLimit(filter)
	if err != nil {
		return nil, err
	}
	v := *r
	if strings.HasPrefix(filter, "tree:") {
		limit := int(n)
		v.treeLimit = &limit
	} else {
		v.omit = &n
	}
	return &v, nil
}
