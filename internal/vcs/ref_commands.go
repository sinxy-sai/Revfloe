package vcs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Syntax checks are independent of filesystem restrictions. Actual writes
// also go through validRef and the repository's path checks.
func checkRefSyntax(v string, o options) bool {
	if v == "@" || v == "" || strings.Contains(v, "..") || strings.Contains(v, "@{") || strings.HasSuffix(v, ".") || !o.has("--allow-onelevel") && !strings.Contains(v, "/") {
		return false
	}
	if o.has("--refspec-pattern") {
		v = strings.Replace(v, "*", "x", 1)
	}
	if strings.ContainsAny(v, " ~^:?*[\\") {
		return false
	}
	for _, c := range []byte(v) {
		if c < 32 || c == 127 {
			return false
		}
	}
	for _, part := range strings.Split(v, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func (r *repo) symCommand(a []string, o options, w io.Writer) error {
	if len(a) < 1 || len(a) > 2 || validRef(a[0]) != nil {
		return errors.New("invalid symbolic ref")
	}
	name := a[0]
	if len(a) == 1 && !o.has("-d") && !o.has("--delete") {
		dest, e := r.symbolicTarget(name)
		if e != nil {
			return e
		}
		if dest == "" {
			return ErrNoMatch
		}
		if !o.has("--no-recurse") {
			for i := 0; ; i++ {
				if i > 16 {
					return errors.New("symbolic ref loop")
				}
				target, e := r.symbolicTarget(dest)
				if e != nil {
					return e
				}
				if target == "" {
					break
				}
				dest = target
			}
		}
		if o.has("--short") {
			dest = shortRef(dest)
		}
		fmt.Fprintln(w, dest)
		return nil
	}
	return r.mutate("symbolic-ref", func() error {
		if len(a) == 1 {
			dest, e := r.symbolicTarget(name)
			if e != nil {
				return e
			}
			if name == "HEAD" || dest == "" {
				return errors.New("cannot delete symbolic ref")
			}
			return r.setMeta(name, nil)
		}
		target := a[1]
		if target == "HEAD" || validRef(target) != nil || name == "HEAD" && !strings.HasPrefix(target, headsPrefix) {
			return errors.New("invalid symbolic target")
		}
		for p, i := target, 0; p != ""; i++ {
			if p == name || i >= 16 {
				return errors.New("symbolic ref loop")
			}
			next, e := r.symbolicTarget(p)
			if e != nil {
				return e
			}
			p = next
		}
		if name == "HEAD" {
			_, old, e := r.head()
			if e != nil {
				return e
			}
			next, e := r.ref(target)
			if e != nil {
				return e
			}
			return r.setHead(target, old, next, o.get("-m", "symbolic-ref"))
		}
		return r.setMeta(name, []byte("ref: "+target+"\n"))
	})
}

type refEdit struct {
	op, name, next, old string
	check               bool
}

func parseRefEdit(v []string) (refEdit, error) {
	var x refEdit
	if len(v) < 2 {
		return x, errors.New("expected ref command and name")
	}
	x.op, x.name = v[0], v[1]
	v = v[2:]
	switch x.op {
	case "update", "create":
		if len(v) == 0 || x.op == "create" && len(v) != 1 {
			return x, errors.New("expected new object")
		}
		x.next = v[0]
		v = v[1:]
		x.check = x.op == "create"
	case "delete", "verify":
		x.check = x.op == "verify"
	default:
		return x, errors.New("invalid update-ref command")
	}
	if len(v) > 1 {
		return x, errors.New("unexpected ref argument")
	}
	if len(v) == 1 {
		x.old = v[0]
		x.check = true
	}
	return x, validRef(x.name)
}
func (r *repo) editRefs(a []string, o options, w io.Writer) error {
	if !o.has("--stdin") && len(a) > 0 && pseudoRef(a[0]) && a[0] != "FETCH_HEAD" {
		return r.editPseudo(a, o)
	}
	if !r.tables && !o.has("--stdin") && o.has("-d") && len(a) == 1 && legacyLooseRef(a[0]) {
		return r.deleteLegacyRef(a[0])
	}
	var edits []refEdit
	if o.has("--stdin") {
		if len(a) != 0 {
			return errors.New("unexpected ref arguments")
		}
		sc := bufio.NewScanner(os.Stdin)
		if o.has("-z") {
			sc.Split(func(data []byte, atEOF bool) (int, []byte, error) {
				if p := bytes.IndexByte(data, 0); p >= 0 {
					return p + 1, data[:p], nil
				}
				if atEOF && len(data) > 0 {
					return 0, nil, io.ErrUnexpectedEOF
				}
				return 0, nil, nil
			})
		}
		state := ""
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if o.has("-z") && len(fields) == 2 {
				n := 1
				if fields[0] == "update" {
					n = 2
				}
				for i := 0; i < n; i++ {
					if !sc.Scan() {
						return io.ErrUnexpectedEOF
					}
					value := sc.Text()
					if value != "" || i == 0 && fields[0] == "update" {
						fields = append(fields, value)
					}
				}
			}
			if len(fields) == 1 {
				op := fields[0]
				switch {
				case op == "start" && state == "" && len(edits) == 0, op == "prepare" && state == "start":
					state = op
					fmt.Fprintf(w, "%s: ok\n", op)
					continue
				case op == "abort" && (state == "start" || state == "prepare"):
					fmt.Fprintln(w, "abort: ok")
					return nil
				case op == "commit" && (state == "start" || state == "prepare"):
					state = op
					continue
				}
			}
			if state == "prepare" || state == "commit" {
				return errors.New("transaction already prepared")
			}
			x, e := parseRefEdit(fields)
			if e != nil {
				return e
			}
			edits = append(edits, x)
		}
		if e := sc.Err(); e != nil {
			return e
		}
		if state != "" && state != "commit" {
			return errors.New("incomplete transaction")
		}
		if state == "commit" {
			o["commit"] = ""
		}
	} else {
		op := "update"
		if o.has("-d") {
			op = "delete"
		}
		x, e := parseRefEdit(append([]string{op}, a...))
		if e != nil {
			return e
		}
		edits = append(edits, x)
	}
	e := r.mutate("update-ref", func() error {
		drop := map[string]string{}
		seen := map[string]bool{}
		resolve := func(s string) (string, error) {
			if s == "" || s == r.zero() {
				return "", nil
			}
			return r.objectExpr(s)
		}
		for _, x := range edits {
			ref := x.name
			if !o.has("--no-deref") {
				for i := 0; ; i++ {
					if i >= 16 {
						return errors.New("symbolic ref loop")
					}
					v, e := r.symbolicTarget(ref)
					if e != nil {
						return e
					}
					if v == "" {
						break
					}
					ref = v
				}
			}
			if seen[ref] {
				return fmt.Errorf("duplicate update for %s", ref)
			}
			seen[ref] = true
			old, e := r.ref(ref)
			if e != nil {
				return e
			}
			if x.check {
				want, e := resolve(x.old)
				if e != nil {
					return e
				}
				if want != old {
					return fmt.Errorf("unexpected old value for %s", ref)
				}
			}
			if x.op == "verify" {
				if _, e = r.watch(ref, false); e != nil {
					return e
				}
				continue
			}
			next, e := resolve(x.next)
			if e != nil {
				return e
			}
			if next == "" {
				if x.op == "create" {
					return errors.New("cannot create a null ref")
				}
				if old != "" {
					drop[ref] = old
				}
				continue
			}
			obj, e := r.read(next)
			if e != nil {
				return e
			}
			if (strings.HasPrefix(ref, headsPrefix) || ref == "HEAD") && obj.kind != "commit" {
				return errors.New("branch must point at a commit")
			}
			msg := o.get("-m", "update-ref")
			if ref == "HEAD" && o.has("--no-deref") {
				e = r.setHead("HEAD", old, next, msg)
			} else if o.has("--no-deref") {
				if strings.HasPrefix(ref, headsPrefix) {
					if e = r.branchAvailable(ref); e != nil {
						return e
					}
				}
				e = r.setMeta(ref, []byte(next+"\n"))
				if e == nil {
					e = r.appendLog(ref, old, next, msg, false)
				}
			} else {
				e = r.update(ref, old, next, msg)
			}
			if e != nil {
				return e
			}
		}
		return r.deleteRefs(drop)
	})
	if e == nil && o.has("commit") {
		fmt.Fprintln(w, "commit: ok")
	}
	return e
}

func (r *repo) aheadBehind(a, b string) (int, int, error) {
	x, e := r.ancestors(a)
	if e != nil {
		return 0, 0, e
	}
	y, e := r.ancestors(b)
	if e != nil {
		return 0, 0, e
	}
	common := 0
	for id := range x {
		if _, ok := y[id]; ok {
			common++
		}
	}
	return len(x) - common, len(y) - common, nil
}

func headerField(b []byte, k string) string {
	header, _, _ := strings.Cut(string(b), "\n\n")
	for _, line := range strings.Split(header, "\n") {
		if value, ok := strings.CutPrefix(line, k+" "); ok {
			return value
		}
	}
	return ""
}
func formatRefDate(t time.Time, style string) string {
	switch style {
	case "unix":
		return fmt.Sprint(t.Unix())
	case "short":
		return t.Format(time.DateOnly)
	case "iso8601-strict", "iso-strict":
		return t.Format(time.RFC3339)
	case "iso8601", "iso":
		return t.Format("2006-01-02 15:04:05 -0700")
	case "raw":
		return fmt.Sprintf("%d %s", t.Unix(), t.Format("-0700"))
	}
	return t.Format("Mon Jan 2 15:04:05 2006 -0700")
}
func (r *repo) refAtom(name, id, head, atom string) (string, error) {
	key, mod, _ := strings.Cut(atom, ":")
	if strings.HasPrefix(key, "*") {
		next, e := r.unTag(id)
		if e != nil || next == id {
			return "", e
		}
		id = next
		key = key[1:]
	}
	var v string
	switch key {
	case "refname", "symref", "upstream", "push":
		v = name
		if key == "symref" {
			var e error
			v, e = r.symbolicTarget(name)
			if e != nil {
				return "", e
			}
		}
		if key == "upstream" || key == "push" {
			if !strings.HasPrefix(name, headsPrefix) {
				return "", nil
			}
			branch := shortRef(name)
			v, _ = r.upstreamRef(branch)
			if v == "" {
				return "", nil
			}
			switch mod {
			case "remotename":
				return r.config(branchSection(branch), "remote"), nil
			case "remoteref":
				return r.config(branchSection(branch), "merge"), nil
			case "track", "track,nobracket", "trackshort":
				other, e := r.ref(v)
				if e != nil {
					return "", e
				}
				label := "gone"
				if other != "" {
					a, b, e := r.aheadBehind(id, other)
					if e != nil {
						return "", e
					}
					if mod == "trackshort" {
						if a > 0 && b > 0 {
							return "<>", nil
						}
						if a > 0 {
							return ">", nil
						}
						if b > 0 {
							return "<", nil
						}
						return "=", nil
					}
					var bits []string
					if a > 0 {
						bits = append(bits, fmt.Sprint("ahead ", a))
					}
					if b > 0 {
						bits = append(bits, fmt.Sprint("behind ", b))
					}
					label = strings.Join(bits, ", ")
				}
				if label != "" && mod == "track" {
					label = "[" + label + "]"
				}
				return label, nil
			}
		}
		if mod == "short" {
			v = shortRef(v)
		} else if strings.HasPrefix(mod, "strip=") || strings.HasPrefix(mod, "lstrip=") {
			_, s, _ := strings.Cut(mod, "=")
			n, e := strconv.Atoi(s)
			if e != nil {
				return "", e
			}
			fields := strings.Split(v, "/")
			if n < 0 {
				n = max(0, len(fields)+n)
			}
			v = strings.Join(fields[min(n, len(fields)):], "/")
		}
		return v, nil
	case "objectname":
		if strings.HasPrefix(mod, "short") {
			n := 7
			if _, s, ok := strings.Cut(mod, "="); ok {
				n, _ = strconv.Atoi(s)
			}
			if n <= 0 {
				return "", errors.New("invalid abbreviation")
			}
			id = id[:min(n, len(id))]
		}
		return id, nil
	case "HEAD":
		if head == name {
			return "*", nil
		}
		return " ", nil
	case "worktreepath":
		if head == name && !r.bare {
			return r.root, nil
		}
		return "", nil
	case "color":
		return "", nil
	}
	obj, e := r.read(id)
	if e != nil {
		return "", e
	}
	switch key {
	case "objecttype":
		return obj.kind, nil
	case "objectsize":
		return fmt.Sprint(len(obj.data)), nil
	case "tree", "tag", "type", "object":
		return headerField(obj.data, key), nil
	}
	if obj.kind != "commit" && obj.kind != "tag" {
		return "", nil
	}
	_, message, _ := strings.Cut(string(obj.data), "\n\n")
	subject, body, _ := strings.Cut(message, "\n")
	switch key {
	case "subject":
		return subject, nil
	case "contents":
		switch mod {
		case "subject":
			return subject, nil
		case "body":
			return strings.TrimLeft(body, "\n"), nil
		case "size":
			return fmt.Sprint(len(message)), nil
		}
		return message, nil
	case "body":
		return strings.TrimLeft(body, "\n"), nil
	case "parent", "numparent":
		if obj.kind != "commit" {
			return "", nil
		}
		c, e := decodeCommit(obj)
		if e != nil {
			return "", e
		}
		if key == "parent" {
			return strings.Join(c.parents, " "), nil
		}
		return fmt.Sprint(len(c.parents)), nil
	}
	for _, role := range []string{"author", "committer", "tagger", "creator"} {
		if suffix, ok := strings.CutPrefix(key, role); ok {
			if role == "creator" {
				role = "committer"
				if obj.kind == "tag" {
					role = "tagger"
				}
			}
			s := headerField(obj.data, role)
			if s == "" {
				return "", nil
			}
			who := parseIdentity(s)
			switch suffix {
			case "":
				return s, nil
			case "name":
				return who.name, nil
			case "email":
				if mod == "trim" {
					return who.email, nil
				}
				return "<" + who.email + ">", nil
			case "date":
				return formatRefDate(who.date, mod), nil
			}
		}
	}
	return "", fmt.Errorf("unsupported ref format %q", atom)
}

var atomRE = regexp.MustCompile("%%|%[a-fA-F0-9]{2}|%\\([^)]+\\)")

func (r *repo) listRefs(cmd string, a []string, o options, w io.Writer) error {
	if cmd == "show-ref" {
		var modes []string
		for _, m := range []string{"--exists", "--exclude-existing", "--verify"} {
			if o.has(m) {
				modes = append(modes, m)
			}
		}
		if len(modes) > 1 {
			return fmt.Errorf("%s cannot be used together", strings.Join(modes, " and "))
		}
		if o.has("--exists") {
			if len(a) != 1 {
				return errors.New("expected one ref")
			}
			return r.refExists(a[0])
		}
		if o.has("--exclude-existing") {
			return r.excludeRefs(o, w)
		}
	}
	refs, e := r.refs()
	if e != nil {
		return e
	}
	head, tip, e := r.head()
	if e != nil {
		return e
	}
	show := cmd == "show-ref"
	if show && tip != "" && (o.has("--head") || o.has("--verify")) {
		refs["HEAD"] = tip
	}
	if show && o.has("--verify") {
		if len(a) == 0 {
			return ErrNoMatch
		}
		for _, v := range a {
			if pseudoRef(v) {
				refs[v], e = r.resolve(v)
				if e != nil {
					return e
				}
			}
			if refs[v] != "" {
				if _, e = r.readLocal(refs[v]); e != nil {
					return e
				}
			}
			if refs[v] == "" {
				return ErrNoMatch
			}
		}
	}
	type row struct{ name, key string }
	var rows []row
	order := o.get("--sort", "refname")
	desc := strings.HasPrefix(order, "-")
	order = strings.TrimPrefix(order, "-")
	if strings.HasSuffix(order, "date") {
		order += ":unix"
	}
	count, e := strconv.Atoi(o.get("--count", "0"))
	if e != nil || count < 0 {
		return errors.New("invalid count")
	}
	var points string
	if o.has("--points-at") {
		points, e = r.resolve(o["--points-at"])
		if e != nil {
			return e
		}
	}
	for _, name := range keys(refs) {
		id := refs[name]
		if o.has("--heads") || o.has("--branches") || o.has("--tags") {
			if !((o.has("--heads") || o.has("--branches")) && strings.HasPrefix(name, headsPrefix) || o.has("--tags") && strings.HasPrefix(name, "refs/tags/") || name == "HEAD") {
				continue
			}
		}
		match := len(a) == 0 || show && name == "HEAD" && o.has("--head")
		for _, p := range a {
			if show {
				match = match || name == p || !o.has("--verify") && strings.HasSuffix(name, "/"+p)
			} else {
				ok, _ := path.Match(p, name)
				match = match || ok || strings.HasPrefix(name, strings.TrimSuffix(p, "/")+"/")
			}
		}
		if !match {
			continue
		}
		if points != "" && id != points {
			v, e := r.unTag(id)
			if e != nil {
				return e
			}
			if v != points {
				continue
			}
		}
		for _, filter := range []string{"--contains", "--no-contains", "--merged", "--no-merged"} {
			if o.has(filter) {
				v, e := r.commitID(o[filter])
				if e != nil {
					return e
				}
				c, e := r.peel(id, "commit")
				if e != nil {
					match = false
					break
				}
				if strings.HasSuffix(filter, "merged") {
					v, c = c, v
				}
				anc, e := r.ancestors(c)
				if e != nil {
					return e
				}
				if _, ok := anc[v]; ok == strings.HasPrefix(filter, "--no-") {
					match = false
					break
				}
			}
		}
		if !match {
			continue
		}
		k, e := r.refAtom(name, id, head, order)
		if e != nil {
			return e
		}
		rows = append(rows, row{name, k})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		x, y := rows[i].key, rows[j].key
		if desc {
			x, y = y, x
		}
		if strings.HasSuffix(order, ":unix") || order == "objectsize" {
			a, _ := strconv.ParseInt(x, 10, 64)
			b, _ := strconv.ParseInt(y, 10, 64)
			return a < b
		}
		return x < y
	})
	if show && len(rows) == 0 {
		return ErrNoMatch
	}
	if o.has("-q") || o.has("--quiet") {
		return nil
	}
	format := o.get("--format", "%(objectname) %(objecttype)\t%(refname)")
	for i, row := range rows {
		if count > 0 && i >= count {
			break
		}
		name := row.name
		id := refs[name]
		if show {
			emit := func(id, name string) {
				if o.has("-s") || o.has("--hash") {
					fmt.Fprintln(w, id)
				} else {
					fmt.Fprintln(w, id, name)
				}
			}
			emit(id, name)
			if o.has("-d") || o.has("--dereference") {
				v, e := r.unTag(id)
				if e != nil {
					return e
				}
				if v != id {
					emit(v, name+"^{}")
				}
			}
			continue
		}
		var err error
		line := atomRE.ReplaceAllStringFunc(format, func(s string) string {
			if s == "%%" {
				return "%"
			}
			if s[1] != '(' {
				n, _ := strconv.ParseUint(s[1:], 16, 8)
				return string([]byte{byte(n)})
			}
			v, e := r.refAtom(name, id, head, s[2:len(s)-1])
			if e != nil {
				err = e
			}
			return v
		})
		if err != nil {
			return err
		}
		if line != "" || !o.has("--omit-empty") {
			fmt.Fprintln(w, line)
		}
	}
	return nil
}

func (r *repo) nameRev(a []string, o options, w io.Writer) error {
	refs, e := r.refs()
	if e != nil {
		return e
	}
	type item struct {
		id, name string
		depth    int
	}
	var q []item
	for _, ref := range keys(refs) {
		name := strings.TrimPrefix(ref, "refs/")
		if strings.HasPrefix(ref, headsPrefix) {
			name = shortRef(ref)
		}
		if o.has("--tags") {
			if !strings.HasPrefix(ref, "refs/tags/") {
				continue
			}
			if o.has("--name-only") {
				name = shortRef(ref)
			}
		}
		id, e := r.peel(refs[ref], "commit")
		if e == nil {
			if id != refs[ref] {
				name += "^0"
			}
			q = append(q, item{id, name, 0})
		}
	}
	names := map[string]string{}
	for i := 0; i < len(q); i++ {
		x := q[i]
		if names[x.id] != "" {
			continue
		}
		name := x.name
		if x.depth > 0 {
			name = strings.TrimSuffix(name, "^0") + "~" + strconv.Itoa(x.depth)
		}
		names[x.id] = name
		c, e := r.getCommit(x.id)
		if e != nil {
			return e
		}
		for n, p := range c.parents {
			if n == 0 {
				q = append(q, item{p, x.name, x.depth + 1})
			} else {
				q = append(q, item{p, name + "^" + strconv.Itoa(n+1), 0})
			}
		}
	}
	if o.has("--all") {
		a = keys(names)
	}
	for _, rev := range a {
		id, e := r.commitID(rev)
		if e != nil {
			return e
		}
		v := names[id]
		if v == "" {
			v = "undefined"
			if o.has("--always") {
				v = id[:7]
			} else if o.has("--no-undefined") {
				return ErrNoMatch
			}
		}
		if !o.has("--name-only") {
			fmt.Fprint(w, rev, " ")
		}
		fmt.Fprintln(w, v)
	}
	return nil
}
