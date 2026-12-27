package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Import/export rewrites commits parent first. Keep original identities,
// dates, messages and parent ordering, and publish the selected tips together.
func (r *repo) migrateLFS(a []string, o options, w io.Writer) error {
	if len(a) != 1 || (a[0] != "import" && a[0] != "export" && a[0] != "info") {
		return errors.New("expected lfs migrate import, export or info")
	}
	if len(r.shallow) > 0 || r.promisor != "" || exists(r.file("MERGE_HEAD")) || exists(r.file(replayFile)) || exists(r.file(sequenceFile)) {
		return errors.New("migration requires complete history and no pending operation")
	}
	if o.has("--everything") && o.has("--include-ref") {
		return errors.New("choose one reference selection")
	}
	info := a[0] == "info" || o.has("--dry-run") || o.has("-n")
	var patterns []*regexp.Regexp
	var rules []string
	for _, p := range strings.Split(o.get("--include", "*"), ",") {
		if p == "" || strings.ContainsAny(p, " \t\r\n\\\"") || strings.HasPrefix(p, "!") || strings.HasPrefix(p, "#") || unsafeText(p) {
			return errors.New("invalid LFS path pattern")
		}
		re, e := globPattern(p, r.paths().fold)
		if e != nil {
			return e
		}
		patterns = append(patterns, re)
		if a[0] == "import" {
			rules = append(rules, p+" filter=lfs diff=lfs merge=lfs -text")
		} else {
			rules = append(rules, p+" -filter -diff -merge !text")
		}
	}
	ref, tip, e := r.head()
	if e != nil {
		return e
	}
	if tip == "" {
		return errors.New("expected commits")
	}
	selected := map[string]string{ref: tip}
	if name := o["--include-ref"]; name != "" {
		if !strings.HasPrefix(name, headsPrefix) || validRef(name) != nil {
			return errors.New("expected refs/heads/<branch>")
		}
		id, e := r.ref(name)
		if e != nil || id == "" {
			return errors.New("unknown local branch")
		}
		selected = map[string]string{name: id}
	}
	if o.has("--everything") {
		refs, e := r.refs()
		if e != nil {
			return e
		}
		for name, id := range refs {
			if strings.HasPrefix(name, headsPrefix) || strings.HasPrefix(name, "refs/tags/") {
				selected[name] = id
			}
		}
	}
	var tips []string
	targets := map[string]string{}
	for _, name := range keys(selected) {
		id, e := r.peel(selected[name], "commit")
		if e != nil {
			return e
		}
		targets[name] = id
		tips = append(tips, id)
	}
	history, e := r.walkHistory(tips, options{"--reverse": "", "--topo-order": ""})
	if e != nil {
		return e
	}
	if !info && !r.bare {
		var status strings.Builder
		if e = r.status(&status, options{"--short": "", "--untracked-files": "no"}); e != nil {
			return e
		}
		if status.Len() != 0 {
			return errors.New("commit or stash local changes before migration")
		}
	}
	rewritten := map[string]string{}
	converted := map[string]string{}
	var objects, total int64
	for _, rev := range history {
		files, e := r.files(rev.c.tree)
		if e != nil {
			return e
		}
		for p, ent := range files {
			if !regular(ent) || isAttrPath(p) {
				continue
			}
			match := false
			for _, re := range patterns {
				if re.MatchString(p) {
					match = true
					break
				}
			}
			if !match {
				continue
			}
			if id, ok := converted[ent.id]; ok {
				files[p] = entry{ent.mode, id}
				continue
			}
			obj, e := r.read(ent.id)
			if e != nil {
				return e
			}
			ptr, pointer := parseLFS(obj.data)
			if a[0] == "import" && pointer || a[0] == "export" && !pointer {
				continue
			}
			objects++
			if pointer {
				total += ptr.Size
			} else {
				total += int64(len(obj.data))
			}
			if info {
				converted[ent.id] = ent.id
				continue
			}
			var raw []byte
			if a[0] == "import" {
				raw, e = r.lfsClean(bytes.NewReader(obj.data), int64(len(obj.data)), true)
			} else {
				if ptr.Size > maxObject {
					return fmt.Errorf("export exceeds Git object limit: %s", p)
				}
				raw, e = r.lfsSmudge(obj.data, true)
				if e == nil && bytes.Equal(raw, obj.data) {
					return errors.New("LFS object unavailable for export")
				}
			}
			if e != nil {
				return e
			}
			id, e := r.put(object{"blob", raw})
			if e != nil {
				return e
			}
			converted[ent.id] = id
			files[p] = entry{ent.mode, id}
		}
		if info {
			continue
		}
		attr := files[".gitattributes"]
		if attr.id != "" && !regular(attr) {
			return errors.New("unsafe attributes file")
		}
		body, e := r.blobText(attr)
		if e != nil {
			return e
		}
		if body != "" && !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		extra := strings.Join(rules, "\n") + "\n"
		if !strings.HasSuffix(body, extra) {
			body += extra
		}
		attr.id, e = r.put(object{"blob", []byte(body)})
		if e != nil {
			return e
		}
		if attr.mode == 0 {
			attr.mode = 0100644
		}
		files[".gitattributes"] = attr
		tree, e := r.writeTree(files)
		if e != nil {
			return e
		}
		orig, e := r.read(rev.id)
		if e != nil {
			return e
		}
		headers, msg, ok := strings.Cut(string(orig.data), "\n\n")
		if !ok {
			return errors.New("malformed commit")
		}
		lines := strings.Split(headers, "\n")
		for i, l := range lines {
			key, val, _ := strings.Cut(l, " ")
			switch key {
			case "tree":
				lines[i] = "tree " + tree
			case "parent":
				if rewritten[val] == "" {
					return errors.New("missing migration parent")
				}
				lines[i] = "parent " + rewritten[val]
			case "gpgsig", "gpgsig-sha256", "mergetag":
				return errors.New("migration would invalidate a signature")
			}
		}
		rewritten[rev.id], e = r.put(object{"commit", []byte(strings.Join(lines, "\n") + "\n\n" + msg)})
		if e != nil {
			return e
		}
	}
	fmt.Fprintf(w, "%d commits, %d matching objects, %d bytes\n", len(history), objects, total)
	if info {
		return nil
	}
	return r.mutate("lfs migrate", func() error {
		publish := func() error {
			for _, name := range keys(selected) {
				old := selected[name]
				next := rewritten[targets[name]]
				if next == "" {
					return errors.New("missing migrated commit")
				}
				if old != targets[name] {
					tag, e := r.read(old)
					if e != nil {
						return e
					}
					prefix := []byte("object " + targets[name] + "\n")
					if tag.kind != "tag" || !bytes.HasPrefix(tag.data, prefix) || bytes.Contains(tag.data, []byte("-----BEGIN ")) {
						return errors.New("nested or signed tag needs manual migration")
					}
					next, e = r.put(object{"tag", append([]byte("object "+next+"\n"), tag.data[len(prefix):]...)})
					if e != nil {
						return e
					}
				}
				if next != old {
					if e := r.update(name, old, next, "lfs migrate "+a[0]); e != nil {
						return e
					}
				}
			}
			return nil
		}
		if r.bare || selected[ref] == "" {
			return publish()
		}
		current, id, e := r.head()
		if e != nil || current != ref || id != tip {
			return errors.New("HEAD changed during migration")
		}
		old, e := r.files(tip)
		if e != nil {
			return e
		}
		next, e := r.files(rewritten[tip])
		if e != nil {
			return e
		}
		return r.transition(old, next, nil, false, publish)
	})
}
