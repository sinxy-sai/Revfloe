package vcs

import (
	"errors"
	"fmt"
	"io"
	"net/url"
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
	stack := make([]entry, 0, len(tips))
	for _, id := range tips {
		stack = append(stack, entry{id: id})
	}
	seen := map[string]bool{}
	for len(stack) > 0 {
		i := len(stack) - 1
		item := stack[i]
		stack = stack[:i]
		id := item.id
		if seen[id] || stop[id] {
			continue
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
		o, err := r.read(id)
		if err != nil {
			return nil, err
		}
		switch o.kind {
		case "commit":
			c, err := decodeCommit(o)
			if err != nil {
				return nil, err
			}
			stack = append(stack, entry{id: c.tree})
			for _, parent := range c.parents {
				stack = append(stack, entry{id: parent})
			}
		case "tree":
			tree, err := decodeTree(o.data)
			if err != nil {
				return nil, err
			}
			for _, child := range tree {
				if child.mode != 0160000 {
					stack = append(stack, child)
				}
			}
		case "tag":
			stack = append(stack, entry{id: field(o.data, "object")})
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
	if len(ids) >= 32 {
		_, err = target.storePack(source, ids, standardPack())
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

func remotePath(location string) (string, error) {
	if strings.Contains(location, "://") {
		u, err := url.Parse(location)
		if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", errors.New("invalid remote URL; do not store credentials in URLs")
		}
		switch u.Scheme {
		case "http", "https":
			return strings.TrimSuffix(location, "/"), nil
		case "file":
			if u.Host != "" && u.Host != "localhost" {
				return "", errors.New("expected a local file URL")
			}
			location = u.Path
			if len(location) > 3 && location[0] == '/' && location[2] == ':' {
				location = location[1:]
			}
		default:
			return "", errors.New("supported transports: local path, file, HTTP and HTTPS")
		}
	}
	if strings.Contains(location, "@") && strings.Contains(location, ":") {
		return "", errors.New("SSH transport not supported")
	}
	abs, err := filepath.Abs(location)
	return filepath.ToSlash(abs), err
}

func (r *repo) addRemote(name, location string) error {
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
	return r.appendConfig(section, "url", loc, "fetch", "+refs/heads/*:refs/remotes/"+name+"/*")
}

func (r *repo) remotes(out io.Writer, verbose bool) error {
	raw, err := os.ReadFile(r.file("config"))
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "[remote \"") && strings.HasSuffix(s, "\"]") {
			name := s[9 : len(s)-2]
			if seen[name] {
				continue
			}
			seen[name] = true
			if verbose {
				loc := r.config(remoteSection(name), "url")
				if u, err := url.Parse(loc); err == nil && u.User != nil {
					u.User = nil
					loc = u.String()
				}
				fmt.Fprintf(out, "%s\t%s (fetch)\n%s\t%s (push)\n", name, loc, name, loc)
			} else {
				fmt.Fprintln(out, name)
			}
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
	loc := r.config(remoteSection(remote), "url")
	if loc == "" {
		return "", fmt.Errorf("unknown remote: %s", remote)
	}
	if strings.Contains(loc, "://") {
		return remotePath(loc)
	}
	if !filepath.IsAbs(loc) {
		loc = filepath.Join(r.root, loc)
	}
	return loc, nil
}

func isHTTP(loc string) bool {
	return strings.HasPrefix(loc, "http://") || strings.HasPrefix(loc, "https://")
}

func (r *repo) fetch(remote string, w io.Writer) (string, error) {
	loc, err := r.location(remote)
	if err != nil {
		return "", err
	}
	var refs map[string]string
	var head string
	var src *repo
	if isHTTP(loc) {
		refs, head, err = advertise(loc, "git-upload-pack")
	} else {
		src, err = openRepo(loc, false)
		if err == nil {
			refs, err = src.refs()
		}
		if err == nil {
			head, _, err = src.head()
		}
	}
	if err != nil {
		return "", err
	}
	updates := map[string]string{}
	expected := map[string]string{}
	var wants []string
	for ref, oid := range refs {
		var local string
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			local = "refs/remotes/" + remote + "/" + ref[11:]
		case strings.HasPrefix(ref, "refs/tags/"):
			local = ref
		default:
			continue
		}
		if err := validRef(local); err != nil {
			return "", err
		}
		current, err := r.ref(local)
		if err != nil {
			return "", err
		}
		if current == oid {
			continue
		}
		if current != "" && strings.HasPrefix(ref, "refs/tags/") {
			continue
		}
		expected[local] = current
		updates[local] = oid
		wants = append(wants, oid)
	}
	if len(wants) > 0 {
		var fetched, report strings.Builder
		err = r.mutate("fetch", func() error {
			if src != nil {
				if err := transfer(src, r, wants); err != nil {
					return err
				}
			} else if err := r.httpFetch(loc, wants); err != nil {
				return err
			}
			if _, err := r.reachable(wants, nil); err != nil {
				return err
			}
			for _, ref := range keys(updates) {
				oid := updates[ref]
				if err := r.update(ref, expected[ref], oid, "fetch "+remote+": "+ref); err != nil {
					return err
				}
				fmt.Fprintf(&fetched, "%s\t\t%s\n", oid, ref)
				fmt.Fprintf(&report, "%s -> %s\n", oid[:7], strings.TrimPrefix(ref, "refs/remotes/"))
			}
			return r.setMeta("FETCH_HEAD", []byte(fetched.String()))
		})
		if err != nil {
			return "", err
		}
		fmt.Fprint(w, report.String())
	}
	return strings.TrimPrefix(head, "refs/heads/"), nil
}

func (r *repo) push(remote, branch string, setUpstream bool, w io.Writer) error {
	loc, err := r.location(remote)
	if err != nil {
		return err
	}
	ref, err := branchRef(branch)
	if err != nil {
		return err
	}
	tip, err := r.ref(ref)
	if err != nil {
		return err
	}
	if tip == "" {
		return fmt.Errorf("no local branch %s", branch)
	}
	var dst *repo
	common := map[string]bool{}
	var old string
	if isHTTP(loc) {
		refs, _, err := advertise(loc, "git-receive-pack")
		if err != nil {
			return err
		}
		old = refs[ref]
		// A newly created branch often shares most history with another
		// branch or tag advertised by the receiver.
		for _, id := range refs {
			if id == zeroID || common[id] {
				continue
			}
			ok, err := r.hasObject(id)
			if err != nil {
				return err
			}
			if ok {
				common[id] = true
			}
		}
	} else {
		dst, err = openRepo(loc, false)
		if err != nil {
			return err
		}
		current, _, err := dst.head()
		if err != nil {
			return err
		}
		if !dst.bare && current == ref {
			return errors.New("refusing to push to a checked-out branch")
		}
		old, err = dst.ref(ref)
		if err != nil {
			return err
		}
	}
	if tip != old {
		ok, err := r.fastForward(old, tip)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("non-fast-forward: fetch and merge before pushing")
		}
		if dst != nil {
			err = dst.mutate("receive-pack", func() error {
				if err := transfer(r, dst, []string{tip}); err != nil {
					return err
				}
				if _, err := dst.reachable([]string{tip}, nil); err != nil {
					return err
				}
				return dst.update(ref, old, tip, "push: "+branch)
			})
			if err != nil {
				return err
			}
		} else {
			ids, err := r.sendObjects([]string{tip}, common)
			if err != nil {
				return err
			}
			if err = r.httpPush(loc, ref, old, tip, ids); err != nil {
				return err
			}
		}
	}
	err = r.mutate("push", func() error {
		tracking := "refs/remotes/" + remote + "/" + branch
		current, err := r.ref(tracking)
		if err != nil {
			return err
		}
		if current != tip {
			if err = r.update(tracking, current, tip, "update by push"); err != nil {
				return err
			}
		}
		if setUpstream {
			if err = r.upstream(branch, remote); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("remote accepted push, local tracking failed: %w", err)
	}
	fmt.Fprintf(w, "%s -> %s/%s\n", tip[:7], remote, branch)
	return nil
}

func cloneRepo(src, dest, branch string, native bool, w io.Writer) error {
	loc, err := remotePath(src)
	if err != nil {
		return err
	}
	if !isHTTP(loc) {
		if _, err = openRepo(loc, false); err != nil {
			return err
		}
	}
	if dest == "" {
		dest = strings.TrimSuffix(filepath.Base(loc), ".git")
	}
	if items, err := os.ReadDir(dest); err == nil && len(items) > 0 {
		return fmt.Errorf("destination %s is not empty", dest)
	}
	r, err := initRepo(dest, "master", false, native)
	if err != nil {
		return err
	}
	if err = r.addRemote("origin", loc); err != nil {
		return err
	}
	head, err := r.fetch("origin", w)
	if err != nil {
		return err
	}
	if branch == "" {
		refs, err := r.refs()
		if err != nil {
			return err
		}
		const prefix = "refs/remotes/origin/"
		branch = head
		if refs[prefix+head] == "" {
			for _, ref := range keys(refs) {
				if strings.HasPrefix(ref, prefix) {
					branch = strings.TrimPrefix(ref, prefix)
					break
				}
			}
			if refs[prefix+"main"] != "" {
				branch = "main"
			}
		}
		if branch == "" || branch == "HEAD" {
			branch = "master"
		}
	}
	ref, err := branchRef(branch)
	if err != nil {
		return err
	}
	target, err := r.ref("refs/remotes/origin/" + branch)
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
	files, err := r.files(target)
	if err != nil {
		return err
	}
	return r.mutate("clone", func() error {
		return r.transition(snapshot{}, files, nil, false, func() error {
			msg := "clone: from origin"
			if err := r.moveRef(ref, "", target, msg, false); err != nil {
				return err
			}
			if err := r.setHead(ref, "", target, msg); err != nil {
				return err
			}
			return r.upstream(branch, "origin")
		})
	})
}
