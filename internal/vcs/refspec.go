package vcs

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	headsPrefix   = "refs/heads/"
	tagsPrefix    = "refs/tags/"
	remotesPrefix = "refs/remotes/"
)

func trackingPrefix(remote string) string { return remotesPrefix + remote + "/" }

type refspec struct {
	src, dst        string
	force, negative bool
}

type refspecs []refspec

func refPattern(name string) bool {
	return name != "" && strings.Count(name, "*") <= 1 && !unsafeText(name) && validRef(strings.Replace(name, "*", "x", 1)) == nil
}

// Resolve only exact branch/tag shorthand. A glob always names a
// namespace; it must not accidentally include HEAD or tracking refs.
func qualify(name string, refs map[string]string) (string, error) {
	if name == "" || name == "HEAD" || strings.HasPrefix(name, "refs/") {
		return name, nil
	}
	if strings.HasPrefix(name, "heads/") || strings.HasPrefix(name, "tags/") || strings.HasPrefix(name, "remotes/") {
		return "refs/" + name, nil
	}
	if refs[tagsPrefix+name] != "" {
		if refs[headsPrefix+name] != "" {
			return "", fmt.Errorf("ambiguous ref %s, supply a full name", name)
		}
		return tagsPrefix + name, nil
	}
	return headsPrefix + name, nil
}

func parseSpecs(raw []string, push bool, refs map[string]string) (refspecs, error) {
	var result refspecs
	bad := errors.New("invalid refspec")
	for _, text := range raw {
		var s refspec
		text, s.force = strings.CutPrefix(text, "+")
		text, s.negative = strings.CutPrefix(text, "^")
		left, right, colon := strings.Cut(text, ":")
		if text == "" || strings.Contains(right, ":") || strings.HasPrefix(left, "+") || s.negative && (s.force || colon || push) || left == "" && (!push || right == "") || !push && strings.HasPrefix(left, "-") {
			return nil, bad
		}
		var err error
		s.src, err = qualify(left, refs)
		if err != nil {
			return nil, err
		}
		if validOID(left) && !s.negative {
			s.src = left
		}
		if push && !colon {
			right = s.src
		}
		if push && right == "" {
			return nil, bad
		}
		if right != "" && !strings.HasPrefix(right, "refs/") && strings.HasPrefix(s.src, tagsPrefix) && !strings.HasPrefix(right, "tags/") {
			right = tagsPrefix + right
		}
		s.dst, err = qualify(right, nil)
		if err != nil {
			return nil, err
		}
		if s.src != "" && !validOID(s.src) && !refPattern(s.src) || s.dst != "" && (!refPattern(s.dst) || s.dst == "HEAD") || !s.negative && strings.Count(s.src, "*") != strings.Count(s.dst, "*") {
			return nil, bad
		}
		result = append(result, s)
	}
	return result, nil
}

func mapPattern(name, pattern, replacement string) (string, bool) {
	pre, post, glob := strings.Cut(pattern, "*")
	if !glob {
		return replacement, name == pattern
	}
	if len(name) < len(pre)+len(post) || !strings.HasPrefix(name, pre) || !strings.HasSuffix(name, post) {
		return "", false
	}
	return strings.Replace(replacement, "*", name[len(pre):len(name)-len(post)], 1), true
}
func (specs refspecs) excludes(name string) bool {
	for _, s := range specs {
		if s.negative {
			if _, ok := mapPattern(name, s.src, ""); ok {
				return true
			}
		}
	}
	return false
}
func (specs refspecs) mappings(name string) []refspec {
	if specs.excludes(name) {
		return nil
	}
	var list []refspec
	for _, s := range specs {
		if s.negative || s.dst == "" {
			continue
		}
		if dest, ok := mapPattern(name, s.src, s.dst); ok {
			list = append(list, refspec{src: name, dst: dest, force: s.force})
		}
	}
	return list
}

// Invert the destination side for pruning. A path reachable by any
// live mapping, or protected by an exclusion, must never be pruned.
func (specs refspecs) stale(local string, advertised map[string]string) bool {
	matched := false
	for _, s := range specs {
		if s.negative || s.dst == "" {
			continue
		}
		src, ok := mapPattern(local, s.dst, s.src)
		if !ok {
			continue
		}
		if specs.excludes(src) || advertised[src] != "" || validRef(src) != nil {
			return false
		}
		matched = true
	}
	return matched
}

func (r *repo) remoteValues(name, key string) ([]string, error) {
	data, err := os.ReadFile(r.file("config"))
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(configValue(r.file("config"), "extensions", "worktreeconfig"), "true") {
		extra, e := os.ReadFile(r.file("config.worktree"))
		if e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		data = append(append(data, '\n'), extra...)
	}
	var values []string
	active := false
	for _, row := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(row)
		if strings.HasPrefix(line, "[") {
			active = line == "["+remoteSection(name)+"]"
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if active && ok && strings.EqualFold(strings.TrimSpace(k), key) {
			v = strings.TrimSpace(v)
			if strings.HasSuffix(v, "\\") {
				return nil, errors.New("continued remote settings are unsupported")
			}
			if strings.HasPrefix(v, "\"") && strings.HasSuffix(v, "\"") && len(v) > 1 {
				v = v[1 : len(v)-1]
			}
			values = append(values, v)
		}
	}
	return values, nil
}
func (r *repo) fetchSpecs(name string) (refspecs, error) {
	vals, err := r.remoteValues(name, "fetch")
	if err != nil {
		return nil, err
	}
	if len(vals) == 0 {
		vals = []string{"HEAD"}
	}
	return parseSpecs(vals, false, nil)
}

func (r *repo) trackingRef(remote, src string) (string, error) {
	specs, err := r.fetchSpecs(remote)
	if err != nil {
		return "", err
	}
	for _, s := range specs.mappings(src) {
		if validRef(s.dst) == nil {
			return s.dst, nil
		}
	}
	return "", fmt.Errorf("no tracking ref configured for %s", src)
}

func (r *repo) upstreamRef(branch string) (string, error) {
	if branch == "" || branch == "HEAD" {
		ref, _, err := r.head()
		if err != nil {
			return "", err
		}
		branch = strings.TrimPrefix(ref, headsPrefix)
	}
	remote := r.config(branchSection(branch), "remote")
	merge := r.config(branchSection(branch), "merge")
	if remote == "" || merge == "" || validRef(merge) != nil {
		return "", errors.New("branch has no upstream")
	}
	if remote == "." {
		return merge, nil
	}
	return r.trackingRef(remote, merge)
}

func (r *repo) symbolicTarget(name string) (string, error) {
	if validRef(name) != nil {
		return "", errors.New("invalid symbolic ref name")
	}
	data, err := os.ReadFile(r.file(name))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref: ")
	if !ok {
		return "", nil
	}
	if validRef(target) != nil {
		return "", errors.New("invalid symbolic ref target")
	}
	return target, nil
}

// Remove both the loose override and any packed value in one transaction.
// A peeled annotation immediately belongs to its preceding packed tag.
func (r *repo) deleteRefs(refs map[string]string) error {
	if len(refs) == 0 {
		return nil
	}
	head, _, err := r.head()
	if err != nil {
		return err
	}
	for _, ref := range keys(refs) {
		if ref == "HEAD" || ref == head || refs[ref] == "" {
			return fmt.Errorf("refusing to delete %s", ref)
		}
		if err := r.expectRef(ref, refs[ref]); err != nil {
			return err
		}
		if err := r.setMeta(ref, nil); err != nil {
			return err
		}
		if err := r.setMeta("logs/"+ref, nil); err != nil {
			return err
		}
	}
	c, err := r.watch("packed-refs", false)
	if err != nil {
		return err
	}
	drop, changed := false, false
	var keep strings.Builder
	for _, line := range strings.SplitAfter(string(c.After.data), "\n") {
		if strings.HasPrefix(line, "^") && drop {
			drop = false
			continue
		}
		_, name, ok := strings.Cut(strings.TrimSpace(line), " ")
		drop = ok && refs[name] != ""
		if drop {
			changed = true
			continue
		}
		keep.WriteString(line)
	}
	if changed {
		return r.setMeta("packed-refs", []byte(keep.String()))
	}
	return nil
}
