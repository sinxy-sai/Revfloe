package vcs

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type moduleSpec struct{ name, path, url, branch string }

func (m moduleSpec) section() string { return "submodule \"" + m.name + "\"" }
func gitlinkText(e entry) []byte     { return []byte("Subproject commit " + e.id + "\n") }
func (r *repo) moduleDirectory(name string) error {
	if err := r.checkPath(name); err != nil {
		return err
	}
	dir := r.work(name)
	if st, err := os.Lstat(dir); err == nil {
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe submodule path %s", name)
		}
		return nil
	}
	return mkdirDurable(dir)
}
func (r *repo) moduleRepo(name string) (*repo, error) {
	if err := r.checkPath(name); err != nil {
		return nil, err
	}
	st, err := os.Lstat(r.work(name))
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsafe submodule directory")
	}
	marker := filepath.Join(r.work(name), ".git")
	if exists(filepath.Join(r.work(name), metadata)) {
		marker = filepath.Join(r.work(name), metadata)
	}
	fi, err := os.Lstat(marker)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("uninitialized submodule")
	}
	child, err := openRepo(r.work(name), false)
	if err != nil {
		return nil, err
	}
	if child.bare || child.common != "" {
		return nil, errors.New("invalid nested repository")
	}
	if !fi.IsDir() {
		rel, e := filepath.Rel(r.file("modules"), child.dir)
		if e != nil || !filepath.IsLocal(rel) || rel == "." {
			return nil, errors.New("foreign submodule pointer")
		}
	}
	return child, nil
}
func (r *repo) moduleSpecs() (map[string]moduleSpec, error) {
	result := map[string]moduleSpec{}
	txt, err := regularText(r.work(".gitmodules"))
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	var cur moduleSpec
	seen := map[string]bool{}
	save := func() error {
		if cur.name == "" {
			return nil
		}
		if r.validatePath(cur.path) != nil || unsafeText(cur.name+cur.url+cur.path) || cur.url == "" || strings.HasPrefix(cur.url, "-") || strings.ContainsAny(cur.name+cur.path+cur.url, "\"#;\\") || seen[cur.name] || result[cur.path].path != "" {
			return fmt.Errorf("invalid submodule %q", cur.name)
		}
		seen[cur.name] = true
		result[cur.path] = cur
		return nil
	}
	for _, line := range strings.Split(txt, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			if err = save(); err != nil {
				return nil, err
			}
			cur = moduleSpec{}
			if strings.HasPrefix(line, "[submodule \"") && strings.HasSuffix(line, "\"]") {
				cur.name = line[12 : len(line)-2]
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), "\"")
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "path":
			cur.path = v
		case "url":
			cur.url = v
		case "branch":
			cur.branch = v
		}
	}
	return result, save()
}
func (r *repo) moduleURL(m moduleSpec) (string, error) {
	raw := m.url
	base, err := r.location(r.defaultRemote())
	if err != nil {
		names, e := r.remoteNames()
		if e != nil || len(names) > 0 {
			return "", errors.New("cannot determine parent remote for submodule")
		}
		base = r.root
	}
	parent, err := remoteEndpoint(base)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "../") {
		switch {
		case parent.scheme == "":
			raw = filepath.Join(parent.location, filepath.FromSlash(raw))
		case strings.Contains(base, "://"):
			u, err := url.Parse(base)
			if err != nil {
				return "", err
			}
			u.Path = path.Join(u.Path, raw)
			u.RawPath = ""
			raw = u.String()
		default:
			lhs, p, _ := scpParts(base)
			raw = lhs + ":" + path.Join(p, raw)
		}
	}
	ep, err := remoteEndpoint(raw)
	if err != nil {
		return "", err
	}
	if ep.scheme == "" && (parent.scheme != "" || strings.HasPrefix(ep.path, "//")) {
		return "", errors.New("refusing local submodule URL from network repository")
	}
	return ep.location, nil
}
func (r *repo) moduleAdd(a []string, opt options, w io.Writer) error {
	if len(a) < 1 || len(a) > 2 {
		return errors.New("submodule add [-b branch] <repository> [path]")
	}
	e, err := remoteEndpoint(a[0])
	if err != nil {
		return err
	}
	name, err := e.cloneName()
	if len(a) == 2 {
		name, err = r.relative(a[1])
	}
	if err != nil || r.checkPath(name) != nil || strings.ContainsAny(name+e.location, "#;\"\\") || unsafeText(name) || name == ".gitmodules" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "[]") {
		return errors.New("unsafe submodule name or URL")
	}
	m := moduleSpec{name, name, e.location, opt.get("-b", opt["--branch"])}
	if strings.HasPrefix(a[0], "../") || strings.HasPrefix(a[0], "./") {
		m.url = a[0]
	}
	if m.branch != "" {
		if _, err = branchRef(m.branch); err != nil || strings.ContainsAny(m.branch, "#;\"") {
			return errors.New("invalid branch")
		}
	}
	specs, err := r.moduleSpecs()
	if err != nil {
		return err
	}
	if specs[name].path != "" {
		return errors.New("submodule exists")
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	for p := range idx.entries {
		if p == name || strings.HasPrefix(p, name+"/") {
			return errors.New("submodule path already tracked")
		}
	}
	loc, err := r.moduleURL(m)
	if err != nil {
		return err
	}
	if !exists(filepath.Join(r.work(name), ".git")) && !exists(filepath.Join(r.work(name), metadata)) {
		cfg := options{"--git": ""}
		if m.branch != "" {
			cfg["-b"] = m.branch
		}
		if err = cloneRepo(loc, r.work(name), cfg, w); err != nil {
			return err
		}
	}
	child, err := r.moduleRepo(name)
	if err != nil {
		return err
	}
	_, id, err := child.head()
	if err != nil || id == "" {
		return errors.New("submodule has no commit")
	}
	return r.mutate("submodule add", func() error {
		c, err := r.watch(".gitmodules", true)
		if err != nil {
			return err
		}
		if c.Before.Mode == os.ModeSymlink {
			return errors.New("unsafe .gitmodules")
		}
		text := strings.TrimRight(string(c.Before.data), "\r\n")
		if text != "" {
			text += "\n"
		}
		text += "[" + m.section() + "]\n\tpath = " + name + "\n\turl = " + m.url + "\n"
		if m.branch != "" {
			text += "\tbranch = " + m.branch + "\n"
		}
		oid, err := r.put(object{"blob", []byte(text)})
		if err != nil {
			return err
		}
		if err = r.setWork(".gitmodules", []byte(text), 0644); err != nil {
			return err
		}
		idx.entries[".gitmodules"] = []record{{entry: entry{0100644, oid}}}
		idx.entries[name] = []record{{entry: entry{0160000, id}}}
		if err = r.changeSetting(m.section(), "url", []string{loc}, false); err != nil {
			return err
		}
		return r.saveIndex(idx)
	})
}
func (r *repo) updateModules(paths []string, opt options, w io.Writer, depth int) error {
	if depth > 16 {
		return errors.New("submodule recursion limit exceeded")
	}
	sub := opt.get("action", "update")
	specs, err := r.moduleSpecs()
	if err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	selected := map[string]bool{}
	for _, arg := range paths {
		p, err := r.relative(arg)
		if err != nil {
			return err
		}
		if specs[p].path == "" {
			return fmt.Errorf("no submodule at %s", arg)
		}
		selected[p] = true
	}
	for _, name := range keys(idx.entries) {
		if len(selected) > 0 && !selected[name] {
			continue
		}
		rec := idx.normal(name)
		if rec.stage != 0 || len(idx.entries[name]) > 1 {
			if specs[name].path != "" {
				fmt.Fprintf(w, "U%s %s\n", r.zero(), name)
			}
			continue
		}
		if rec.mode != 0160000 || rec.skip {
			continue
		}
		if err = r.checkPath(name); err != nil {
			return err
		}
		m := specs[name]
		present := exists(filepath.Join(r.work(name), ".git")) || exists(filepath.Join(r.work(name), metadata))
		var child *repo
		if present {
			child, err = r.moduleRepo(name)
			if err != nil {
				return err
			}
		}
		if sub == "status" {
			mark, tip := "-", rec.id
			if child != nil {
				_, tip, err = child.head()
				if err != nil {
					return err
				}
				mark = " "
				if tip != rec.id {
					mark = "+"
				}
			}
			fmt.Fprintf(w, "%s%s %s\n", mark, tip, name)
		} else {
			if m.name == "" {
				return fmt.Errorf("missing .gitmodules mapping for %s", name)
			}
			loc := r.config(m.section(), "url")
			if sub == "sync" || loc == "" && (opt.has("--init") || sub == "init") {
				loc, err = r.moduleURL(m)
				if err != nil {
					return err
				}
				if err = r.changeSetting(m.section(), "url", []string{loc}, false); err != nil {
					return err
				}
				if sub == "sync" && present {
					if err = child.setRemoteURL("origin", loc, false); err != nil {
						return err
					}
				}
			}
			if sub == "init" {
				continue
			}
			if sub == "update" {
				if !present {
					if loc == "" {
						return fmt.Errorf("uninitialized submodule %s, use --init", name)
					}
					if opt.has("--no-fetch") {
						return errors.New("cannot initialize with --no-fetch")
					}
					if err = r.moduleDirectory(name); err != nil {
						return err
					}
					if err = cloneRepo(loc, r.work(name), options{"--git": ""}, w); err != nil {
						return err
					}
					child, err = r.moduleRepo(name)
					if err != nil {
						return err
					}
				}
				target := rec.id
				has, err := child.hasObject(target)
				if err != nil {
					return err
				}
				if (!has || opt.has("--remote")) && !opt.has("--no-fetch") {
					if _, err = child.fetch("origin", nil, options{}, w); err != nil {
						return err
					}
				}
				if opt.has("--remote") {
					branch := m.branch
					if branch == "" {
						branch = "HEAD"
					}
					if branch == "." {
						ref, _, e := r.head()
						if e != nil {
							return e
						}
						branch = strings.TrimPrefix(ref, headsPrefix)
					}
					target, err = child.commitID("refs/remotes/origin/" + branch)
					if err != nil {
						return err
					}
				}
				ref, tip, err := child.head()
				if err != nil {
					return err
				}
				if tip != target || ref != "HEAD" {
					if err = child.mutate("submodule update", func() error { return child.switchBranch(target, "", false, true) }); err != nil {
						return err
					}
				}
				fmt.Fprintf(w, "Submodule path '%s': checked out '%s'\n", name, target)
			}
		}
		if opt.has("--recursive") && child != nil {
			if err = child.updateModules(nil, opt, w, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}
func (r *repo) moduleCommand(a []string, opt options, w io.Writer) error {
	if len(a) == 0 {
		a = []string{"status"}
	}
	switch a[0] {
	case "add":
		return r.moduleAdd(a[1:], opt, w)
	case "update", "sync", "init", "status":
		opt["action"] = a[0]
		return r.updateModules(a[1:], opt, w, 0)
	}
	return errors.New("expected submodule add, init, update, status or sync")
}
