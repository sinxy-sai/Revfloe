package vcs

import (
	"errors"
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
