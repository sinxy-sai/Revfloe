package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func (r *repo) notes(a []string, o options, w io.Writer) error {
	ref := o.get("--ref", os.Getenv("GIT_NOTES_REF"))
	if ref == "" {
		ref = r.setting("core", "notesref")
	}
	if ref == "" {
		ref = "commits"
	}
	if strings.HasPrefix(ref, "notes/") {
		ref = "refs/" + ref
	}
	if !strings.HasPrefix(ref, "refs/") {
		ref = "refs/notes/" + ref
	}
	if !strings.HasPrefix(ref, "refs/notes/") {
		return errors.New("expected notes ref")
	}
	if e := validRef(ref); e != nil {
		return e
	}
	op := "list"
	if len(a) > 0 {
		op = a[0]
		a = a[1:]
	}
	if op == "get-ref" {
		fmt.Fprintln(w, ref)
		return nil
	}
	old, e := r.ref(ref)
	if e != nil {
		return e
	}
	tree, e := r.files(old)
	if e != nil {
		return e
	}
	paths := map[string]string{}
	for p, ent := range tree {
		key := strings.ReplaceAll(p, "/", "")
		if !r.validID(key) || !regular(ent) {
			continue
		}
		if paths[key] != "" {
			return errors.New("duplicate note paths")
		}
		paths[key] = p
	}
	if op == "list" && len(a) == 0 {
		for _, id := range keys(paths) {
			fmt.Fprintln(w, tree[paths[id]].id, id)
		}
		return nil
	}
	if op == "prune" {
		if len(a) > 0 {
			return errors.New("notes prune takes no arguments")
		}
		for _, id := range keys(paths) {
			if _, err := r.readLocal(id); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if o.has("-n") || o.has("--dry-run") || o.has("-v") || o.has("--verbose") {
				fmt.Fprintln(w, id)
			}
			delete(tree, paths[id])
		}
		if o.has("-n") || o.has("--dry-run") {
			return nil
		}
	} else {
		if len(a) == 0 {
			a = []string{"HEAD"}
		}
		var source entry
		if op == "copy" {
			if len(a) != 2 {
				return errors.New("expected source and destination")
			}
			id, e := r.resolve(a[0])
			if e != nil {
				return e
			}
			source = tree[paths[id]]
			if source.id == "" {
				return errors.New("source has no note")
			}
			a = a[1:]
		}
		if len(a) > 1 && op != "remove" {
			return errors.New("too many notes arguments")
		}
		for _, rev := range a {
			id, e := r.resolve(rev)
			if e != nil {
				return e
			}
			if _, e = r.read(id); e != nil {
				return e
			}
			name := paths[id]
			existing := tree[name]
			if name == "" {
				name = id
			}
			switch op {
			case "show", "list", "remove":
				if existing.id == "" {
					if op == "remove" && o.has("--ignore-missing") {
						continue
					}
					return fmt.Errorf("no note found for %s", id)
				}
				if op == "remove" {
					delete(tree, name)
					continue
				}
				if op == "list" {
					fmt.Fprintln(w, existing.id)
					return nil
				}
				note, e := r.blobText(existing)
				if e != nil {
					return e
				}
				_, e = io.WriteString(w, note)
				return e
			case "edit", "append", "add", "copy":
				if existing.id != "" && (op == "add" || op == "copy") && !o.has("-f") && !o.has("--force") {
					return errors.New("note already exists, use --force to overwrite")
				}
				if op == "copy" {
					tree[name] = source
					continue
				}
				body := o.get("-m", o["--message"])
				prev, e := r.blobText(existing)
				if e != nil {
					return e
				}
				if file := o.get("-F", o["--file"]); file != "" {
					var b []byte
					if file == "-" {
						b, e = io.ReadAll(os.Stdin)
					} else {
						b, e = os.ReadFile(file)
					}
					if e != nil {
						return e
					}
					body = string(b)
				} else if reuse := o.get("-C", o["--reuse-message"]); reuse != "" {
					blob, e := r.resolve(reuse)
					if e != nil {
						return e
					}
					item, e := r.read(blob)
					if e != nil {
						return e
					}
					if item.kind != "blob" {
						return errors.New("expected blob")
					}
					tree[name] = entry{0100644, blob}
					continue
				} else if !o.has("-m") && !o.has("--message") {
					seed := ""
					if op == "edit" {
						seed = prev
					}
					body, e = r.editText(false, seed, false)
					if e != nil {
						return e
					}
				}
				if op == "append" && prev != "" {
					body = strings.TrimRight(prev, "\n") + "\n\n" + body
				}
				if strings.TrimSpace(body) == "" {
					return errors.New("empty note")
				}
				blob, e := r.put(object{"blob", []byte(strings.TrimRight(body, "\n") + "\n")})
				if e != nil {
					return e
				}
				tree[name] = entry{0100644, blob}
			default:
				return errors.New("unknown notes operation")
			}
		}
	}
	msg := "Notes " + op + " by Revfloe"
	next, e := r.newCommit(tree, []string{old}, msg)
	if e != nil {
		return e
	}
	return r.update(ref, old, next, msg)
}
