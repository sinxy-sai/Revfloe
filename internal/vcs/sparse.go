package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
)

type sparseRule struct {
	pattern            *regexp.Regexp
	include, directory bool
}
type sparseRules []sparseRule

// Existing skip-worktree flags are authoritative. Read the checkout
// patterns for files appearing for the first time on another branch.
func (r *repo) sparseRules() (sparseRules, error) {
	if !r.boolean("core", "sparsecheckout", false) {
		return nil, nil
	}
	data, ok, err := readAttrFile(r.file("info/sparse-checkout"))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("sparse checkout enabled but info/sparse-checkout is missing")
	}
	return r.parseSparse(data)
}
func (r *repo) parseSparse(data []byte) (sparseRules, error) {
	rules := sparseRules{}
	for _, line := range strings.Split(string(data), "\n") {
		p := strings.TrimSuffix(line, "\r")
		if p == "" || p[0] == '#' {
			continue
		}
		exclude := p[0] == '!'
		if exclude {
			p = p[1:]
		}
		directory := strings.HasSuffix(p, "/")
		p = strings.TrimSuffix(p, "/")
		if p == "" {
			continue
		}
		re, err := globPattern(p, r.paths().fold)
		if err != nil {
			return nil, err
		}
		rules = append(rules, sparseRule{re, !exclude, directory})
	}
	return rules, nil
}

func (rules sparseRules) excluded(name string) bool {
	if rules == nil {
		return false
	}
	for i := len(rules) - 1; i >= 0; i-- {
		rule := rules[i]
		for p := name; p != "."; p = path.Dir(p) {
			if rule.directory && p == name {
				continue
			}
			if rule.pattern.MatchString(p) {
				return !rule.include
			}
		}
	}
	return true
}

// Cone mode includes root files and files in every ancestor of a selected directory.
func (r *repo) sparseCommand(a []string, opt options, w io.Writer) error {
	if len(a) == 0 {
		return errors.New("sparse-checkout requires a subcommand")
	}
	sub := a[0]
	a = a[1:]
	data, err := os.ReadFile(r.file("info/sparse-checkout"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	cone := r.boolean("core", "sparsecheckoutcone", true)
	if opt.has("--no-cone") {
		cone = false
	}
	if opt.has("--cone") {
		cone = true
	}
	chosen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "/") && strings.HasSuffix(line, "/") {
			chosen[strings.Trim(line, "/")] = true
		}
	}
	if sub == "list" {
		if !r.boolean("core", "sparsecheckout", false) {
			return errors.New("sparse checkout is disabled")
		}
		if !cone {
			_, err = w.Write(data)
			return err
		}
		for _, p := range keys(chosen) {
			parent := false
			for q := range chosen {
				if strings.HasPrefix(q, p+"/") {
					parent = true
					break
				}
			}
			if !parent {
				fmt.Fprintln(w, p)
			}
		}
		return nil
	}
	switch sub {
	case "init", "set", "add":
		if sub != "add" {
			chosen = map[string]bool{}
			data = nil
		}
		if opt.has("--stdin") {
			raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<24))
			if err != nil {
				return err
			}
			a = append(a, strings.Split(strings.TrimRight(string(raw), "\r\n"), "\n")...)
		}
		if cone {
			for _, n := range a {
				p := strings.TrimSuffix(strings.TrimSpace(n), "/")
				if r.validatePath(p) != nil || strings.ContainsAny(p, "*?[]!\\") {
					return fmt.Errorf("expected directory in cone mode: %q", p)
				}
				chosen[p] = true
			}
			parents := map[string]bool{}
			for p := range chosen {
				for q := path.Dir(p); q != "."; q = path.Dir(q) {
					parents[q] = true
				}
			}
			var b strings.Builder
			b.WriteString("/*\n!/*/\n")
			for _, p := range keys(parents) {
				fmt.Fprintf(&b, "/%s/\n!/%s/*/\n", p, p)
			}
			for _, p := range keys(chosen) {
				if !parents[p] {
					fmt.Fprintf(&b, "/%s/\n", p)
				}
			}
			data = []byte(b.String())
		} else {
			for _, p := range a {
				if unsafeText(p) {
					return errors.New("invalid sparse pattern")
				}
				data = append(data, p+"\n"...)
			}
		}
	case "reapply":
		if !r.boolean("core", "sparsecheckout", false) {
			return errors.New("sparse checkout is disabled")
		}
	case "disable":
		data = nil
	default:
		return errors.New("unknown sparse-checkout command")
	}
	var rules sparseRules
	if sub != "disable" {
		rules, err = r.parseSparse(data)
		if err != nil {
			return err
		}
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	files, err := idx.state()
	if err != nil {
		return err
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	before, after := snapshot{}, snapshot{}
	changed := map[string]bool{}
	for name, e := range files {
		skip := rules.excluded(name)
		old := idx.normal(name)
		if old.skip == skip && (sub != "reapply" || !skip || !exists(r.work(name))) {
			continue
		}
		if err = r.checkPath(name); err != nil {
			return err
		}
		if e.mode == 0160000 && isDir(r.work(name)) {
			continue
		}
		if exists(r.work(name)) {
			if _, err = r.watch(name, true); err != nil {
				return err
			}
			disk, err := r.disk(name, e)
			if err != nil || disk != e {
				return fmt.Errorf("sparse checkout would overwrite %s", name)
			}
			before[name] = e
		}
		if !skip {
			after[name] = e
		} else if _, wasPresent := before[name]; wasPresent {
			for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
				r.emptyDirs = append(r.emptyDirs, dir)
			}
		}
		changed[name] = true
		idx.entries[name][0].stat = [10]uint32{}
		idx.entries[name][0].skip = skip
	}
	if err = r.setMeta("info/sparse-checkout", data); err != nil {
		return err
	}
	if !r.boolean("extensions", "worktreeconfig", false) {
		if err = r.changeSetting("extensions", "worktreeConfig", []string{"true"}, false); err != nil {
			return err
		}
	}
	c, err := r.watch("config.worktree", false)
	if err != nil {
		return err
	}
	if opt.has("--sparse-index") && (!cone || opt.has("--no-sparse-index")) {
		return errors.New("sparse index requires cone mode")
	}
	idx.sparse = cone && sub != "disable" && !opt.has("--no-sparse-index") && (idx.sparse || opt.has("--sparse-index"))
	settings := fmt.Sprintf("\n[core]\n\tsparseCheckout = %t\n\tsparseCheckoutCone = %t\n[index]\n\tsparse = %t\n", sub != "disable", cone, idx.sparse)
	var previous strings.Builder
	section := ""
	for _, row := range strings.SplitAfter(string(c.After.data), "\n") {
		line := strings.ToLower(strings.TrimSpace(row))
		if strings.HasPrefix(line, "[") {
			section = line
		}
		field, _, _ := strings.Cut(line, "=")
		k := strings.TrimSpace(field)
		if section == "[core]" && (k == "sparsecheckout" || k == "sparsecheckoutcone") || section == "[index]" && k == "sparse" {
			continue
		}
		previous.WriteString(row)
	}
	if err = r.setMeta("config.worktree", []byte(previous.String()+settings)); err != nil {
		return err
	}
	return r.applyFiles(before, after, files, changed, func() error { return r.saveIndex(idx) })
}
