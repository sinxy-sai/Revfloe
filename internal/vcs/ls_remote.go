package vcs

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// A tag may ultimately name a commit, blob or tree. Advertise the fully
// peeled ID without imposing the commit-only rule of branch operations.
func (r *repo) peeledTag(id string) (string, error) {
	first := id
	for range 32 {
		o, err := r.read(id)
		if err != nil {
			return "", err
		}
		if o.kind != "tag" {
			if id == first {
				return "", nil
			}
			return id, nil
		}
		id = field(o.data, "object")
	}
	return "", errors.New("excessive tag indirection")
}

func lsRemote(name string, opts options, out io.Writer) error {
	r, err := openRepo(".", true)
	if errors.Is(err, errNoRepo) {
		r = &repo{dir: metadata}
	} else if err != nil {
		return err
	}
	if !strings.ContainsAny(name, "/\\:\"") && r.config(remoteSection(name), "url") != "" {
		name, err = r.location(name)
		if err != nil {
			return err
		}
	}
	e, err := remoteEndpoint(name)
	if err != nil {
		return err
	}
	var head string
	var refs map[string]string
	peeled := map[string]string{}
	if e.scheme == "" {
		src, err := openRepo(e.location, false)
		if err != nil {
			return err
		}
		refs, head, err = src.publicRefs(true)
		if err != nil {
			return err
		}
		for ref, id := range refs {
			if strings.HasPrefix(ref, "refs/tags/") {
				if peeled[ref], err = src.peeledTag(id); err != nil {
					return err
				}
			}
		}
	} else {
		s, err := r.connect(e, uploadService)
		if err != nil {
			return err
		}
		defer s.abort()
		if err = s.finish(); err != nil {
			return err
		}
		refs, head, peeled = s.refs, s.head, s.peeled
	}
	heads, tags := opts.has("--heads") || opts.has("--branches") || opts.has("-h"), opts.has("--tags") || opts.has("-t")
	for _, ref := range keys(refs) {
		if (heads || tags) && !(heads && strings.HasPrefix(ref, "refs/heads/") || tags && strings.HasPrefix(ref, "refs/tags/")) {
			continue
		}
		if ref == "HEAD" {
			if opts.has("--refs") {
				continue
			}
			if opts.has("--symref") && head != "" && head != "HEAD" {
				fmt.Fprintf(out, "ref: %s\tHEAD\n", head)
			}
		}
		fmt.Fprintf(out, "%s\t%s\n", refs[ref], ref)
		if id := peeled[ref]; id != "" && !opts.has("--refs") {
			fmt.Fprintf(out, "%s\t%s^{}\n", id, ref)
		}
	}
	return nil
}
