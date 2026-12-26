package vcs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// fast-export uses marks for objects and emits complete trees. Only the
// catalogue of marks and one commit's snapshot need to be resident.
func (r *repo) fastExport(a []string, o options, out io.Writer) error {
	refs, e := r.refs()
	if e != nil {
		return e
	}
	selected := map[string]string{}
	if o.has("--all") {
		selected = refs
	}
	if len(a) == 0 && !o.has("--all") {
		a = []string{"HEAD"}
	}
	for _, rev := range a {
		ref := rev
		if rev == "HEAD" {
			ref, _, e = r.head()
			if e != nil {
				return e
			}
		} else {
			ref, e = qualify(rev, refs)
			if e != nil {
				return e
			}
		}
		if refs[ref] == "" {
			return fmt.Errorf("expected branch or tag: %s", rev)
		}
		selected[ref] = refs[ref]
	}
	w := bufio.NewWriter(out)
	if o.has("--use-done-feature") {
		fmt.Fprintln(w, "feature done")
	}
	marks := map[string]string{}
	next := func(id string) string { mark := ":" + strconv.Itoa(len(marks)+1); marks[id] = mark; return mark }
	data := func(b []byte) error {
		fmt.Fprintln(w, "data", len(b))
		if _, e := w.Write(b); e != nil {
			return e
		}
		return w.WriteByte('\n')
	}
	// Process branches first so tag-only history also has a valid source.
	names := keys(selected)
	for _, name := range names {
		id, e := r.peel(selected[name], "commit")
		if e != nil {
			return e
		}
		if marks[id] != "" {
			continue
		}
		history, e := r.walkHistory([]string{id}, options{"--reverse": "", "--topo-order": ""})
		if e != nil {
			return e
		}
		for _, v := range history {
			if marks[v.id] != "" {
				continue
			}
			obj, e := r.read(v.id)
			if e != nil {
				return e
			}
			if headerField(obj.data, "gpgsig") != "" || headerField(obj.data, "gpgsig-sha256") != "" {
				return errors.New("signed commit requires lossless bundle transfer")
			}
			files, e := r.files(v.c.tree)
			if e != nil {
				return e
			}
			for _, p := range keys(files) {
				item := files[p]
				if item.mode == 0160000 || marks[item.id] != "" || o.has("--no-data") {
					continue
				}
				b, e := r.read(item.id)
				if e != nil {
					return e
				}
				fmt.Fprintf(w, "blob\nmark %s\n", next(item.id))
				if e = data(b.data); e != nil {
					return e
				}
			}
			if len(v.c.parents) == 0 {
				fmt.Fprintf(w, "reset %s\n\n", name)
			}
			fmt.Fprintf(w, "commit %s\nmark %s\nauthor %s\ncommitter %s\n", name, next(v.id), v.c.author, v.c.committer)
			if e = data([]byte(v.c.message)); e != nil {
				return e
			}
			for i, p := range v.c.parents {
				if marks[p] == "" {
					return errors.New("missing export parent")
				}
				op := "merge"
				if i == 0 {
					op = "from"
				}
				fmt.Fprintln(w, op, marks[p])
			}
			fmt.Fprintln(w, "deleteall")
			for _, p := range keys(files) {
				item := files[p]
				ref := marks[item.id]
				if item.mode == 0160000 || o.has("--no-data") {
					ref = item.id
				}
				fmt.Fprintf(w, "M %06o %s %s\n", item.mode, ref, r.machinePath(p, false))
			}
			fmt.Fprintln(w)
		}
	}
	for _, name := range names {
		id := selected[name]
		if mark := marks[id]; mark != "" {
			fmt.Fprintf(w, "reset %s\nfrom %s\n\n", name, mark)
			continue
		}
		obj, e := r.read(id)
		if e != nil {
			return e
		}
		if obj.kind != "tag" || !strings.HasPrefix(name, tagsPrefix) {
			return errors.New("unsupported non-commit ref")
		}
		target := marks[field(obj.data, "object")]
		if target == "" {
			return errors.New("unsupported nested tag")
		}
		_, msg, _ := bytes.Cut(obj.data, []byte("\n\n"))
		if _, _, e := splitSigned(msg); e == nil && o["--signed-tags"] != "verbatim" {
			return errors.New("use --signed-tags=verbatim for signed tags")
		}
		fmt.Fprintf(w, "tag %s\nfrom %s\ntagger %s\n", strings.TrimPrefix(name, tagsPrefix), target, headerField(obj.data, "tagger"))
		if e = data(msg); e != nil {
			return e
		}
	}
	if o.has("--use-done-feature") {
		fmt.Fprintln(w, "done")
	}
	return w.Flush()
}

type fastStream struct {
	r           *repo
	rd          *bufio.Reader
	pending     string
	marks, refs map[string]string
	requireDone bool
}

func (s *fastStream) line() (string, error) {
	if s.pending != "" {
		v := s.pending
		s.pending = ""
		return v, nil
	}
	for {
		b, e := s.rd.ReadSlice('\n')
		if e != nil {
			if e == io.EOF && len(b) > 0 {
				return "", io.ErrUnexpectedEOF
			}
			return "", e
		}
		if bytes.IndexByte(b, 0) >= 0 {
			return "", errors.New("invalid command")
		}
		if b[0] != '#' {
			return string(b[:len(b)-1]), nil
		}
	}
}
func (s *fastStream) data(v string) ([]byte, error) {
	if delim, ok := strings.CutPrefix(v, "<<"); ok {
		var out bytes.Buffer
		for {
			line, e := s.rd.ReadString('\n')
			if e != nil {
				return nil, e
			}
			if line == delim+"\n" {
				return out.Bytes(), nil
			}
			if out.Len()+len(line) > maxObject {
				return nil, errors.New("oversized data")
			}
			out.WriteString(line)
		}
	}
	n, e := strconv.Atoi(v)
	if e != nil || n < 0 || n > maxObject {
		return nil, errors.New("invalid data length")
	}
	var b bytes.Buffer
	if _, e = io.CopyN(&b, s.rd, int64(n)); e != nil {
		return nil, e
	}
	if next, _ := s.rd.Peek(1); len(next) > 0 && next[0] == '\n' {
		_, _ = s.rd.ReadByte()
	}
	return b.Bytes(), nil
}
func (s *fastStream) resolve(v string) (string, error) {
	if id := s.marks[v]; id != "" {
		return id, nil
	}
	if id := s.refs[v]; id != "" {
		return id, nil
	}
	return s.r.resolve(v)
}
func importPath(p string) (string, error) {
	if strings.HasPrefix(p, "\"") {
		q, e := strconv.Unquote(p)
		if e != nil {
			return "", e
		}
		p = q
	}
	return p, safeName(p)
}
func splitImportPaths(v string) (string, string, error) {
	i := strings.IndexByte(v, ' ')
	if strings.HasPrefix(v, "\"") {
		i = -1
		for k := 1; k < len(v); k++ {
			if v[k] == '\\' {
				k++
				continue
			}
			if v[k] == '"' {
				i = k + 1
				break
			}
		}
	}
	if i <= 0 || i >= len(v) || v[i] != ' ' {
		return "", "", errors.New("invalid path pair")
	}
	src, e := importPath(v[:i])
	if e != nil {
		return "", "", e
	}
	dst, e := importPath(v[i+1:])
	return src, dst, e
}
func (s *fastStream) block(kind, name string) error {
	r := s.r
	ref := name
	if kind == "tag" {
		ref = tagsPrefix + name
	}
	if kind != "blob" && (ref == "HEAD" || validRef(ref) != nil) {
		return errors.New("invalid import ref")
	}
	var author, who, mark string
	var msg []byte
	var parents []string
	var files snapshot
	dataSeen := false
	for {
		line, e := s.line()
		if e == io.EOF || e == nil && line == "" {
			break
		}
		if e != nil {
			return e
		}
		cmd, v, _ := strings.Cut(line, " ")
		if slices.Contains([]string{"blob", "commit", "tag", "reset", "done", "progress", "checkpoint"}, cmd) {
			s.pending = line
			break
		}
		if cmd == "M" || cmd == "D" || cmd == "C" || cmd == "R" || cmd == "deleteall" {
			if kind != "commit" || !dataSeen {
				return errors.New("file directive outside commit")
			}
			if files == nil {
				if len(parents) == 0 && s.refs[ref] != "" {
					parents = append(parents, s.refs[ref])
				}
				if len(parents) == 0 || cmd == "deleteall" {
					files = snapshot{}
				} else {
					files, e = r.files(parents[0])
					if e != nil {
						return e
					}
				}
			}
		}
		switch cmd {
		case "original-oid":
			continue
		case "mark":
			n, e := strconv.Atoi(strings.TrimPrefix(v, ":"))
			if !strings.HasPrefix(v, ":") || e != nil || n < 1 || s.marks[v] != "" || mark != "" {
				return errors.New("invalid mark")
			}
			mark = v
		case "author":
			author = v
		case "tagger", "committer":
			who = v
		case "data":
			if dataSeen {
				return errors.New("duplicate data")
			}
			msg, e = s.data(v)
			if e != nil {
				return e
			}
			dataSeen = true
		case "from", "merge":
			if files != nil || cmd == "from" && len(parents) != 0 {
				return errors.New("invalid parent order")
			}
			if kind == "reset" && v == r.zero() {
				continue
			}
			id, e := s.resolve(v)
			if e != nil {
				return e
			}
			if kind == "commit" {
				id, e = r.peel(id, "commit")
				if e != nil {
					return e
				}
			}
			parents = append(parents, id)
		case "deleteall":
			files = snapshot{}
		case "M":
			raw, rest, _ := strings.Cut(v, " ")
			mode, e := strconv.ParseUint(raw, 8, 32)
			if e != nil {
				return e
			}
			if mode == 0644 || mode == 0755 {
				mode += 0100000
			}
			arg, p, _ := strings.Cut(rest, " ")
			p, e = importPath(p)
			if e != nil {
				return e
			}
			var id string
			if arg == "inline" {
				line, e := s.line()
				if e != nil {
					return e
				}
				n, ok := strings.CutPrefix(line, "data ")
				if !ok {
					return errors.New("expected inline data")
				}
				b, e := s.data(n)
				if e != nil {
					return e
				}
				id, e = r.put(object{"blob", b})
				if e != nil {
					return e
				}
			} else if mode == 0160000 && r.validID(arg) {
				id = arg
			} else {
				id, e = s.resolve(arg)
				if e != nil {
					return e
				}
			}
			item := entry{uint32(mode), id}
			if e = r.checkEntry(item); e != nil {
				return e
			}
			files[p] = item
		case "D":
			p, e := importPath(v)
			if e != nil {
				return e
			}
			for k := range files {
				if k == p || strings.HasPrefix(k, p+"/") {
					delete(files, k)
				}
			}
		case "C", "R":
			from, to, e := splitImportPaths(v)
			if e != nil {
				return e
			}
			if files[from].id == "" {
				return errors.New("missing copy source")
			}
			files[to] = files[from]
			if cmd == "R" {
				delete(files, from)
			}
		default:
			return fmt.Errorf("unsupported fast-import directive %q", cmd)
		}
		if kind == "blob" && dataSeen || kind == "tag" && dataSeen || kind == "reset" && cmd == "from" {
			break
		}
	}
	if !dataSeen && kind != "reset" {
		return errors.New("missing object data")
	}
	var id string
	var e error
	switch kind {
	case "blob":
		id, e = r.put(object{"blob", msg})
	case "reset":
		if len(parents) > 1 {
			return errors.New("invalid reset")
		}
		if len(parents) == 1 {
			id = parents[0]
		}
	case "tag":
		if len(parents) != 1 || who == "" {
			return errors.New("missing tag target or tagger")
		}
		obj, e := r.read(parents[0])
		if e != nil {
			return e
		}
		header := fmt.Sprintf("object %s\ntype %s\ntag %s\ntagger %s\n\n", parents[0], obj.kind, name, who)
		id, e = r.put(object{"tag", append([]byte(header), msg...)})
		if e != nil {
			return e
		}
	case "commit":
		if who == "" || !strings.Contains(who, "> ") {
			return errors.New("missing committer")
		}
		if author == "" {
			author = who
		}
		if files == nil {
			if len(parents) == 0 && s.refs[ref] != "" {
				parents = append(parents, s.refs[ref])
			}
			if len(parents) > 0 {
				files, e = r.files(parents[0])
				if e != nil {
					return e
				}
			}
		}
		if e = r.checkSnapshot(files); e != nil {
			return e
		}
		tree, e := r.writeTree(files)
		if e != nil {
			return e
		}
		var b bytes.Buffer
		fmt.Fprintln(&b, "tree", tree)
		for _, p := range parents {
			fmt.Fprintln(&b, "parent", p)
		}
		fmt.Fprintf(&b, "author %s\ncommitter %s\n\n", author, who)
		b.Write(msg)
		id, e = r.put(object{"commit", b.Bytes()})
		if e != nil {
			return e
		}
	}
	if e != nil {
		return e
	}
	if mark != "" {
		s.marks[mark] = id
	}
	if kind != "blob" {
		s.refs[ref] = id
	}
	return nil
}
func (r *repo) fastImport(o options, w io.Writer) error {
	old, e := r.refs()
	if e != nil {
		return e
	}
	s := fastStream{r: r, rd: bufio.NewReaderSize(os.Stdin, 1<<20), marks: map[string]string{}, refs: map[string]string{}, requireDone: o.has("--done")}
	for {
		line, e := s.line()
		if e == io.EOF && !s.requireDone {
			break
		}
		if e != nil {
			return e
		}
		if line == "done" {
			break
		}
		cmd, v, _ := strings.Cut(line, " ")
		switch cmd {
		case "", "checkpoint":
		case "progress":
			fmt.Fprintln(w, line)
		case "feature":
			if v != "done" {
				return fmt.Errorf("unsupported import feature %q", v)
			}
			s.requireDone = true
		case "blob", "commit", "tag", "reset":
			if e = s.block(cmd, v); e != nil {
				return e
			}
		default:
			return fmt.Errorf("unknown import command %q", cmd)
		}
	}
	return r.mutate("fast-import", func() error {
		drop := map[string]string{}
		for _, ref := range keys(s.refs) {
			id, before := s.refs[ref], old[ref]
			if id == before {
				continue
			}
			if id == "" {
				drop[ref] = before
				continue
			}
			if strings.HasPrefix(ref, headsPrefix) {
				obj, e := r.read(id)
				if e != nil || obj.kind != "commit" {
					return errors.New("invalid branch")
				}
			}
			if before != "" && !o.has("--force") {
				if ff, e := r.fastForward(before, id); e != nil || !ff {
					return errors.New("non-fast-forward import")
				}
			}
			if e = r.update(ref, before, id, "fast-import"); e != nil {
				return e
			}
		}
		return r.deleteRefs(drop)
	})
}
