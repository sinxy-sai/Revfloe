package vcs

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type object struct {
	kind string
	data []byte
}
type entry struct {
	mode uint32
	id   string
}
type snapshot map[string]entry
type commit struct {
	tree    string
	parents []string
	message string
	author  string
}

const maxObject = 512 << 20

func validOID(s string) bool {
	if len(s) != 40 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (o object) raw() []byte {
	return append([]byte(fmt.Sprintf("%s %d\x00", o.kind, len(o.data))), o.data...)
}

func (o object) id() string { return fmt.Sprintf("%x", sha1.Sum(o.raw())) }

func (r *repo) objectPath(id string) string { return r.file("objects/" + id[:2] + "/" + id[2:]) }

func (r *repo) put(o object) (string, error) {
	if len(o.data) > maxObject {
		return "", errors.New("object size limit exceeded")
	}
	raw := o.raw()
	id := fmt.Sprintf("%x", sha1.Sum(raw))
	path := r.objectPath(id)
	if exists(path) {
		_, err := r.read(id)
		return id, err
	}
	var dst bytes.Buffer
	zw := zlib.NewWriter(&dst)
	if _, err := zw.Write(raw); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	if err := atomicFile(path, dst.Bytes()); err != nil {
		return "", err
	}
	return id, nil
}

func inflate(src io.Reader, limit int64) ([]byte, error) {
	z, err := zlib.NewReader(src)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	data, err := io.ReadAll(io.LimitReader(z, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("object size limit exceeded")
	}
	return data, err
}

func (r *repo) read(id string) (object, error) {
	if !validOID(id) {
		return object{}, fmt.Errorf("invalid object ID %q", id)
	}
	f, err := os.Open(r.objectPath(id))
	if errors.Is(err, os.ErrNotExist) {
		o, err := r.packedObject(id)
		if err != nil {
			return object{}, err
		}
		if o.id() != id {
			return object{}, fmt.Errorf("pack checksum mismatch for %s", id)
		}
		return o, nil
	}
	if err != nil {
		return object{}, err
	}
	defer f.Close()
	raw, err := inflate(f, maxObject+64)
	if err != nil {
		return object{}, err
	}
	header, data, ok := bytes.Cut(raw, []byte{0})
	kind, length, found := strings.Cut(string(header), " ")
	if !ok || !found || length != strconv.Itoa(len(data)) || fmt.Sprintf("%x", sha1.Sum(raw)) != id {
		return object{}, fmt.Errorf("corrupt object %s", id)
	}
	return object{kind, data}, nil
}

func (r *repo) resolve(name string) (string, error) {
	if strings.HasSuffix(name, "}") && strings.Contains(name, "@{") {
		return r.resolveLog(name)
	}
	if name == "@" {
		name = "HEAD"
	}
	if name == "ORIG_HEAD" {
		b, err := os.ReadFile(r.file("ORIG_HEAD"))
		if err != nil {
			return "", err
		}
		id := strings.TrimSpace(string(b))
		if !validOID(id) {
			return "", errors.New("invalid ORIG_HEAD")
		}
		return id, nil
	}
	if name == "HEAD" || strings.HasPrefix(name, "refs/") {
		if id, err := r.ref(name); err == nil && id != "" {
			return id, nil
		}
	}
	if pos := strings.LastIndexAny(name, "~^"); pos >= 0 {
		n := 1
		if pos+1 < len(name) {
			var err error
			n, err = strconv.Atoi(name[pos+1:])
			if err != nil || n < 0 {
				return "", fmt.Errorf("invalid revision %s", name)
			}
		}
		id, err := r.resolve(name[:pos])
		if err != nil {
			return "", err
		}
		for i := 0; i < n; i++ {
			c, err := r.getCommit(id)
			if err != nil {
				return "", err
			}
			k := 0
			if name[pos] == '^' {
				k = n - 1
				i = n
			}
			if len(c.parents) <= k {
				return "", fmt.Errorf("no such parent: %s", name)
			}
			id = c.parents[k]
		}
		return id, nil
	}
	for _, prefix := range []string{"refs/tags/", "refs/heads/", "refs/remotes/"} {
		if validRef(prefix+name) != nil {
			continue
		}
		id, err := r.ref(prefix + name)
		if err != nil {
			return "", err
		}
		if id != "" {
			return id, nil
		}
	}
	if len(name) >= 4 && len(name) <= 40 && strings.Trim(name, "0123456789abcdefABCDEF") == "" {
		name = strings.ToLower(name)
		matches := map[string]bool{}
		files, _ := os.ReadDir(r.file("objects/" + name[:2]))
		for _, file := range files {
			id := name[:2] + file.Name()
			if validOID(id) && strings.HasPrefix(id, name) {
				matches[id] = true
			}
		}
		if len(name) != 40 || len(matches) == 0 {
			if err := r.loadPacks(); err != nil {
				return "", err
			}
			for id := range r.packed {
				if strings.HasPrefix(id, name) {
					matches[id] = true
				}
			}
		}
		if len(matches) > 1 {
			return "", fmt.Errorf("ambiguous object %q", name)
		}
		for id := range matches {
			return id, nil
		}
	}
	return "", fmt.Errorf("unknown revision: %s", name)
}

func (r *repo) peel(id, kind string) (string, error) {
	for i := 0; i < 32; i++ {
		o, err := r.read(id)
		if err != nil {
			return "", err
		}
		if o.kind == kind {
			return id, nil
		}
		switch {
		case o.kind == "tag":
			id = field(o.data, "object")
		case o.kind == "commit" && kind == "tree":
			id = field(o.data, "tree")
		default:
			return "", fmt.Errorf("%s is not a %s", id, kind)
		}
	}
	return "", errors.New("excessive tag indirection")
}

func field(b []byte, key string) string {
	first, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimPrefix(first, key+" ")
}

func decodeCommit(o object) (commit, error) {
	header, msg, ok := bytes.Cut(o.data, []byte("\n\n"))
	c := commit{message: string(msg)}
	if !ok || o.kind != "commit" {
		return c, errors.New("expected commit")
	}
	for _, line := range strings.Split(string(header), "\n") {
		k, v, _ := strings.Cut(line, " ")
		switch k {
		case "tree":
			c.tree = v
		case "author":
			c.author = v
		case "parent":
			if !validOID(v) {
				return c, errors.New("bad parent")
			}
			c.parents = append(c.parents, v)
		}
	}
	if !validOID(c.tree) {
		return c, errors.New("invalid commit tree")
	}
	return c, nil
}

func (r *repo) getCommit(id string) (commit, error) {
	o, err := r.read(id)
	if err != nil {
		return commit{}, err
	}
	return decodeCommit(o)
}

func decodeTree(data []byte) (snapshot, error) {
	out := snapshot{}
	for len(data) > 0 {
		raw, tail, ok := bytes.Cut(data, []byte{0})
		mode, name, sep := strings.Cut(string(raw), " ")
		m, err := strconv.ParseUint(mode, 8, 32)
		if !ok || !sep || err != nil || len(tail) < 20 || strings.Contains(name, "/") || safeName(name) != nil {
			return nil, errors.New("invalid tree entry")
		}
		if _, ok := out[name]; ok {
			return nil, fmt.Errorf("duplicate tree entry %q", name)
		}
		out[name] = entry{uint32(m), hex.EncodeToString(tail[:20])}
		data = tail[20:]
	}
	return out, nil
}

func treeOrder(t snapshot) []string {
	names := keys(t)
	sortKey := func(s string) string {
		if t[s].mode == 040000 {
			return s + "/"
		}
		return s
	}
	sort.Slice(names, func(i, j int) bool { return sortKey(names[i]) < sortKey(names[j]) })
	return names
}

func (r *repo) writeTree(files snapshot) (string, error) {
	tree := snapshot{}
	dirs := map[string]snapshot{}
	for path, e := range files {
		if err := safeName(path); err != nil {
			return "", err
		}
		name, rest, nested := strings.Cut(path, "/")
		if !nested {
			tree[name] = e
			continue
		}
		if dirs[name] == nil {
			dirs[name] = snapshot{}
		}
		dirs[name][rest] = e
	}
	for name, sub := range dirs {
		if _, ok := tree[name]; ok {
			return "", fmt.Errorf("file and directory overlap: %s", name)
		}
		id, err := r.writeTree(sub)
		if err != nil {
			return "", err
		}
		tree[name] = entry{040000, id}
	}
	var buf bytes.Buffer
	for _, name := range treeOrder(tree) {
		e := tree[name]
		oid, err := hex.DecodeString(e.id)
		if err != nil || len(oid) != 20 {
			return "", errors.New("bad tree object ID")
		}
		fmt.Fprintf(&buf, "%o %s\x00", e.mode, name)
		buf.Write(oid)
	}
	return r.put(object{"tree", buf.Bytes()})
}

func (r *repo) files(id string) (snapshot, error) {
	result := snapshot{}
	if id == "" {
		return result, nil
	}
	tree, err := r.peel(id, "tree")
	if err != nil {
		return nil, err
	}
	var visit func(string, string, int) error
	visit = func(id, prefix string, depth int) error {
		if depth > 256 {
			return errors.New("tree too deep")
		}
		o, err := r.read(id)
		if err != nil {
			return err
		}
		if o.kind != "tree" {
			return errors.New("expected subtree")
		}
		sub, err := decodeTree(o.data)
		if err != nil {
			return err
		}
		for name, e := range sub {
			path := prefix + name
			if e.mode == 040000 {
				if err = visit(e.id, path+"/", depth+1); err != nil {
					return err
				}
			} else {
				result[path] = e
			}
		}
		return nil
	}
	return result, visit(tree, "", 0)
}

func (r *repo) signature(role string) (string, error) {
	get := func(key string) string {
		if v := os.Getenv("GIT_" + role + "_" + strings.ToUpper(key)); v != "" {
			return v
		}
		return r.setting("user", key)
	}
	name, email := get("name"), get("email")
	if name == "" || email == "" || strings.ContainsAny(name+email, "<>\r\n") {
		return "", errors.New("configure user.name and user.email")
	}
	now := time.Now()
	return fmt.Sprintf("%s <%s> %d %s", name, email, now.Unix(), now.Format("-0700")), nil
}

func (r *repo) newCommit(files snapshot, parents []string, message string) (string, error) {
	return r.commitAs(files, parents, message, "")
}

func (r *repo) commitAs(files snapshot, parents []string, message, a string) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", errors.New("missing commit message (-m)")
	}
	if a == "" {
		var err error
		a, err = r.signature("AUTHOR")
		if err != nil {
			return "", err
		}
	}
	c, err := r.signature("COMMITTER")
	if err != nil {
		return "", err
	}
	tree, err := r.writeTree(files)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	fmt.Fprintln(&b, "tree", tree)
	for _, p := range parents {
		if p != "" {
			fmt.Fprintln(&b, "parent", p)
		}
	}
	fmt.Fprintf(&b, "author %s\ncommitter %s\n\n%s\n", a, c, strings.TrimRight(message, "\n"))
	return r.put(object{"commit", b.Bytes()})
}
