package vcs

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (r *repo) decorations(o options) (map[string]string, error) {
	names := map[string]string{}
	refs, e := r.refs()
	if e != nil {
		return nil, e
	}
	head, tip, e := r.head()
	if e != nil {
		return nil, e
	}
	if head == "HEAD" {
		names[tip] = "HEAD"
	}
	for _, name := range keys(refs) {
		id := refs[name]
		label := shortRef(name)
		if o["--decorate"] == "full" {
			label = name
		}
		if strings.HasPrefix(name, "refs/tags/") {
			id, e = r.peel(id, "commit")
			if e != nil {
				continue
			}
			label = "tag: " + label
		}
		if head == name {
			label = "HEAD -> " + label
		}
		if prev := names[id]; prev != "" {
			if head == name || strings.HasPrefix(label, "tag:") && !strings.HasPrefix(prev, "HEAD") {
				label += ", " + prev
			} else {
				label = prev + ", " + label
			}
		}
		names[id] = label
	}
	return names, nil
}

func (v revision) pretty(o options, names map[string]string) string {
	c := v.c
	a, b := parseIdentity(c.author), parseIdentity(c.committer)
	dec, full := "", names[v.id]
	if full != "" {
		dec = " (" + full + ")"
	}
	visible := ""
	if o.has("--decorate") && !o.has("--no-decorate") {
		visible = dec
	}
	format := o.get("--format", o["--pretty"])
	subject, body, _ := strings.Cut(c.message, "\n")
	id := v.id
	if o.has("--oneline") && !o.has("--no-abbrev-commit") || o.has("--abbrev-commit") {
		id = id[:7]
	}
	parents := slices.Clone(c.parents)
	for i, p := range parents {
		parents[i] = p[:7]
	}
	if o.has("--parents") && len(parents) > 0 {
		if len(id) == len(v.id) {
			id += " " + strings.Join(c.parents, " ")
		} else {
			id += " " + strings.Join(parents, " ")
		}
	}
	switch {
	case format == "raw":
		var raw strings.Builder
		fmt.Fprintf(&raw, "%scommit %s%s\ntree %s\n", v.side, id, visible, c.tree)
		for _, p := range c.parents {
			fmt.Fprintln(&raw, "parent", p)
		}
		fmt.Fprintf(&raw, "author %s\ncommitter %s\n\n", c.author, c.committer)
		if c.message != "" {
			raw.WriteString("    " + strings.ReplaceAll(strings.TrimRight(c.message, "\n"), "\n", "\n    "))
		}
		return raw.String()
	case format == "oneline" || o.has("--oneline") && format == "":
		return v.side + id + visible + " " + subject
	case format == "medium" || format == "" && !o.has("--format"):
		s := v.side + "commit " + id + visible + "\n"
		if len(parents) > 1 {
			s += "Merge: " + strings.Join(parents, " ") + "\n"
		}
		return s + fmt.Sprintf("Author: %s <%s>\nDate:   %s\n\n    %s", a.name, a.email, a.date.Format("Mon Jan 2 15:04:05 2006 -0700"), strings.ReplaceAll(strings.TrimRight(c.message, "\n"), "\n", "\n    "))
	}
	format = strings.TrimPrefix(strings.TrimPrefix(format, "tformat:"), "format:")
	return v.side + strings.NewReplacer("%%", "%", "%n", "\n", "%x00", "\x00", "%x09", "\t", "%x20", " ", "%H", v.id, "%h", v.id[:7], "%T", c.tree, "%t", c.tree[:7], "%P", strings.Join(c.parents, " "), "%p", strings.Join(parents, " "), "%s", subject, "%b", strings.TrimLeft(body, "\n"), "%B", c.message, "%D", full, "%d", dec, "%an", a.name, "%ae", a.email, "%cn", b.name, "%ce", b.email, "%at", fmt.Sprint(a.date.Unix()), "%ct", fmt.Sprint(v.stamp), "%as", a.date.Format(time.DateOnly), "%cs", b.date.Format(time.DateOnly), "%ad", a.date.Format("Mon Jan 2 15:04:05 2006 -0700"), "%aI", a.date.Format(time.RFC3339), "%cI", b.date.Format(time.RFC3339), "%ai", a.date.Format("2006-01-02 15:04:05 -0700"), "%ci", b.date.Format("2006-01-02 15:04:05 -0700")).Replace(format)
}

type graphLanes []string

func (g *graphLanes) draw(v revision, o options) (string, string, string) {
	if !o.has("--graph") {
		return "", "", ""
	}
	i := slices.Index(*g, v.id)
	if i < 0 {
		i = len(*g)
		*g = append(*g, v.id)
	}
	mark := strings.Repeat("| ", i) + "* " + strings.Repeat("| ", len(*g)-i-1)
	edges := ""
	*g = slices.Delete(*g, i, i+1)
	pos := i
	for _, p := range walkParents(v.c, o) {
		if other := slices.Index(*g, p); other >= 0 {
			edges = strings.Repeat("| ", min(i, other)) + "|/ " + strings.Repeat("| ", max(0, len(*g)-max(i, other)))
			continue
		}
		*g = slices.Insert(*g, pos, p)
		pos++
	}
	if pos-i > 1 {
		edges = strings.Repeat("| ", i) + "|" + strings.Repeat("\\ ", pos-i-1) + strings.Repeat("| ", len(*g)-pos)
	}
	return mark, strings.Repeat("| ", len(*g)), edges
}

func (r *repo) listTreeObjects(id, prefix string, seen map[string]bool, w io.Writer) error {
	if seen[id] {
		return nil
	}
	seen[id] = true
	fmt.Fprintln(w, id, prefix)
	obj, e := r.read(id)
	if e != nil {
		return e
	}
	tree, e := r.decodeTree(obj.data)
	if e != nil {
		return e
	}
	if prefix != "" {
		prefix += "/"
	}
	for _, p := range treeOrder(tree) {
		x := tree[p]
		if seen[x.id] || x.mode == 0160000 {
			continue
		}
		if x.mode == 040000 {
			if e = r.listTreeObjects(x.id, prefix+p, seen, w); e != nil {
				return e
			}
		} else {
			seen[x.id] = true
			fmt.Fprintln(w, x.id, prefix+p)
		}
	}
	return nil
}
func (r *repo) historyCommand(cmd string, args []string, o options, w io.Writer) error {
	if cmd == "rev-list" && len(args) == 0 && !o.has("--all") && !o.has("--branches") && !o.has("--tags") && !o.has("--remotes") {
		return errors.New("specify revisions or --all")
	}
	if !o.has("--") && cmd == "log" {
		for i, arg := range args {
			if arg == "--not" || strings.HasPrefix(arg, "^") || strings.Contains(arg, "..") {
				continue
			}
			if _, e := r.resolve(arg); e != nil && exists(arg) {
				o["--"] = fmt.Sprint(i)
				break
			}
		}
	}
	if cmd == "rev-list" && (o.has("--use-bitmap-index") || o.has("--test-bitmap") || o.has("--count") && o.has("--objects")) {
		if ok, e := r.bitmapHistory(args, o, w); ok {
			return e
		}
		delete(o, "--use-bitmap-index")
	}
	if cmd == "rev-list" && o.has("--count") && len(o) == 1 && len(args) == 1 && !strings.Contains(args[0], "..") && !strings.HasPrefix(args[0], "^") {
		id, e := r.commitID(args[0])
		if e != nil {
			return e
		}
		set, e := r.ancestors(id)
		if e != nil {
			return e
		}
		fmt.Fprintln(w, len(set))
		return nil
	}
	vs, e := r.walkHistory(args, o)
	if e != nil {
		return e
	}
	if o.has("--count") {
		if o.has("--left-right") {
			left, same := 0, 0
			for _, v := range vs {
				if v.side == "=" {
					same++
				}
				if v.side == "<" {
					left++
				}
			}
			fmt.Fprintf(w, "%d\t%d", left, len(vs)-left-same)
			if o.has("--cherry-mark") {
				fmt.Fprint(w, "\t", same)
			}
			fmt.Fprintln(w)
		} else {
			fmt.Fprintln(w, len(vs))
		}
		return nil
	}
	var names map[string]string
	if o.has("--decorate") || strings.ContainsAny(o["--format"]+o["--pretty"], "dD") {
		names, e = r.decorations(o)
		if e != nil {
			return e
		}
	}
	var g graphLanes
	for i, v := range vs {
		if o.has("--show-signature") {
			if e := r.verifyObject("commit", v.id, nil, w); e != nil && e.Error() != "unsigned commit" {
				fmt.Fprintln(w, e)
			}
		}
		if cmd == "rev-list" {
			if o.has("--format") || o.has("--pretty") {
				fmt.Fprint(w, "commit ")
			}
			if o.has("--timestamp") {
				fmt.Fprint(w, v.stamp, " ")
			}
			fmt.Fprint(w, v.side+v.id)
			if o.has("--parents") {
				for _, p := range v.c.parents {
					fmt.Fprint(w, " "+p)
				}
			}
			fmt.Fprintln(w)
			if o.has("--format") || o.has("--pretty") {
				fmt.Fprintln(w, v.pretty(o, names))
			}
			continue
		}
		if i > 0 && !o.has("--oneline") && !o.has("--pretty") && !o.has("--format") {
			fmt.Fprintln(w)
		}
		first, more, edges := g.draw(v, o)
		line := v.pretty(o, names)
		if line != "" {
			end := "\n"
			if o.has("-z") {
				end = "\x00"
			}
			if i == len(vs)-1 && strings.HasPrefix(o.get("--format", o["--pretty"]), "format:") {
				end = ""
			}
			fmt.Fprint(w, first+strings.ReplaceAll(line, "\n", "\n"+more), end)
		}
		if edges != "" {
			fmt.Fprintln(w, edges)
		}
		if !o.has("-s") && !o.has("--no-patch") && (cmd == "show" || o.has("-p") || o.has("--patch") || o.has("--stat") || o.has("--numstat") || o.has("--shortstat") || o.has("--name-status") || o.has("--name-only")) {
			a, e := r.files(firstParent(v.c))
			if e != nil {
				return e
			}
			b, e := r.files(v.c.tree)
			if e != nil {
				return e
			}
			if line != "" && !o.has("--oneline") {
				fmt.Fprintln(w)
			}
			if e = r.diffTrees(w, o, a, b, nil, nil, v.paths...); e != nil {
				return e
			}
		}
	}
	if o.has("--objects") {
		if o.has("--") {
			i, _ := strconv.Atoi(o["--"])
			args = args[:i]
		}
		_, omit, _, e := r.revSet(args, o)
		if e != nil {
			return e
		}
		seen := map[string]bool{}
		if len(omit) > 0 {
			for _, id := range omit {
				if e = r.excludeTrees(id, seen); e != nil {
					return e
				}
			}
		}
		for _, v := range vs {
			if e = r.listTreeObjects(v.c.tree, "", seen, w); e != nil {
				return e
			}
		}
	}
	return nil
}
func (r *repo) excludeTrees(id string, seen map[string]bool) error {
	set, e := r.ancestors(id)
	if e != nil {
		return e
	}
	for x := range set {
		c, e := r.getCommit(x)
		if e != nil {
			return e
		}
		if e = r.listTreeObjects(c.tree, "", seen, io.Discard); e != nil {
			return e
		}
	}
	return nil
}
