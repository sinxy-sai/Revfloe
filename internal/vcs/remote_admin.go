package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func sparseOnlyConfig(file string) bool {
	b, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, _, _ := strings.Cut(line, "=")
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "", "[core]", "[index]", "sparsecheckout", "sparsecheckoutcone", "sparse":
		default:
			return false
		}
	}
	return true
}
func validRemoteName(name string) bool {
	return name != "" && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, "/\"#;]") && !unsafeText(name) && validRef(remotesPrefix+name) == nil
}
func (r *repo) remoteNames() ([]string, error) {
	raw, err := os.ReadFile(r.file("config"))
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "[remote \"") && strings.HasSuffix(s, "\"]") && len(s) > 11 {
			name := s[9 : len(s)-2]
			if !validRemoteName(name) {
				return nil, errors.New("invalid remote section")
			}
			names[name] = true
		}
	}
	return keys(names), nil
}

// Rewrite the watched image, so multiple edits in the same transaction
// compose instead of overwriting each other. Leave unrelated rows intact.
func (r *repo) editConfig(edit func(section, key, value, line string) string, tail string) error {
	if r.boolean("extensions", "worktreeconfig", false) && exists(r.file("config.worktree")) && !sparseOnlyConfig(r.file("config.worktree")) {
		return errors.New("cannot rewrite split worktree configuration")
	}
	c, err := r.watch("config", false)
	if err != nil {
		return err
	}
	var next strings.Builder
	section := ""
	for _, row := range strings.SplitAfter(string(c.After.data), "\n") {
		line := strings.TrimSpace(row)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			next.WriteString(edit(section, "", "", row))
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		next.WriteString(edit(section, strings.ToLower(strings.TrimSpace(k)), strings.Trim(strings.TrimSpace(v), "\""), row))
	}
	if tail != "" {
		next.WriteString("\n" + tail)
	}
	return r.setMeta("config", []byte(next.String()))
}
func (r *repo) changeSetting(section, field string, values []string, add bool) error {
	var extra strings.Builder
	if len(values) > 0 {
		fmt.Fprintf(&extra, "[%s]\n", section)
	}
	for _, v := range values {
		if strings.ContainsAny(v, "\r\n\x00\"#;\\") || v == "" {
			return errors.New("invalid configuration value")
		}
		fmt.Fprintf(&extra, "\t%s = %s\n", field, v)
	}
	return r.mutate("config", func() error {
		return r.editConfig(func(s, k, v, row string) string {
			if !add && s == section && k == field {
				return ""
			}
			return row
		}, extra.String())
	})
}

func branchMappings(name string, branches []string) ([]string, error) {
	if len(branches) == 0 {
		return nil, errors.New("specify at least one branch or *")
	}
	var values []string
	for _, branch := range branches {
		if branch == "" || branch == "HEAD" || !refPattern(headsPrefix+branch) || strings.ContainsAny(branch, "#;\"") {
			return nil, errors.New("invalid branch pattern")
		}
		values = append(values, "+"+headsPrefix+branch+":"+trackingPrefix(name)+branch)
	}
	return values, nil
}

func (r *repo) setBranches(name string, branches []string, add bool) error {
	if !validRemoteName(name) || r.config(remoteSection(name), "url") == "" {
		return errors.New("unknown remote")
	}
	values, err := branchMappings(name, branches)
	if err != nil {
		return err
	}
	return r.changeSetting(remoteSection(name), "fetch", values, add)
}

func (r *repo) setRemoteHead(name, target string) error {
	prefix := trackingPrefix(name)
	ref := prefix + "HEAD"
	if target != "" && (!strings.HasPrefix(target, prefix) || target == ref || validRef(target) != nil) {
		return errors.New("invalid remote HEAD")
	}
	c, err := r.watch(ref, false)
	if err != nil {
		return err
	}
	if c.Before.Hash != "" && !strings.HasPrefix(string(c.Before.data), "ref: ") {
		return errors.New("remote HEAD is not a symbolic ref")
	}
	if target == "" {
		if err = r.setMeta("logs/"+ref, nil); err != nil {
			return err
		}
		return r.setMeta(ref, nil)
	}
	return r.setMeta(ref, []byte("ref: "+target+"\n"))
}

func (r *repo) remoteHead(name, branch string, auto, remove bool) error {
	if auto {
		a, err := r.advertiseRemote(name, false)
		if err != nil {
			return err
		}
		defer a.close()
		if err = a.finish(); err != nil {
			return err
		}
		if !strings.HasPrefix(a.head, headsPrefix) {
			return errors.New("remote HEAD is not a branch")
		}
		branch = strings.TrimPrefix(a.head, headsPrefix)
	}
	return r.mutate("remote set-head", func() error {
		if remove {
			return r.setRemoteHead(name, "")
		}
		target := trackingPrefix(name) + branch
		id, err := r.ref(target)
		if err != nil {
			return err
		}
		if id == "" {
			return errors.New("remote branch is not tracked, fetch first")
		}
		if err = r.expectRef(target, id); err != nil {
			return err
		}
		return r.setRemoteHead(name, target)
	})
}

// Moving a remote changes config, tracking refs (including packed values),
// symbolic HEAD and reflogs together. A custom destination outside the
// remote namespace is never removed by remote remove.
func (r *repo) changeRemote(name, next string) error {
	if next != "" && (!validRemoteName(next) || r.config(remoteSection(next), "url") != "") {
		return errors.New("invalid or existing remote")
	}
	oldPrefix, newPrefix := trackingPrefix(name), trackingPrefix(next)
	return r.mutate("remote", func() error {
		refs, err := r.refs()
		if err != nil {
			return err
		}
		deleted := map[string]string{}
		for _, ref := range keys(refs) {
			if next != "" && strings.HasPrefix(ref, newPrefix) {
				return fmt.Errorf("tracking ref already exists: %s", ref)
			}
			if !strings.HasPrefix(ref, oldPrefix) || ref == oldPrefix+"HEAD" {
				continue
			}
			if next != "" {
				dst := newPrefix + strings.TrimPrefix(ref, oldPrefix)
				if err = r.expectRef(dst, ""); err != nil {
					return err
				}
				if err = r.setMeta(dst, []byte(refs[ref]+"\n")); err != nil {
					return err
				}
				log, e := r.watch("logs/"+ref, false)
				if e != nil {
					return e
				}
				if log.Before.Hash != "" {
					if err = r.expect("logs/"+dst, nil); err != nil {
						return err
					}
					if err = r.setMeta("logs/"+dst, log.Before.data); err != nil {
						return err
					}
				}
			}
			deleted[ref] = refs[ref]
		}
		if err = r.deleteRefs(deleted); err != nil {
			return err
		}
		target, err := r.symbolicTarget(oldPrefix + "HEAD")
		if err != nil {
			return err
		}
		if target != "" {
			if next != "" {
				if !strings.HasPrefix(target, oldPrefix) {
					return errors.New("unexpected remote HEAD target")
				}
				if err = r.setRemoteHead(next, newPrefix+strings.TrimPrefix(target, oldPrefix)); err != nil {
					return err
				}
			}
			if err = r.setRemoteHead(name, ""); err != nil {
				return err
			}
		}
		return r.editConfig(func(sec, k, v, row string) string {
			if sec == remoteSection(name) {
				if next == "" {
					return ""
				}
				if strings.HasPrefix(strings.TrimSpace(row), "[") {
					return "[" + remoteSection(next) + "]\n"
				}
				if k == "fetch" {
					src, dst, ok := strings.Cut(v, ":")
					if ok && strings.HasPrefix(dst, oldPrefix) {
						return "\tfetch = " + src + ":" + newPrefix + strings.TrimPrefix(dst, oldPrefix) + "\n"
					}
				}
			}
			if strings.HasPrefix(sec, "branch \"") {
				if next == "" && k == "merge" && r.config(sec, "remote") == name {
					return ""
				}
				if (k == "remote" || k == "pushremote") && v == name {
					if next == "" {
						return ""
					}
					return "\t" + k + " = " + next + "\n"
				}
			}
			if sec == "remote" && k == "pushdefault" && v == name {
				if next == "" {
					return ""
				}
				return "\tpushDefault = " + next + "\n"
			}
			return row
		}, "")
	})
}

func (r *repo) fetchMany(names []string, opt options, out io.Writer) error {
	var err error
	if len(names) == 0 {
		names, err = r.remoteNames()
		if err != nil {
			return err
		}
	}
	var failures []error
	for i, name := range names {
		if i > 0 {
			opt["--append"] = ""
		}
		fmt.Fprintln(out, "Fetching", name)
		if _, err = r.fetch(name, nil, opt, out); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}
func (r *repo) remoteShow(name string, offline bool, w io.Writer) error {
	loc, err := r.location(name)
	if err != nil {
		return err
	}
	push, err := r.remoteLocation(name, true)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "* remote %s\n  Fetch URL: %s\n  Push URL: %s\n", name, remoteDisplay(loc), remoteDisplay(push))
	specs, err := r.fetchSpecs(name)
	if err != nil {
		return err
	}
	refs, err := r.refs()
	if err != nil {
		return err
	}
	if offline {
		for _, ref := range keys(refs) {
			if strings.HasPrefix(ref, trackingPrefix(name)) {
				fmt.Fprintln(w, "  ", ref)
			}
		}
		return nil
	}
	a, err := r.advertiseRemote(name, false)
	if err != nil {
		return err
	}
	defer a.close()
	if err = a.finish(); err != nil {
		return err
	}
	fmt.Fprintln(w, "  HEAD branch:", strings.TrimPrefix(a.head, headsPrefix))
	for _, ref := range keys(a.refs) {
		for _, s := range specs.mappings(ref) {
			state := "tracked"
			if refs[s.dst] == "" {
				state = "new"
			}
			fmt.Fprintf(w, "  %s -> %s (%s)\n", ref, s.dst, state)
		}
	}
	for _, ref := range keys(refs) {
		if specs.stale(ref, a.refs) && ref != trackingPrefix(name)+"HEAD" {
			fmt.Fprintln(w, "  stale:", ref)
		}
	}
	return nil
}

func (r *repo) remoteCommand(a []string, opt options, w io.Writer, invalid error) error {
	if len(a) == 0 {
		return r.remotes(w, opt.has("-v") || opt.has("--verbose"))
	}
	allow := func(flags string) bool {
		for flag := range opt {
			if !strings.Contains(" "+flags+" ", " "+flag+" ") {
				return false
			}
		}
		return true
	}
	op := a[0]
	if op == "update" && allow("-p --prune") {
		return r.fetchMany(a[1:], opt, w)
	}
	if op == "show" && len(a) == 1 && allow("-n") {
		return r.remotes(w, false)
	}
	if len(a) < 2 || !validRemoteName(a[1]) {
		return invalid
	}
	name := a[1]
	if op == "add" && len(a) == 3 && allow("-t --track") {
		if len(opt) > 0 {
			return r.addRemote(name, a[2], strings.Split(opt.get("-t", opt["--track"]), "\n")...)
		}
		return r.addRemote(name, a[2])
	}
	if r.config(remoteSection(name), "url") == "" {
		return errors.New("unknown remote")
	}
	switch op {
	case "show":
		if len(a) == 2 && allow("-n") {
			return r.remoteShow(name, opt.has("-n"), w)
		}
	case "set-url":
		if len(a) == 3 && opt.has("--add") && allow("--push --add") {
			field := "url"
			if opt.has("--push") {
				field = "pushurl"
			}
			loc, e := remotePath(a[2])
			if e != nil {
				return e
			}
			return r.changeSetting(remoteSection(name), field, []string{loc}, true)
		}
		if len(a) == 3 && allow("--push") {
			return r.setRemoteURL(name, a[2], opt.has("--push"))
		}
	case "get-url":
		if len(a) == 2 && opt.has("--all") && allow("--push --all") {
			urls, e := r.remoteURLs(name, opt.has("--push"))
			if e != nil {
				return e
			}
			for _, v := range urls {
				fmt.Fprintln(w, v)
			}
			return nil
		}
		if len(a) == 2 && allow("--push") {
			loc, err := r.remoteLocation(name, opt.has("--push"))
			if err == nil {
				fmt.Fprintln(w, loc)
			}
			return err
		}
	case "rename":
		if len(a) == 3 && len(opt) == 0 {
			return r.changeRemote(name, a[2])
		}
	case "remove", "rm":
		if len(a) == 2 && len(opt) == 0 {
			return r.changeRemote(name, "")
		}
	case "prune":
		if len(a) == 2 && allow("-n --dry-run") {
			opt["prune-only"] = ""
			_, err := r.fetch(name, nil, opt, w)
			return err
		}
	case "set-branches":
		if allow("--add") {
			return r.setBranches(name, a[2:], opt.has("--add"))
		}
	case "set-head":
		if len(a) == 3 && len(opt) == 0 {
			return r.remoteHead(name, a[2], false, false)
		}
		if len(a) == 2 && len(opt) == 1 && allow("-a --auto -d --delete") {
			auto := opt.has("-a") || opt.has("--auto")
			return r.remoteHead(name, "", auto, !auto)
		}
	}
	return invalid
}

func (r *repo) remoteConfig(args []string, opt options, w io.Writer, invalid error) error {
	name, field, ok := strings.Cut(strings.TrimPrefix(args[0], "remote."), ".")
	if pos := strings.LastIndex(args[0], "."); pos > len("remote.") {
		name, field, ok = args[0][len("remote."):pos], args[0][pos+1:], true
	}
	field = strings.ToLower(field)
	if !ok || !validRemoteName(name) || r.config(remoteSection(name), "url") == "" {
		return invalid
	}
	switch field {
	case "fetch", "push", "prune", "prunetags", "tagopt":
	default:
		return invalid
	}
	values, err := r.remoteValues(name, field)
	if err != nil {
		return err
	}
	if len(args) == 1 {
		if opt.has("--unset-all") && len(opt) == 1 {
			return r.changeSetting(remoteSection(name), field, nil, false)
		}
		if len(values) == 0 || opt.has("--add") {
			return invalid
		}
		if opt.has("--get-all") {
			fmt.Fprintln(w, strings.Join(values, "\n"))
		} else {
			fmt.Fprintln(w, values[len(values)-1])
		}
		return nil
	}
	if len(args) != 2 || len(opt) > 1 || len(opt) == 1 && !opt.has("--add") {
		return invalid
	}
	switch field {
	case "fetch", "push":
		if _, err = parseSpecs(args[1:], field == "push", nil); err != nil {
			return err
		}
	case "prune", "prunetags":
		if args[1] != "true" && args[1] != "false" {
			return invalid
		}
	case "tagopt":
		if args[1] != "--no-tags" && args[1] != "--tags" {
			return invalid
		}
	}
	return r.changeSetting(remoteSection(name), field, args[1:], opt.has("--add"))
}

func (r *repo) setTracking(branch, tracking string, unset bool) error {
	ref, err := branchRef(branch)
	if err != nil || strings.ContainsAny(branch, "\"[]#;") {
		return errors.New("invalid local branch")
	}
	tip, err := r.ref(ref)
	if err != nil {
		return err
	}
	if tip == "" {
		return errors.New("local branch does not exist")
	}
	if err = r.expectRef(ref, tip); err != nil {
		return err
	}
	section := branchSection(branch)
	var tail string
	if !unset {
		tracking = strings.TrimPrefix(tracking, remotesPrefix)
		name, _, ok := strings.Cut(tracking, "/")
		if !ok || !validRemoteName(name) {
			return errors.New("expected a remote-tracking branch")
		}
		target := remotesPrefix + tracking
		id, err := r.ref(target)
		if err != nil || id == "" {
			return errors.New("missing remote-tracking branch")
		}
		if err = r.expectRef(target, id); err != nil {
			return err
		}
		specs, err := r.fetchSpecs(name)
		if err != nil {
			return err
		}
		source := ""
		for _, s := range specs {
			if s.negative || s.dst == "" {
				continue
			}
			src, ok := mapPattern(target, s.dst, s.src)
			if !ok || specs.excludes(src) || !strings.HasPrefix(src, headsPrefix) {
				continue
			}
			if source != "" && source != src {
				return errors.New("ambiguous upstream mapping")
			}
			source = src
		}
		if source == "" || validRef(source) != nil || strings.ContainsAny(source, "#;\"") {
			return errors.New("no matching upstream refspec")
		}
		tail = fmt.Sprintf("[%s]\n\tremote = %s\n\tmerge = %s\n", section, name, source)
	} else if r.config(section, "remote") == "" {
		return errors.New("branch has no upstream")
	}
	return r.editConfig(func(s, k, v, row string) string {
		if s == section && (k == "remote" || k == "merge") {
			return ""
		}
		return row
	}, tail)
}

func (r *repo) dropTracking(names []string) error {
	deleted := map[string]string{}
	for _, name := range names {
		ref := remotesPrefix + name
		if !strings.Contains(name, "/") || strings.HasSuffix(name, "/HEAD") {
			return errors.New("specify remote/branch, use remote set-head -d for HEAD")
		}
		id, err := r.ref(ref)
		if err != nil {
			return err
		}
		if id == "" {
			return errors.New("unknown remote-tracking branch")
		}
		deleted[ref] = id
	}
	return r.deleteRefs(deleted)
}

func (r *repo) listTracking(w io.Writer, all bool) error {
	if all {
		if err := printRefs(r, w, headsPrefix); err != nil {
			return err
		}
	}
	refs, err := r.refs()
	if err != nil {
		return err
	}
	for _, ref := range keys(refs) {
		if !strings.HasPrefix(ref, remotesPrefix) {
			continue
		}
		label := strings.TrimPrefix(ref, remotesPrefix)
		if all {
			label = "remotes/" + label
		}
		target, err := r.symbolicTarget(ref)
		if err != nil {
			return err
		}
		if target != "" {
			label += " -> " + strings.TrimPrefix(target, remotesPrefix)
		}
		fmt.Fprintln(w, "  "+label)
	}
	return nil
}
