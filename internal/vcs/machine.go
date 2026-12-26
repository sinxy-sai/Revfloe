package vcs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (r *repo) machinePath(s string, z bool) string {
	if z {
		return s
	}
	var b strings.Builder
	quote := r.boolean("core", "quotepath", false)
	for _, c := range []byte(s) {
		switch c {
		case '\t':
			b.WriteString("\\t")
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			if c < 32 || c == 127 || c > 127 && quote {
				fmt.Fprintf(&b, "\\%03o", c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	if s != b.String() {
		return "\"" + b.String() + "\""
	}
	return s
}
func (r *repo) porcelain(w io.Writer, o options, head, tip string, old, disk snapshot, idx *index, changes map[string]string, moves map[string]rename, sub map[string]string) error {
	v2 := o["--porcelain"] == "v2" || o["--porcelain"] == "2"
	z := o.has("-z")
	end := "\n"
	if z {
		end = "\x00"
	}
	if o.has("-b") || o.has("--branch") {
		branch := shortRef(head)
		if branch == "HEAD" {
			branch = "(detached)"
		}
		oid := tip
		if oid == "" {
			oid = "(initial)"
		}
		if v2 {
			fmt.Fprintf(w, "# branch.oid %s%s# branch.head %s%s", oid, end, branch, end)
		} else {
			if tip == "" {
				branch = "No commits yet on " + branch
			}
			if head == "HEAD" {
				branch = "HEAD (no branch)"
			}
			fmt.Fprint(w, "## ", branch)
		}
		if upstream, e := r.upstreamRef(""); e == nil {
			if v2 {
				fmt.Fprint(w, "# branch.upstream ", shortRef(upstream), end)
			} else {
				fmt.Fprint(w, "...", shortRef(upstream))
			}
			other, e := r.ref(upstream)
			if e != nil {
				return e
			}
			if other != "" && tip != "" {
				a, b, e := r.aheadBehind(tip, other)
				if e != nil {
					return e
				}
				if v2 {
					if !o.has("--no-ahead-behind") {
						fmt.Fprintf(w, "# branch.ab +%d -%d%s", a, b, end)
					} else if a+b > 0 {
						fmt.Fprint(w, "# branch.ab +? -?", end)
					} else {
						fmt.Fprint(w, "# branch.ab +0 -0", end)
					}
				} else {
					label, _ := r.refAtom(head, tip, head, "upstream:track")
					if label != "" {
						fmt.Fprint(w, " ", label)
					}
				}
			} else if !v2 {
				fmt.Fprint(w, " [gone]")
			}
		}
		if !v2 {
			fmt.Fprint(w, end)
		}
	}
	if o.has("--show-stash") && v2 {
		if logs, _ := r.readLog("refs/stash"); len(logs) > 0 {
			fmt.Fprintf(w, "# stash %d%s", len(logs), end)
		}
	}
	renamed := map[string]rename{}
	for _, m := range moves {
		renamed[m.to] = m
	}
	names := keys(changes)
	for group := 0; group < 4; group++ {
		for _, p := range names {
			xy := changes[p]
			list := idx.entries[p]
			conflict := len(list) > 0 && list[0].stage > 0
			kind := 0
			if conflict && v2 {
				kind = 1
			}
			if xy == "??" {
				kind = 2
			}
			if xy == "!!" {
				kind = 3
			}
			if group != kind {
				continue
			}
			path := r.machinePath(p, z)
			move := renamed[p]
			src := r.machinePath(move.from, z)
			if !v2 {
				if src != "" {
					if z {
						path += end + src
					} else {
						path = src + " -> " + path
					}
				}
				fmt.Fprint(w, xy, " ", path, end)
				continue
			}
			if kind >= 2 {
				fmt.Fprint(w, xy[:1], " ", path, end)
				continue
			}
			xy = strings.ReplaceAll(xy, " ", ".")
			sm := "N..."
			if sub[p] != "" {
				sm = sub[p]
			}
			if conflict {
				s := indexStages(list)
				fmt.Fprintf(w, "u %s %s %06o %06o %06o %06o %s %s %s %s%s", xy, sm, s[0].mode, s[1].mode, s[2].mode, disk[p].mode, r.logOID(s[0].id), r.logOID(s[1].id), r.logOID(s[2].id), path, end)
				continue
			}
			x, y := old[p], idx.normal(p)
			if y.intent {
				y = record{}
			}
			tag := "1"
			suffix := path
			if src != "" {
				tag = "2"
				x = old[move.from]
				sep := "\t"
				if z {
					sep = end
				}
				suffix = fmt.Sprintf("R%d %s%s%s", move.score, path, sep, src)
			}
			fmt.Fprintf(w, "%s %s %s %06o %06o %06o %s %s %s%s", tag, xy, sm, x.mode, y.mode, disk[p].mode, r.logOID(x.id), r.logOID(y.id), suffix, end)
		}
	}
	return nil
}
func (r *repo) batchObjects(o options, w io.Writer) error {
	in := bufio.NewReader(os.Stdin)
	sep, end := byte('\n'), "\n"
	if o.has("-z") || o.has("-Z") {
		sep = 0
	}
	if o.has("-Z") {
		end = "\x00"
	}
	for {
		line, e := in.ReadString(sep)
		if e == io.EOF && line == "" {
			return nil
		}
		if e != nil && e != io.EOF {
			return e
		}
		line = strings.TrimSuffix(line, string(sep))
		contents := o.has("--batch")
		if o.has("--batch-command") {
			if line == "flush" {
				if f, ok := w.(interface{ Flush() error }); ok {
					if e = f.Flush(); e != nil {
						return e
					}
				}
				continue
			}
			action, v, ok := strings.Cut(line, " ")
			if !ok || action != "contents" && action != "info" {
				return errors.New("invalid batch-command")
			}
			line = v
			contents = action == "contents"
		}
		format := o.get("--batch", o.get("--batch-check", o["--batch-command"]))
		if format == "" {
			format = "%(objectname) %(objecttype) %(objectsize)"
		}
		rest := ""
		if strings.Contains(format, "%(rest)") {
			line, rest, _ = strings.Cut(line, " ")
		}
		id, e := r.objectExpr(line)
		if e != nil {
			fmt.Fprint(w, line, " missing", end)
			continue
		}
		obj, e := r.read(id)
		if e != nil {
			return e
		}
		header := strings.NewReplacer("%(objectname)", id, "%(objecttype)", obj.kind, "%(objectsize)", strconv.Itoa(len(obj.data)), "%(rest)", rest, "%%", "%").Replace(format)
		if _, e = fmt.Fprint(w, header, end); e != nil {
			return e
		}
		if contents {
			if _, e = w.Write(obj.data); e != nil {
				return e
			}
			if _, e = io.WriteString(w, end); e != nil {
				return e
			}
		}
	}
}
func revParseCommand(args []string, w io.Writer) error {
	r, e := openRepo(".", true)
	if e != nil {
		return e
	}
	if e = r.loadReplacements(); e != nil {
		return e
	}
	cwd, e := canonical(".")
	if e != nil {
		return e
	}
	root := r.root
	rel, _ := filepath.Rel(root, cwd)
	prefix := ""
	if rel != "." && filepath.IsLocal(rel) {
		prefix = filepath.ToSlash(rel) + "/"
	}
	head, _, e := r.head()
	if e != nil {
		return e
	}
	quiet, verify, abbrev, symbolic, absolute := false, false, false, false, false
	n, count := 0, 0
	kind := ""
	for i := 0; i < len(args); i++ {
		token := args[i]
		key, val, _ := strings.Cut(token, "=")
		var v any
		switch key {
		case "--verify":
			verify = true
			continue
		case "--end-of-options":
			continue
		case "--quiet", "-q":
			quiet = true
			continue
		case "--abbrev-ref":
			abbrev = true
			continue
		case "--symbolic-full-name":
			symbolic = true
			continue
		case "--short":
			n = 7
			if val != "" {
				n, e = strconv.Atoi(val)
				if e != nil || n < 1 {
					return errors.New("invalid abbreviation")
				}
			}
			continue
		case "--path-format":
			absolute = val == "absolute"
			continue
		case "--show-prefix":
			v = prefix
		case "--show-cdup":
			v = strings.Repeat("../", strings.Count(prefix, "/"))
		case "--is-inside-work-tree":
			v = !r.bare && (rel == "." || prefix != "")
		case "--is-inside-git-dir":
			d, _ := filepath.Rel(r.dir, cwd)
			v = filepath.IsLocal(d)
		case "--is-bare-repository":
			v = r.bare
		case "--is-shallow-repository":
			v = len(r.shallow) > 0
		case "--show-object-format":
			v = r.hashName()
		case "--show-ref-format":
			v = r.refFormat()
		case "--show-toplevel":
			if r.bare {
				return errors.New("bare repository")
			}
			v = r.root
		case "--show-superproject-working-tree":
			if parent, e := openRepo(filepath.Dir(r.root), true); e == nil && !parent.bare {
				if idx, e := parent.readIndex(); e == nil {
					if sub, e := filepath.Rel(parent.root, r.root); e == nil && idx.normal(filepath.ToSlash(sub)).mode == 0160000 {
						fmt.Fprintln(w, parent.root)
					}
				}
			}
			continue
		case "--git-dir", "--absolute-git-dir", "--git-common-dir", "--git-path":
			p := r.dir
			if key == "--git-common-dir" {
				p = r.commonDir()
			}
			if key == "--git-path" {
				i++
				if i >= len(args) || safeName(args[i]) != nil {
					return errors.New("expected metadata path")
				}
				p = r.file(args[i])
			}
			if !absolute && key != "--absolute-git-dir" && (key != "--git-dir" || len(args) > 1) {
				if q, e := filepath.Rel(cwd, p); e == nil && (filepath.IsLocal(q) || key == "--git-path" || key == "--git-common-dir") {
					p = q
				}
			}
			v = p
		case "--revfloe-type":
			if val == "" {
				i++
				if i >= len(args) {
					return errors.New("expected object type")
				}
				val = args[i]
			}
			kind = val
			continue
		default:
			count++
			if verify && count > 1 {
				return errors.New("expected a single revision")
			}
			id, e := r.objectExpr(token)
			if e == nil && kind != "" {
				id, e = r.peel(id, kind)
			}
			if e != nil {
				if quiet {
					return ErrNoMatch
				}
				return e
			}
			if abbrev || symbolic {
				name := token
				if token == "HEAD" || token == "@" {
					name = head
				} else if strings.HasSuffix(token, "@{u}") || strings.HasSuffix(token, "@{upstream}") {
					b, _, _ := strings.Cut(token, "@{")
					name, _ = r.upstreamRef(b)
				} else if !strings.HasPrefix(token, "refs/") {
					name = ""
					for _, pre := range []string{"refs/tags/", headsPrefix, "refs/remotes/"} {
						if v, e := r.ref(pre + token); e == nil && v == id {
							name = pre + token
							break
						}
					}
					if name == "" {
						continue
					}
				}
				if abbrev {
					name = shortRef(name)
				}
				v = name
			} else {
				if n > 0 {
					id = id[:min(n, len(id))]
				}
				v = id
			}
		}
		fmt.Fprintln(w, v)
	}
	if verify && count != 1 {
		return ErrNoMatch
	}
	return nil
}
