package vcs

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const diffPlumbing = "-r -p --patch --raw --name-only --name-status --exit-code --quiet -z --no-renames --find-renames --no-ext-diff --stat --numstat --binary --full-index --no-abbrev"

var plumbFlags = map[string]string{
	"fast-import": "--quiet --force --done", "fast-export": "--all --no-data --use-done-feature --signed-tags: --full-tree",
	"send-email": "--dry-run --to: --cc: --from: --smtp-server:",

	"diff-index": diffPlumbing + " --cached", "diff-files": diffPlumbing, "diff-tree": diffPlumbing + " --root --no-commit-id",
	"merge-tree": "--write-tree --name-only --allow-unrelated-histories -z --merge-base: --no-messages",
	"merge-file": "-p --stdout --ours --theirs --union --diff3 --zdiff3 -L: --marker-size: -q --quiet",

	"symbolic-ref": "-q --quiet --short --no-recurse --delete -d -m:", "update-ref": "-d --no-deref --stdin -m: -z", "name-rev": "--all --tags --name-only --always --no-undefined",
	"for-each-ref":     "--format: --sort: --count: --points-at: --contains: --no-contains: --merged: --no-merged: --omit-empty",
	"check-ref-format": "--branch --allow-onelevel --normalize --refspec-pattern",

	"write-tree": "--prefix: --missing-ok", "read-tree": "--empty -m --reset -u -i",
	"commit-tree": "-p: -m: -F: -S --no-gpg-sign", "mktree": "-z --missing --batch", "mktag": "--no-strict",
	"prune-packed": "-n --dry-run -q --quiet", "unpack-objects": "-n -q --strict",
	"cherry": "-v --abbrev:", "replace": "-d -f --force --list -l",
}

func init() {
	for k, flags := range plumbFlags {
		usage[k] = flags
	}
}

func (r *repo) loadReplacements() error {
	if os.Getenv("GIT_NO_REPLACE_OBJECTS") != "" || !r.boolean("core", "usereplacerefs", true) {
		return nil
	}
	if !r.tables && !exists(r.file("refs/replace")) && !exists(r.file("packed-refs")) {
		return nil
	}
	refs, e := r.refs()
	if e != nil {
		return e
	}
	r.replacements = map[string]string{}
	for k, v := range refs {
		if key, ok := strings.CutPrefix(k, "refs/replace/"); ok && r.validID(key) {
			r.replacements[key] = v
		}
	}
	return nil
}
func (r *repo) unTag(id string) (string, error) {
	for i := 0; i < 32; i++ {
		obj, e := r.read(id)
		if e != nil {
			return "", e
		}
		if obj.kind != "tag" {
			return id, nil
		}
		id = field(obj.data, "object")
	}
	return "", errors.New("tag indirection limit")
}
func (r *repo) objectExpr(v string) (string, error) {
	name, path, has := strings.Cut(v, ":")
	if !has || name == "" {
		return r.resolve(v)
	}
	id, e := r.resolve(name)
	if e != nil {
		return "", e
	}
	id, e = r.peel(id, "tree")
	if e != nil || path == "" {
		return id, e
	}
	for _, part := range strings.Split(strings.TrimSuffix(path, "/"), "/") {
		obj, e := r.read(id)
		if e != nil {
			return "", e
		}
		if obj.kind != "tree" {
			return "", errors.New("expected tree")
		}
		tree, e := r.decodeTree(obj.data)
		if e != nil {
			return "", e
		}
		id = tree[part].id
		if id == "" {
			return "", fmt.Errorf("unknown path %q", path)
		}
	}
	return id, nil
}
func treeKind(mode uint32) string {
	switch mode {
	case 040000:
		return "tree"
	case 0160000:
		return "commit"
	case 0100644, 0100755, 0120000:
		return "blob"
	}
	return ""
}
func readData(rd io.Reader) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(rd, maxObject+1))
	if len(b) > maxObject {
		return nil, errors.New("object too large")
	}
	return b, e
}
func (r *repo) checkEntry(ent entry) error {
	if !r.validID(ent.id) || treeKind(ent.mode) == "" {
		return errors.New("invalid tree entry")
	}
	if ent.mode == 0160000 {
		return nil
	}
	obj, e := r.read(ent.id)
	if e != nil {
		return e
	}
	if obj.kind != treeKind(ent.mode) {
		return errors.New("object type does not match mode")
	}
	return nil
}
func (r *repo) makeTrees(o options, w io.Writer) error {
	rd := bufio.NewReader(os.Stdin)
	sep := byte('\n')
	if o.has("-z") {
		sep = 0
	}
	tree := snapshot{}
	flush := func() error {
		id, e := r.writeTree(tree)
		if e == nil {
			fmt.Fprintln(w, id)
		}
		tree = snapshot{}
		return e
	}
	for {
		line, e := rd.ReadString(sep)
		if e == io.EOF && line == "" {
			if len(tree) == 0 && o.has("--batch") {
				return nil
			}
			return flush()
		}
		if e != nil && e != io.EOF {
			return e
		}
		line = strings.TrimSuffix(line, string(sep))
		if line == "" && o.has("--batch") {
			if e = flush(); e != nil {
				return e
			}
			continue
		}
		header, name, ok := strings.Cut(line, "\t")
		parts := strings.Fields(header)
		if !ok || len(parts) != 3 {
			return errors.New("invalid mktree record")
		}
		if sep != 0 && strings.HasPrefix(name, "\"") {
			name, e = strconv.Unquote(name)
			if e != nil {
				return e
			}
		}
		mode, e := strconv.ParseUint(parts[0], 8, 32)
		ent := entry{uint32(mode), parts[2]}
		if e != nil || !r.validID(ent.id) || treeKind(ent.mode) != parts[1] || safeName(name) != nil || strings.Contains(name, "/") || tree[name].id != "" {
			return errors.New("invalid or duplicate mktree entry")
		}
		if !o.has("--missing") {
			if e = r.checkEntry(ent); e != nil {
				return e
			}
		}
		tree[name] = ent
	}
}
func (r *repo) commitTree(tree string, o options) (string, error) {
	id, e := r.objectExpr(tree)
	if e != nil {
		return "", e
	}
	t, e := r.read(id)
	if e != nil || t.kind != "tree" {
		return "", errors.New("expected tree")
	}
	var b bytes.Buffer
	fmt.Fprintln(&b, "tree", id)
	if o.has("-p") {
		seen := map[string]bool{}
		for _, p := range strings.Split(o["-p"], "\x00") {
			parent, e := r.commitID(p)
			if e != nil {
				return "", e
			}
			if !seen[parent] {
				fmt.Fprintln(&b, "parent", parent)
				seen[parent] = true
			}
		}
	}
	author, e := r.signature("AUTHOR")
	if e != nil {
		return "", e
	}
	committer, e := r.signature("COMMITTER")
	if e != nil {
		return "", e
	}
	fmt.Fprintf(&b, "author %s\ncommitter %s\n\n", author, committer)
	if o.has("-m") {
		if o.has("-F") {
			return "", errors.New("conflicting message sources")
		}
		fmt.Fprintln(&b, strings.ReplaceAll(o["-m"], "\x00", "\n\n"))
	} else {
		f := os.Stdin
		if name := o.get("-F", "-"); name != "-" {
			f, e = os.Open(name)
			if e != nil {
				return "", e
			}
			defer f.Close()
		}
		msg, e := readData(f)
		if e != nil {
			return "", e
		}
		b.Write(msg)
	}
	return r.storeCommit(b.Bytes())
}
func (r *repo) readTree(a []string, o options) error {
	if o.has("--empty") && len(a) > 0 || len(a) > 1 && !o.has("-m") || len(a) > 3 || o.has("-u") && (r.bare || o.has("-i") || !o.has("-m") && !o.has("--reset")) {
		return errors.New("invalid read-tree mode")
	}
	return r.mutate("read-tree", func() error {
		idx, e := r.readIndex()
		if e != nil {
			return e
		}
		current, e := idx.state()
		if e != nil && !o.has("--reset") {
			return e
		}
		var trees []snapshot
		for _, rev := range a {
			id, e := r.objectExpr(rev)
			if e != nil {
				return e
			}
			files, e := r.files(id)
			if e != nil {
				return e
			}
			trees = append(trees, files)
		}
		next := snapshot{}
		var conflicts map[string][]record
		if len(trees) > 0 {
			next = trees[len(trees)-1]
		}
		if len(trees) == 2 {
			for path, item := range current {
				if trees[0][path] != item && item != next[path] {
					if next[path] != trees[0][path] {
						return fmt.Errorf("local changes to %s", path)
					}
					next[path] = item
				}
			}
			for path := range trees[0] {
				if current[path].id == "" {
					if next[path] != trees[0][path] && next[path].id != "" {
						return fmt.Errorf("local deletion of %s", path)
					}
					delete(next, path)
				}
			}
		}
		if len(trees) == 3 {
			next, conflicts, e = r.mergeSnapshots(trees[0], trees[1], trees[2], a[2])
			if e != nil {
				return e
			}
		}
		if o.has("-u") {
			return r.transition(current, next, conflicts, false, func() error { return nil })
		}
		if e = r.checkSnapshot(next); e != nil {
			return e
		}
		entries := map[string][]record{}
		for p, v := range next {
			if prior := idx.normal(p); prior.entry == v {
				entries[p] = []record{prior}
			} else {
				entries[p] = []record{{entry: v}}
			}
		}
		for p, list := range conflicts {
			entries[p] = list
		}
		idx.entries = entries
		idx.undo = nil
		return r.saveIndex(idx)
	})
}

func (r *repo) unpackObjects(dry bool) error {
	d, e := os.MkdirTemp("", "revfloe-unpack-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(d)
	tmp, e := createRepo(d, "main", true, false, r.sha256, false)
	if e != nil {
		return e
	}
	if _, e = tmp.readPack(os.Stdin); e != nil {
		return e
	}
	if e = tmp.loadPacks(); e != nil {
		return e
	}
	for _, p := range tmp.packs {
		for i := 0; i < p.n; i++ {
			id := hex.EncodeToString(p.oid(i))
			obj, e := tmp.checkedPacked(id)
			if e != nil {
				return e
			}
			if !dry {
				if _, e = r.put(obj); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
func (r *repo) prunePacked(dry bool, w io.Writer) error {
	guard, e := r.guard()
	if e != nil {
		return e
	}
	defer guard.Close()
	if e = r.finishPrevious(); e != nil {
		return e
	}
	if e = r.maintenanceSafe(); e != nil {
		return e
	}
	if e = r.loadPacks(); e != nil {
		return e
	}
	loose, e := r.looseObjects()
	if e != nil {
		return e
	}
	var drop []string
	for _, id := range keys(loose) {
		if p, _ := r.findPacked(id); p != nil {
			if _, e = r.checkedPacked(id); e != nil {
				return e
			}
			if dry {
				fmt.Fprintln(w, "rm -f", r.objectPath(id))
			}
			drop = append(drop, id)
		}
	}
	if dry {
		return nil
	}
	return r.removeLoose(drop, loose)
}
func (r *repo) replaceRef(a []string, o options, w io.Writer) error {
	prefix := "refs/replace/"
	if len(a) == 0 && !o.has("-d") {
		all, e := r.refs()
		if e != nil {
			return e
		}
		for _, ref := range keys(all) {
			if strings.HasPrefix(ref, prefix) {
				fmt.Fprintln(w, strings.TrimPrefix(ref, prefix))
			}
		}
		return nil
	}
	if len(a) != 2 && !o.has("-d") || len(a) < 1 {
		return errors.New("expected original and replacement")
	}
	return r.mutate("replace", func() error {
		id, e := r.resolve(a[0])
		if e != nil {
			return e
		}
		ref := prefix + id
		old, e := r.ref(ref)
		if e != nil {
			return e
		}
		if o.has("-d") {
			drop := map[string]string{}
			for _, name := range a {
				key, e := r.resolve(name)
				if e != nil {
					return e
				}
				v, e := r.ref(prefix + key)
				if e != nil {
					return e
				}
				drop[prefix+key] = v
			}
			return r.deleteRefs(drop)
		}
		if old != "" && !o.has("-f") && !o.has("--force") {
			return errors.New("replacement already exists")
		}
		next, e := r.resolve(a[1])
		if e != nil {
			return e
		}
		x, e := r.read(id)
		if e != nil {
			return e
		}
		y, e := r.read(next)
		if e != nil {
			return e
		}
		if x.kind != y.kind || next == id {
			return errors.New("invalid replacement")
		}
		return r.update(ref, old, next, "replace")
	})
}

func plumbing(cmd string, args []string, w io.Writer, invalid error) error {
	o, a, e := parseOptions(cmd, args)
	if e != nil {
		return e
	}
	if cmd == "merge-file" {
		return mergeFiles(a, o, w)
	}
	if cmd == "check-ref-format" {
		if len(a) != 1 {
			return invalid
		}
		v := a[0]
		if o.has("--normalize") {
			v = strings.TrimLeft(v, "/")
			for strings.Contains(v, "//") {
				v = strings.ReplaceAll(v, "//", "/")
			}
		}
		if o.has("--branch") {
			if strings.HasPrefix(v, "@{-") {
				r, e := openRepo(".", true)
				if e != nil {
					return ErrNoMatch
				}
				var previous string
				v, previous, e = r.previousCheckout(v)
				if v == "" {
					v = previous
				}
				if e != nil {
					return ErrNoMatch
				}
			}
			if _, e := branchRef(v); e != nil {
				return ErrNoMatch
			}
		} else if !checkRefSyntax(v, o) {
			return ErrNoMatch
		}
		if o.has("--branch") || o.has("--normalize") {
			fmt.Fprintln(w, v)
		}
		return nil
	}
	r, e := openRepo(".", true)
	if e != nil {
		return e
	}
	r.runOpts = o
	var id string
	switch cmd {
	case "send-email":
		return r.sendEmail(a, o, w)
	case "fast-export":
		return r.fastExport(a, o, w)
	case "fast-import":
		if len(a) != 0 {
			return invalid
		}
		return r.fastImport(o, w)
	case "merge-tree":
		return r.mergeTrees(a, o, w)
	case "diff-index", "diff-files", "diff-tree":
		return r.diffCommand(cmd, a, o, w)
	case "update-ref":
		return r.editRefs(a, o, w)
	case "symbolic-ref":
		return r.symCommand(a, o, w)
	case "name-rev":
		return r.nameRev(a, o, w)
	case "for-each-ref":
		return r.listRefs(cmd, a, o, w)
	case "cherry":
		if len(a) > 3 {
			return invalid
		}
		for len(a) < 2 {
			a = append(a, []string{"@{u}", "HEAD"}[len(a)])
		}
		opts := options{"--right-only": "", "--cherry-mark": "", "--reverse": "", "--no-merges": ""}
		revs := []string{a[0] + "..." + a[1]}
		if len(a) == 3 {
			revs = append(revs, "^"+a[2])
		}
		rows, e := r.walkHistory(revs, opts)
		if e != nil {
			return e
		}
		n, e := strconv.Atoi(o.get("--abbrev", strconv.Itoa(2*r.hashSize())))
		if e != nil || n < 1 || n > 2*r.hashSize() {
			return invalid
		}
		for _, v := range rows {
			mark := "+"
			if v.side == "=" {
				mark = "-"
			}
			fmt.Fprint(w, mark, " ", v.id[:n])
			if o.has("-v") {
				fmt.Fprint(w, " ", strings.SplitN(v.c.message, "\n", 2)[0])
			}
			fmt.Fprintln(w)
		}
		return nil
	case "replace":
		return r.replaceRef(a, o, w)
	case "read-tree":
		return r.readTree(a, o)
	case "write-tree":
		if len(a) != 0 {
			return invalid
		}
		idx, e := r.readIndex()
		if e != nil {
			return e
		}
		files, e := idx.state()
		if e != nil {
			return e
		}
		prefix := o["--prefix"]
		if prefix != "" && !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		tree := snapshot{}
		for p, v := range files {
			if name, ok := strings.CutPrefix(p, prefix); ok {
				if !o.has("--missing-ok") {
					if e = r.checkEntry(v); e != nil {
						return e
					}
				}
				tree[name] = v
			}
		}
		if prefix != "" && len(tree) == 0 {
			return errors.New("invalid tree prefix")
		}
		id, e = r.writeTree(tree)
	case "mktree":
		if len(a) != 0 {
			return invalid
		}
		return r.makeTrees(o, w)
	case "mktag":
		if len(a) != 0 {
			return invalid
		}
		data, e := readData(os.Stdin)
		if e != nil {
			return e
		}
		lines := bytes.SplitN(data, []byte("\n"), 6)
		if len(lines) < 6 || len(lines[4]) != 0 || bytes.IndexByte(data, 0) >= 0 {
			return invalid
		}
		vals := []string{}
		for i, k := range []string{"object", "type", "tag", "tagger"} {
			value, ok := strings.CutPrefix(string(lines[i]), k+" ")
			if !ok || value == "" {
				return invalid
			}
			vals = append(vals, value)
		}
		obj, e := r.read(vals[0])
		if e != nil || obj.kind != vals[1] || validRef("refs/tags/"+vals[2]) != nil || parseIdentity(vals[3]).email == "" {
			return errors.New("malformed tag or target")
		}
		id, e = r.put(object{"tag", data})
	case "commit-tree":
		if len(a) != 1 {
			return invalid
		}
		id, e = r.commitTree(a[0], o)
	case "unpack-objects":
		if len(a) > 0 {
			return invalid
		}
		return r.unpackObjects(o.has("-n"))
	case "prune-packed":
		if len(a) > 0 {
			return invalid
		}
		return r.prunePacked(o.has("-n") || o.has("--dry-run"), w)
	default:
		return invalid
	}
	if e == nil {
		fmt.Fprintln(w, id)
	}
	return e
}
