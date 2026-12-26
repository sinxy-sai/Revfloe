package vcs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type bundleHeader struct {
	algorithm string
	refs      map[string]string
	requires  []string
}

func readBundleHeader(b *bufio.Reader) (bundleHeader, error) {
	h := bundleHeader{refs: map[string]string{}, algorithm: "sha1"}
	formatSet := false
	magic, err := b.ReadString('\n')
	if err != nil || magic != "# v2 git bundle\n" && magic != "# v3 git bundle\n" {
		return h, errors.New("invalid bundle signature")
	}
	for budget := maxControlBytes; budget > 0; {
		buf, err := b.ReadSlice('\n')
		if err != nil {
			return h, errors.New("truncated or oversized bundle header")
		}
		budget -= len(buf)
		line := strings.TrimSuffix(string(buf), "\n")
		if line == "" && len(h.refs) > 0 {
			return h, nil
		}
		if alg, ok := strings.CutPrefix(line, "@object-format="); ok && strings.HasPrefix(magic, "# v3") {
			if formatSet || len(h.requires)+len(h.refs) > 0 || alg != "sha1" && alg != "sha256" {
				return h, errors.New("invalid bundle format")
			}
			formatSet = true
			h.algorithm = alg
			continue
		}
		raw, rest, _ := strings.Cut(line, " ")
		if (len(strings.TrimPrefix(raw, "-")) == 64) != (h.algorithm == "sha256") {
			return h, errors.New("bundle object format mismatch")
		}
		if strings.HasPrefix(raw, "-") && validOID(raw[1:]) {
			h.requires = append(h.requires, raw[1:])
			continue
		}
		if !validOID(raw) || validRef(rest) != nil || h.refs[rest] != "" {
			return h, errors.New("invalid or unsupported bundle entry")
		}
		h.refs[rest] = raw
	}
	return h, errors.New("oversized bundle header")
}
func bundleAlgorithm(p string) (string, error) {
	f, e := os.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h, e := readBundleHeader(bufio.NewReaderSize(f, 64<<10))
	return h.algorithm, e
}
func (r *repo) createBundle(args []string, opt options, w io.Writer) error {
	refs, err := r.refs()
	if err != nil {
		return err
	}
	head, tip, err := r.head()
	if err != nil {
		return err
	}
	named := map[string]string{}
	excluded := map[string]bool{}
	if opt.has("--all") && tip != "" {
		named["HEAD"] = tip
	}
	for k, id := range refs {
		if opt.has("--all") || opt.has("--branches") && strings.HasPrefix(k, headsPrefix) || opt.has("--tags") && strings.HasPrefix(k, tagsPrefix) {
			named[k] = id
		}
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "^") {
			id, err := r.commitID(arg[1:])
			if err != nil {
				return err
			}
			excluded[id] = true
			continue
		}
		if left, right, ok := strings.Cut(arg, ".."); ok {
			id, err := r.commitID(left)
			if err != nil {
				return err
			}
			excluded[id] = true
			arg = right
			if arg == "" {
				arg = "HEAD"
			}
		}
		if arg == "HEAD" && tip != "" {
			named[arg] = tip
			if head != "HEAD" {
				named[head] = tip
			}
			continue
		}
		found := false
		for _, k := range []string{arg, headsPrefix + arg, tagsPrefix + arg} {
			if id := refs[k]; id != "" {
				named[k] = id
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("bundle requires a named ref: %s", arg)
		}
	}
	if len(named) == 0 || len(r.shallow) != 0 {
		return errors.New("bundle needs named references and complete history")
	}
	tips := []string{}
	for _, id := range named {
		tips = append(tips, id)
	}
	ids, err := r.sendObjects(tips, excluded)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("refusing empty bundle")
	}
	v := opt.get("--version", "2")
	if r.sha256 {
		v = opt.get("--version", "3")
		if v != "3" {
			return errors.New("SHA-256 bundles require version 3")
		}
	}
	if v != "2" && v != "3" {
		return errors.New("expected bundle version 2 or 3")
	}
	if _, err = fmt.Fprintln(w, "# v"+v+" git bundle"); err != nil {
		return err
	}
	if v == "3" {
		if _, err = fmt.Fprintln(w, "@object-format="+r.hashName()); err != nil {
			return err
		}
	}
	for _, id := range keys(excluded) {
		if _, err = fmt.Fprintln(w, "-"+id+" prerequisite"); err != nil {
			return err
		}
	}
	for _, k := range keys(named) {
		if _, err = fmt.Fprintln(w, named[k], k); err != nil {
			return err
		}
	}
	if _, err = fmt.Fprintln(w); err != nil {
		return err
	}
	_, err = r.writePack(w, ids, standardPack(), nil)
	return err
}

// Verification runs in an isolated object store so verify cannot publish
// untrusted refs or alter the caller's pack set.
func (r *repo) loadBundle(name string, mode string, w io.Writer) (*advertisement, error) {
	var f *os.File
	var err error
	if name == "-" {
		f = os.Stdin
	} else {
		f, err = os.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
	}
	b := bufio.NewReaderSize(f, 64<<10)
	h, err := readBundleHeader(b)
	if err != nil {
		return nil, err
	}
	a := &advertisement{refs: h.refs, peeled: map[string]string{}}
	if mode != "list-heads" {
		if r.hashName() != h.algorithm {
			return nil, errors.New("object formats differ")
		}
		for _, id := range h.requires {
			if _, err = r.getCommit(id); err != nil {
				return nil, fmt.Errorf("missing bundle prerequisite %s", id)
			}
		}
		dest := r
		if mode != "unbundle" {
			tmp, err := os.MkdirTemp("", "revfloe-bundle-")
			if err != nil {
				return nil, err
			}
			a.scratch = tmp
			defer func() {
				if a.local == nil {
					a.close()
				}
			}()
			dest, err = initFormat(tmp, "main", true, false, h.algorithm, "files")
			if err != nil {
				return nil, err
			}
			if len(h.requires) > 0 {
				if err = transfer(r, dest, h.requires); err != nil {
					return nil, err
				}
			}
		}
		if _, err = dest.readPack(b); err != nil {
			return nil, err
		}
		tips := []string{}
		for _, k := range keys(h.refs) {
			id := h.refs[k]
			tips = append(tips, id)
			if strings.HasPrefix(k, headsPrefix) && id == h.refs["HEAD"] {
				a.head = k
			}
			if strings.HasPrefix(k, tagsPrefix) {
				a.peeled[k], err = dest.peeledTag(id)
				if err != nil {
					return nil, err
				}
			}
		}
		if _, err = dest.reachable(tips, nil); err != nil {
			return nil, err
		}
		a.local = dest
	}
	for _, ref := range keys(h.refs) {
		fmt.Fprintln(w, h.refs[ref], ref)
	}
	return a, nil
}
func (r *repo) bundleCommand(a []string, opt options, w io.Writer) error {
	if len(a) < 2 {
		return errors.New("bundle requires a subcommand and file")
	}
	switch a[0] {
	case "create":
		return streamOutput(a[1], w, func(dst io.Writer) error { return r.createBundle(a[2:], opt, dst) })
	case "verify", "list-heads", "unbundle":
		adv, err := r.loadBundle(a[1], a[0], w)
		if err != nil {
			return err
		}
		adv.close()
		if a[0] == "verify" {
			fmt.Fprintln(w, a[1], "is okay")
		}
		return nil
	}
	return errors.New("unknown bundle action")
}
func isBundleFile(name string) bool {
	st, err := os.Stat(name)
	return err == nil && st.Mode().IsRegular()
}
