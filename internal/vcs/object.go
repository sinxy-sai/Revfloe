package vcs

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	tree      string
	parents   []string
	message   string
	author    string
	committer string
}

const maxObject = 512 << 20

func validOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (o object) header() []byte {
	b := append([]byte(o.kind), ' ')
	b = strconv.AppendInt(b, int64(len(o.data)), 10)
	return append(b, 0)
}
func (o object) id() string                 { return o.oid(20) }
func (r *repo) objectPath(id string) string { return r.file("objects/" + id[:2] + "/" + id[2:]) }

var compressors sync.Pool

func deflate(w io.Writer, header, data []byte) error {
	var z *zlib.Writer
	if old := compressors.Get(); old != nil {
		z = old.(*zlib.Writer)
		z.Reset(w)
	} else {
		z = zlib.NewWriter(w)
	}
	if len(header) > 0 {
		if _, err := z.Write(header); err != nil {
			return err
		}
	}
	if _, err := z.Write(data); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	z.Reset(io.Discard)
	compressors.Put(z)
	return nil
}
func (r *repo) put(o object) (string, error) {
	if len(o.data) > maxObject {
		return "", errors.New("object size limit exceeded")
	}
	id := r.oid(o)
	found, err := r.hasObject(id)
	if err != nil {
		return "", err
	}
	if found {
		_, err = r.read(id)
		return id, err
	}
	path := r.objectPath(id)
	dir := filepath.Dir(path)
	if err := mkdirDurable(dir); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "tmp_revfloe_")
	if err != nil {
		return "", err
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	buf := bufio.NewWriterSize(f, 32<<10)
	if err = deflate(buf, o.header(), o.data); err != nil {
		return "", err
	}
	if err = buf.Flush(); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	return id, durableRename(f.Name(), path)
}

func (r *repo) read(id string) (object, error) {
	for i := 0; r.replacements[id] != ""; i++ {
		if i >= 16 {
			return object{}, errors.New("replace reference loop")
		}
		id = r.replacements[id]
	}
	o, err := r.readLocal(id)
	if err != nil && r.promisor != "" {
		if ok, e := r.hasObject(id); e == nil && !ok && r.promised(id) {
			if e = r.hydrate([]string{id}); e != nil {
				return object{}, e
			}
			return r.readLocal(id)
		}
	}
	return o, err
}
func (r *repo) readLocal(id string) (object, error) {
	if !r.validID(id) {
		return object{}, fmt.Errorf("invalid object ID %q", id)
	}
	if r.packs != nil {
		if p, _ := r.findPacked(id); p != nil {
			return r.checkedPacked(id)
		}
	}
	o, err := r.readLoose(id)
	if errors.Is(err, os.ErrNotExist) {
		return r.checkedPacked(id)
	}
	return o, err
}
func (r *repo) checkedPacked(id string) (object, error) {
	o, err := r.packedObject(id)
	if err == nil && r.oid(o) != id {
		return object{}, fmt.Errorf("pack checksum mismatch for %s", id)
	}
	return o, err
}
func (r *repo) readLoose(id string) (object, error) {
	f, err := os.Open(r.objectPath(id))
	if err != nil {
		return object{}, err
	}
	defer f.Close()
	src := bufio.NewReaderSize(f, 32<<10)
	z, err := openInflater(src)
	if err != nil {
		return object{}, err
	}
	in := bufio.NewReader(z)
	raw, err := in.ReadSlice(0)
	if err != nil || len(raw) > 64 {
		return object{}, fmt.Errorf("corrupt object %s", id)
	}
	kind, length, ok := strings.Cut(string(raw[:len(raw)-1]), " ")
	n, err := strconv.Atoi(length)
	if !ok || n < 0 || err != nil || n > maxObject || strconv.Itoa(n) != length {
		return object{}, errPack
	}
	data, err := readExact(in, int64(n))
	if err != nil {
		return object{}, err
	}
	if err = z.Close(); err != nil {
		return object{}, err
	}
	inflaters.Put(z)
	if _, err = src.ReadByte(); err != io.EOF {
		return object{}, fmt.Errorf("trailing data in object %s", id)
	}
	o := object{kind, data}
	if r.oid(o) != id {
		return object{}, fmt.Errorf("corrupt object %s", id)
	}
	return o, nil
}

func (r *repo) resolve(name string) (string, error) {
	if base, kind, ok := strings.Cut(name, "^{"); ok && strings.HasSuffix(kind, "}") {
		id, e := r.resolve(base)
		if e != nil {
			return "", e
		}
		kind = strings.TrimSuffix(kind, "}")
		if kind == "object" {
			_, e = r.read(id)
			return id, e
		}
		if kind == "" {
			return r.unTag(id)
		}
		return r.peel(id, kind)
	}
	if strings.HasPrefix(name, ":") {
		return r.stageID(name)
	}
	for _, suffix := range []string{"@{u}", "@{upstream}"} {
		if branch, ok := strings.CutSuffix(name, suffix); ok {
			target, err := r.upstreamRef(branch)
			if err != nil {
				return "", err
			}
			name = target
			break
		}
	}
	if name == "FETCH_HEAD" {
		data, err := os.ReadFile(r.file(name))
		if err != nil {
			return "", err
		}
		id, _, _ := strings.Cut(string(data), "\t")
		if !r.validID(id) {
			return "", errors.New("invalid FETCH_HEAD")
		}
		return id, nil
	}
	if strings.HasSuffix(name, "}") && strings.Contains(name, "@{") {
		return r.resolveLog(name)
	}
	if name == "stash" {
		name = "refs/stash"
	}
	if name == "@" {
		name = "HEAD"
	}
	if name == "CHERRY_PICK_HEAD" || name == "REVERT_HEAD" || name == "ORIG_HEAD" || name == "MERGE_HEAD" || name == "REBASE_HEAD" {
		b, err := os.ReadFile(r.file(name))
		if err != nil {
			return "", err
		}
		id := strings.TrimSpace(string(b))
		if !r.validID(id) {
			return "", fmt.Errorf("invalid %s", name)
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
		id, err = r.peel(id, "commit")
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
	if candidate := trackingPrefix(name) + "HEAD"; validRef(candidate) == nil {
		if id, e := r.ref(candidate); e == nil && id != "" {
			return id, nil
		}
	}
	if len(name) >= 4 && len(name) <= 2*r.hashSize() && strings.Trim(name, "0123456789abcdefABCDEF") == "" {
		name = strings.ToLower(name)
		matches := map[string]bool{}
		if len(name) == r.hashSize()*2 {
			ok, err := r.hasObject(name)
			if err != nil {
				return "", err
			}
			if ok || r.promised(name) {
				return name, nil
			}
		}
		files, _ := os.ReadDir(r.file("objects/" + name[:2]))
		for _, file := range files {
			id := name[:2] + file.Name()
			if r.validID(id) && strings.HasPrefix(id, name) {
				matches[id] = true
			}
		}
		if len(name) != 2*r.hashSize() || len(matches) == 0 {
			if err := r.loadPacks(); err != nil {
				return "", err
			}
			prefix, _ := hex.DecodeString(name + strings.Repeat("0", 2*r.hashSize()-len(name)))
			for _, p := range r.packs {
				lo, hi := p.bucket(hexByte(name))
				lo += sort.Search(hi-lo, func(i int) bool { return bytes.Compare(p.oid(lo+i), prefix) >= 0 })
				for i := lo; i < hi; i++ {
					id := hex.EncodeToString(p.oid(i))
					if !strings.HasPrefix(id, name) {
						break
					}
					matches[id] = true
					if len(matches) > 1 {
						break
					}
				}
			}
		}
		if len(matches) == 0 && r.promised(name) {
			return name, nil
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
		case "committer":
			c.committer = v
		case "parent":
			if !validOID(v) || len(v) != len(c.tree) {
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
	c, err := decodeCommit(o)
	if r.shallow[id] {
		c.parents = nil
	}
	return c, err
}

func decodeTree(data []byte) (snapshot, error) { return (&repo{}).decodeTree(data) }
func (r *repo) decodeTree(data []byte) (snapshot, error) {
	n := r.hashSize()
	out := snapshot{}
	for len(data) > 0 {
		raw, tail, ok := bytes.Cut(data, []byte{0})
		mode, name, sep := strings.Cut(string(raw), " ")
		m, err := strconv.ParseUint(mode, 8, 32)
		if !ok || !sep || err != nil || len(tail) < n || strings.Contains(name, "/") || safeName(name) != nil {
			return nil, errors.New("invalid tree entry")
		}
		if _, ok := out[name]; ok {
			return nil, fmt.Errorf("duplicate tree entry %q", name)
		}
		out[name] = entry{uint32(m), hex.EncodeToString(tail[:n])}
		data = tail[n:]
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
		if err != nil || len(oid) != r.hashSize() {
			return "", errors.New("bad tree object ID")
		}
		fmt.Fprintf(&buf, "%o %s\x00", e.mode, name)
		buf.Write(oid)
	}
	return r.put(object{"tree", buf.Bytes()})
}

func (r *repo) files(id string) (snapshot, error) { return r.flattenTree(id, false) }
func (r *repo) flattenTree(id string, dirs bool) (snapshot, error) {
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
		sub, err := r.decodeTree(o.data)
		if err != nil {
			return err
		}
		for name, e := range sub {
			path := prefix + name
			if e.mode == 040000 {
				if dirs {
					result[path] = e
				}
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
	now, err := gitDate(os.Getenv("GIT_" + role + "_DATE"))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s <%s> %d %s", name, email, now.Unix(), now.Format("-0700")), nil
}

func (r *repo) newCommit(files snapshot, parents []string, message string) (string, error) {
	return r.commitAs(files, parents, message, "")
}

func (r *repo) commitAs(files snapshot, parents []string, message, a string) (string, error) {
	if strings.TrimSpace(message) == "" && !r.runOpts.has("--allow-empty-message") {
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
	return r.storeCommit(b.Bytes())
}
