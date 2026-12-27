package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (r *repo) reachable(tips []string, stop map[string]bool) ([]string, error) {
	return r.walkObjects(tips, stop, nil, true)
}

// Traversal for transfer needs tree entries and commit parents. Blob
// contents are opened only by the pack writer, or by explicit verification.
func (r *repo) walkObjects(tips []string, stop map[string]bool, target *repo, verify bool) ([]string, error) {
	type pendingObject struct {
		entry
		depth int
	}
	stack := make([]pendingObject, 0, len(tips))
	var depths map[string]int
	if r.treeLimit != nil {
		depths = map[string]int{}
	}
	push := func(e entry, depth int) {
		if r.treeLimit == nil || depth < *r.treeLimit {
			stack = append(stack, pendingObject{e, depth})
		}
	}
	for _, id := range tips {
		push(entry{id: id}, -1)
	}
	seen := map[string]bool{}
	for len(stack) > 0 {
		i := len(stack) - 1
		item := stack[i]
		stack = stack[:i]
		id := item.id
		if stop[id] || seen[id] && (depths == nil || item.mode != 040000 || depths[id] <= item.depth) {
			continue
		}
		if depths != nil {
			depths[id] = item.depth
		}
		if target != nil {
			found, err := target.hasObject(id)
			if err != nil {
				return nil, err
			}
			if found {
				continue
			}
		}
		seen[id] = true
		if !verify && (item.mode == 0100644 || item.mode == 0100755 || item.mode == 0120000) {
			continue
		}
		o, err := r.readLocal(id)
		if err != nil {
			if verify && (blobMode(item.mode) || item.mode == 040000) && r.promised(id) {
				if has, e := r.hasObject(id); e == nil && !has {
					continue
				}
			}
			return nil, err
		}
		switch o.kind {
		case "commit":
			c, err := decodeCommit(o)
			if err != nil {
				return nil, err
			}
			push(entry{mode: 040000, id: c.tree}, 0)
			if r.shallow[id] {
				continue
			}
			for _, parent := range c.parents {
				push(entry{id: parent}, -1)
			}
		case "tree":
			tree, err := r.decodeTree(o.data)
			if err != nil {
				return nil, err
			}
			for _, child := range tree {
				if child.mode != 0160000 {
					if blobMode(child.mode) && r.omit != nil {
						if *r.omit == 0 {
							continue
						}
						o, err := r.read(child.id)
						if err != nil {
							return nil, err
						}
						if int64(len(o.data)) >= *r.omit {
							continue
						}
					}
					push(child, max(0, item.depth)+1)
				}
			}
		case "tag":
			push(entry{id: field(o.data, "object")}, -1)
		case "blob":
		default:
			return nil, errors.New("unknown Git object type")
		}
	}
	return keys(seen), nil
}

// A common commit also implies its entire object graph. Stopping only
// at the commit would send every unchanged blob below a new root tree.
func (r *repo) sendObjects(tips []string, have map[string]bool) ([]string, error) {
	excluded := map[string]bool{}
	if len(have) > 0 {
		common, err := r.walkObjects(keys(have), nil, nil, false)
		if err != nil {
			return nil, err
		}
		for _, id := range common {
			excluded[id] = true
		}
	}
	return r.walkObjects(tips, excluded, nil, false)
}
func (r *repo) fastForward(old, tip string) (bool, error) {
	queue := []string{tip}
	seen := map[string]bool{}
	for i := 0; i < len(queue); i++ {
		id := queue[i]
		if id == old {
			return true, nil
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		c, err := r.getCommit(id)
		if err != nil {
			return false, err
		}
		if old == "" {
			return true, nil
		}
		queue = append(queue, c.parents...)
	}
	return false, nil
}

func transfer(source, target *repo, tips []string) error {
	ids, err := source.walkObjects(tips, nil, target, false)
	if err != nil {
		return err
	}
	return copyObjects(source, target, ids)
}

func copyObjects(source, target *repo, ids []string) error {
	if len(ids) >= 32 {
		_, err := target.storePack(source, ids, standardPack())
		return err
	}
	for _, id := range ids {
		o, err := source.read(id)
		if err != nil {
			return err
		}
		if _, err = target.put(o); err != nil {
			return err
		}
	}
	return nil
}

func remoteSection(name string) string { return "remote \"" + name + "\"" }
func branchSection(name string) string { return "branch \"" + name + "\"" }

func (r *repo) addRemote(name, location string, branches ...string) error {
	if strings.ContainsAny(name, "/\"") || validRef("refs/remotes/"+name) != nil {
		return errors.New("invalid remote name")
	}
	section := remoteSection(name)
	if r.config(section, "url") != "" {
		return fmt.Errorf("remote %s already exists", name)
	}
	loc, err := remotePath(location)
	if err != nil {
		return err
	}
	if strings.ContainsAny(loc, "#;\"") {
		return errRemote
	}
	if len(branches) == 0 {
		branches = []string{"*"}
	}
	values, err := branchMappings(name, branches)
	if err != nil {
		return err
	}
	pairs := []string{"url", loc}
	for _, v := range values {
		pairs = append(pairs, "fetch", v)
	}
	return r.appendConfig(section, pairs...)
}

func (r *repo) remotes(out io.Writer, verbose bool) error {
	names, err := r.remoteNames()
	if err != nil {
		return err
	}
	for _, name := range names {
		if verbose {
			loc := remoteDisplay(r.config(remoteSection(name), "url"))
			push := loc
			if raw := r.config(remoteSection(name), "pushurl"); raw != "" {
				push = remoteDisplay(raw)
			}
			fmt.Fprintf(out, "%s\t%s (fetch)\n%s\t%s (push)\n", name, loc, name, push)
		} else {
			fmt.Fprintln(out, name)
		}
	}
	return nil
}

func (r *repo) upstream(branch, remote string) error {
	if strings.ContainsAny(branch+remote, "\"[]\r\n") {
		return errors.New("unsupported branch settings")
	}
	section := branchSection(branch)
	if r.config(section, "remote") == remote && r.config(section, "merge") == "refs/heads/"+branch {
		return nil
	}
	return r.appendConfig(section, "remote", remote, "merge", "refs/heads/"+branch)
}

func (r *repo) location(remote string) (string, error) {
	return r.remoteLocation(remote, false)
}

func (r *repo) remoteLocation(remote string, push bool) (string, error) {
	loc := r.config(remoteSection(remote), "url")
	if loc == "" {
		if strings.ContainsAny(remote, "@:/\\") {
			return "", errors.New("expected a configured remote name")
		}
		return "", fmt.Errorf("unknown remote: %s", remote)
	}
	if push {
		if target := r.pushURL; target != "" {
			loc = target
		} else if target := r.config(remoteSection(remote), "pushurl"); target != "" {
			loc = target
		}
	}
	if _, _, scp := scpParts(loc); !scp && !strings.Contains(loc, "://") && !filepath.IsAbs(loc) {
		loc = filepath.Join(r.root, loc)
	}
	return remotePath(loc)
}

// Replace the existing URL in place: appending a second url would make
// Git and Revfloe choose different destinations. Preserve unrelated keys.
func (r *repo) setRemoteURL(name, raw string, push bool) error {
	if strings.ContainsAny(name, "/\"") || validRef("refs/remotes/"+name) != nil {
		return errors.New("invalid remote name")
	}
	section := remoteSection(name)
	if r.config(section, "url") == "" {
		return errors.New("unknown remote")
	}
	loc, err := remotePath(raw)
	if err != nil {
		return err
	}
	if strings.ContainsAny(loc, "#;\"") {
		return errRemote
	}
	field := "url"
	if push {
		field = "pushurl"
	}
	if r.config("extensions", "worktreeconfig") == "true" && configValue(r.file("config.worktree"), section, field) != "" {
		return errors.New("remote URL is set in config.worktree")
	}
	old, err := os.ReadFile(r.file("config"))
	if err != nil {
		return err
	}
	lines := strings.Split(string(old), "\n")
	match, index := false, -1
	for i, line := range lines {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "[") {
			match = s == "["+section+"]"
			continue
		}
		key, _, ok := strings.Cut(s, "=")
		if match && ok && strings.EqualFold(strings.TrimSpace(key), field) {
			if index != -1 || strings.HasSuffix(s, "\\") {
				return errors.New("cannot replace multiple or continued remote URLs")
			}
			index = i
		}
	}
	if index < 0 {
		if push {
			return r.appendConfig(section, field, loc)
		}
		return errors.New("cannot locate remote URL in config")
	}
	lines[index] = "\t" + field + " = " + loc
	return r.mutate("remote set-url", func() error {
		if err := r.expect("config", old); err != nil {
			return err
		}
		return r.setMeta("config", []byte(strings.Join(lines, "\n")))
	})
}

func cloneRepo(src, dest string, opt options, w io.Writer) error {
	if opt.has("-n") {
		opt["--no-checkout"] = ""
		delete(opt, "-n")
	}
	if opt.has("--filter") {
		if _, err := blobLimit(opt["--filter"]); err != nil {
			return err
		}
	}
	native := opt.has("--git")
	if opt.has("--single-branch") && opt.has("--no-single-branch") {
		return errors.New("conflicting branch selection")
	}
	if _, err := (&repo{}).depthOptions(opt); err != nil {
		return err
	}
	name := opt.get("-o", opt.get("--origin", "origin"))
	if !validRemoteName(name) {
		return errors.New("invalid remote name")
	}
	e, err := remoteEndpoint(src)
	if err != nil {
		return err
	}
	loc := e.location
	algorithm := opt.get("--object-format", "sha1")
	if e.scheme == "" && !isBundleFile(loc) {
		source, e := openRepo(loc, false)
		if e != nil {
			return e
		}
		algorithm = source.hashName()
		if opt.has("--object-format") && opt["--object-format"] != algorithm {
			return errors.New("object formats differ")
		}
	}
	if dest == "" {
		dest, err = e.cloneName()
		if err != nil {
			return err
		}
	}
	if items, err := os.ReadDir(dest); err == nil && len(items) > 0 {
		return fmt.Errorf("destination %s is not empty", dest)
	}
	var session *wireSession
	if e.scheme != "" {
		// Negotiate before creating the object database and reuse the same
		// authenticated connection for the first transfer.
		probe := &repo{dir: filepath.Join(dest, ".git")}
		session, err = probe.connect(e, uploadService)
		if err != nil {
			return err
		}
		defer session.abort()
		algorithm = session.algorithm()
	} else if isBundleFile(loc) {
		algorithm, err = bundleAlgorithm(loc)
		if err != nil {
			return err
		}
	}
	if opt.has("--object-format") && algorithm != opt["--object-format"] {
		return errors.New("object formats differ")
	}
	bare := opt.has("--mirror") || opt.has("--bare")
	if bare && (native || opt.has("--sparse") || opt.has("--recurse-submodules") || opt.has("--recursive") || opt.has("--single-branch") || opt.has("-b") || opt.has("--branch")) {
		return errors.New("incompatible bare clone options")
	}
	r, err := initFormat(dest, "master", bare, native, algorithm, opt.get("--ref-format", "files"))
	if err != nil {
		return err
	}
	r.bootstrap = session
	if opt.has("--bundle-uri") {
		if err = r.seedBundle(opt["--bundle-uri"]); err != nil {
			return err
		}
	} else if session != nil && session.http != nil && session.supports("bundle-uri") && r.boolean("transfer", "bundleuri", false) {
		if err = session.discoverBundles(r); err != nil {
			return err
		}
	}
	if err = r.addRemote(name, loc); err != nil {
		return err
	}
	if bare {
		mapping := "+refs/heads/*:refs/heads/*"
		if opt.has("--mirror") {
			mapping = "+refs/*:refs/*"
			if err = r.appendConfig(remoteSection(name), "mirror", "true"); err != nil {
				return err
			}
		}
		if err = r.changeSetting(remoteSection(name), "fetch", []string{mapping}, false); err != nil {
			return err
		}
		opt["--no-write-fetch-head"] = ""
		head, err := r.fetch(name, nil, opt, w)
		if err != nil {
			return err
		}
		if head != "" && head != "HEAD" {
			return r.symCommand([]string{"HEAD", headsPrefix + head}, nil, w)
		}
		return nil
	}
	if opt.has("--no-tags") {
		if err = r.appendConfig(remoteSection(name), "tagopt", "--no-tags"); err != nil {
			return err
		}
	}
	opt["clone"] = ""
	branch, err := r.fetch(name, nil, opt, w)
	if err != nil {
		return err
	}
	if opt.has("--sparse") {
		if err = r.mutate("sparse clone", func() error { return r.sparseCommand([]string{"init"}, options{"--cone": ""}, w) }); err != nil {
			return err
		}
		r.settings = nil
	}
	finishClone := func(err error) error {
		if err != nil || opt.has("--no-checkout") {
			return err
		}
		if _, now, e := r.head(); e == nil && now != "" {
			r.postHook("post-checkout", nil, nil, r.zero(), now, "1")
		}
		if opt.has("--recurse-submodules") || opt.has("--recursive") {
			return r.updateModules(nil, options{"--init": "", "--recursive": ""}, w, 0)
		}
		return nil
	}
	checkout := func(id string, finish func() error) error {
		var files snapshot
		if !opt.has("--no-checkout") {
			var e error
			files, e = r.files(id)
			if e != nil {
				return e
			}
		}
		err := r.mutate("clone", func() error {
			if opt.has("--no-checkout") {
				return finish()
			}
			return r.transition(snapshot{}, files, nil, false, finish)
		})
		return finishClone(err)
	}
	if tag := opt["clone-tag"]; tag != "" {
		id, err := r.commitID(tag)
		if err != nil {
			return err
		}
		return checkout(id, func() error { return r.setHead("HEAD", "", id, "clone: from "+name) })
	}
	ref, err := branchRef(branch)
	if err != nil {
		return err
	}
	target, err := r.ref(trackingPrefix(name) + branch)
	if err != nil {
		return err
	}
	if target == "" {
		refs, err := r.refs()
		if err != nil {
			return err
		}
		if len(refs) != 0 {
			return fmt.Errorf("remote branch %s not found; specify -b", branch)
		}
		return r.mutate("clone", func() error { return r.setHead(ref, "", "", "clone") })
	}
	return checkout(target, func() error {
		msg := "clone: from " + name
		if err := r.moveRef(ref, "", target, msg, false); err != nil {
			return err
		}
		if err := r.setHead(ref, "", target, msg); err != nil {
			return err
		}
		return r.upstream(branch, name)
	})
}
