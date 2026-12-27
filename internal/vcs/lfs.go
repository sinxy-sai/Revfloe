package vcs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const lfsVersion = "version https://git-lfs.github.com/spec/v1\n"

type lfsPointer struct {
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

func (p lfsPointer) bytes() []byte {
	return []byte(fmt.Sprintf("%soid sha256:%s\nsize %d\n", lfsVersion, p.OID, p.Size))
}
func parseLFS(raw []byte) (lfsPointer, bool) {
	if len(raw) > 1024 || !bytes.HasPrefix(raw, []byte(lfsVersion)) {
		return lfsPointer{}, false
	}
	lines := strings.Split(string(raw), "\n")
	if len(lines) != 4 {
		return lfsPointer{}, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(lines[2], "size "), 10, 64)
	p := lfsPointer{strings.TrimPrefix(lines[1], "oid sha256:"), n}
	return p, err == nil && digestName(p.OID) && n >= 0 && n < 1<<63-1 && bytes.Equal(raw, p.bytes())
}
func (r *repo) lfsPath(p lfsPointer) string {
	return r.file("lfs/objects/" + p.OID[:2] + "/" + p.OID[2:4] + "/" + p.OID)
}
func (r *repo) lfsOpen(p lfsPointer) (*os.File, error) {
	file := r.lfsPath(p)
	st, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() != p.Size {
		return nil, fmt.Errorf("invalid LFS object %s", p.OID)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	if err != nil || hex.EncodeToString(h.Sum(nil)) != p.OID {
		f.Close()
		return nil, fmt.Errorf("LFS checksum mismatch %s", p.OID)
	}
	if _, err = f.Seek(0, 0); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func (r *repo) lfsIngest(src io.Reader, expected *lfsPointer, save bool) (lfsPointer, error) {
	var p lfsPointer
	h := sha256.New()
	var dst io.Writer = h
	var tmp *os.File
	if save {
		for _, dir := range []string{"lfs", "lfs/objects", "lfs/tmp"} {
			if err := mkdirDurable(r.file(dir)); err != nil {
				return p, err
			}
		}
		var err error
		tmp, err = os.CreateTemp(r.file("lfs/tmp"), "object-*")
		if err != nil {
			return p, err
		}
		defer discardTemp(tmp)
		dst = io.MultiWriter(tmp, h)
	}
	if expected != nil {
		src = io.LimitReader(src, expected.Size+1)
	}
	n, err := io.Copy(dst, src)
	if err != nil {
		return p, err
	}
	p = lfsPointer{hex.EncodeToString(h.Sum(nil)), n}
	if expected != nil && p != *expected {
		return p, errors.New("LFS size or SHA-256 mismatch")
	}
	if !save {
		return p, nil
	}
	if err = finishTemp(tmp); err != nil {
		return p, err
	}
	file := r.lfsPath(p)
	if err = mkdirDurable(filepath.Dir(filepath.Dir(file))); err != nil {
		return p, err
	}
	if err = mkdirDurable(filepath.Dir(file)); err != nil {
		return p, err
	}
	if err = os.Link(tmp.Name(), file); err != nil {
		if !os.IsExist(err) {
			return p, err
		}
		f, err := r.lfsOpen(p)
		if err != nil {
			return p, err
		}
		return p, f.Close()
	}
	return p, syncDir(filepath.Dir(file))
}
func (r *repo) lfsClean(src io.Reader, size int64, save bool) ([]byte, error) {
	if size == 0 {
		return []byte{}, nil
	}
	if size <= 1024 {
		b, err := io.ReadAll(io.LimitReader(src, 1025))
		if err != nil || int64(len(b)) != size {
			return nil, errors.New("file changed during LFS clean")
		}
		if _, ok := parseLFS(b); ok {
			return b, nil
		}
		if bytes.HasPrefix(b, []byte(lfsVersion)) {
			return nil, errors.New("invalid or unsupported LFS pointer")
		}
		src = bytes.NewReader(b)
	}
	p, err := r.lfsIngest(src, nil, save)
	if err != nil {
		return nil, err
	}
	if p.Size != size {
		return nil, errors.New("file changed during LFS clean")
	}
	return p.bytes(), nil
}
func (r *repo) defaultRemote() string {
	if r.promisor != "" {
		return r.promisor
	}
	if ref, _, err := r.head(); err == nil {
		if remote := r.config(branchSection(strings.TrimPrefix(ref, headsPrefix)), "remote"); remote != "" && remote != "." {
			return remote
		}
	}
	names, _ := r.remoteNames()
	if len(names) == 1 {
		return names[0]
	}
	return "origin"
}
func (r *repo) lfsSmudge(b []byte, fetch bool) ([]byte, error) {
	p, ok := parseLFS(b)
	if !ok {
		return b, nil
	}
	if fetch && gitTrue(os.Getenv("GIT_LFS_SKIP_SMUDGE")) {
		return b, nil
	}
	if fetch && !exists(r.lfsPath(p)) {
		remote := r.defaultRemote()
		if r.config(remoteSection(remote), "url") == "" && r.config("lfs", "url") == "" {
			return b, nil
		}
		if err := r.lfsTransfer(p, remote, false); err != nil {
			return nil, err
		}
	}
	f, err := r.lfsOpen(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}
func (r *repo) lfsTrack(a []string, remove bool, w io.Writer) error {
	return r.mutate("lfs track", func() error {
		c, err := r.watch(".gitattributes", true)
		if err != nil {
			return err
		}
		if c.Before.Mode == os.ModeSymlink {
			return errors.New("unsafe attributes file")
		}
		patterns := map[string]bool{}
		for _, v := range a {
			if strings.ContainsAny(v, " \t\r\n\\\"") || v == "" || strings.HasPrefix(v, "!") || strings.HasPrefix(v, "#") || unsafeText(v) {
				return errors.New("invalid LFS pattern")
			}
			if _, err = globPattern(v, false); err != nil {
				return err
			}
			patterns[v] = true
		}
		var text strings.Builder
		for _, row := range strings.SplitAfter(string(c.Before.data), "\n") {
			fields := strings.Fields(row)
			if len(fields) > 1 && strings.Contains(" "+strings.Join(fields[1:], " ")+" ", " filter=lfs ") {
				if len(a) == 0 {
					fmt.Fprintln(w, fields[0])
				}
				if patterns[fields[0]] && remove {
					continue
				}
				if !remove {
					delete(patterns, fields[0])
				}
			}
			text.WriteString(row)
		}
		if len(a) == 0 {
			return nil
		}
		if !remove {
			for _, v := range keys(patterns) {
				if text.Len() > 0 && !strings.HasSuffix(text.String(), "\n") {
					text.WriteString("\n")
				}
				fmt.Fprintf(&text, "%s filter=lfs diff=lfs merge=lfs -text\n", v)
			}
		}
		return r.setWork(".gitattributes", []byte(text.String()), 0644)
	})
}
func (r *repo) lfsPointers(files snapshot) (map[string]lfsPointer, error) {
	result := map[string]lfsPointer{}
	src := r.attributesFor(files, fromTree)
	for name, e := range files {
		if !regular(e) || isAttrPath(name) {
			continue
		}
		a, err := src.collect(name)
		if err != nil {
			return nil, err
		}
		if a.value("filter") != "lfs" {
			continue
		}
		o, err := r.read(e.id)
		if err != nil {
			return nil, err
		}
		if p, ok := parseLFS(o.data); ok {
			result[name] = p
		}
	}
	return result, nil
}
func (r *repo) lfsHistory(tips []string, have map[string]bool) (map[string]lfsPointer, error) {
	result := map[string]lfsPointer{}
	seen := map[string]bool{}
	for len(tips) > 0 {
		id := tips[len(tips)-1]
		tips = tips[:len(tips)-1]
		if seen[id] || have[id] {
			continue
		}
		seen[id] = true
		o, err := r.read(id)
		if err != nil {
			return nil, err
		}
		if o.kind == "tag" {
			tips = append(tips, field(o.data, "object"))
			continue
		}
		if o.kind != "commit" {
			continue
		}
		c, err := r.getCommit(id)
		if err != nil {
			return nil, err
		}
		files, err := r.files(c.tree)
		if err != nil {
			return nil, err
		}
		ps, err := r.lfsPointers(files)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			result[p.OID] = p
		}
		tips = append(tips, c.parents...)
	}
	return result, nil
}
func (r *repo) pushLFS(remote string, tips []string, refs map[string]string) error {
	if len(tips) == 0 {
		return nil
	}
	if !exists(r.file("lfs")) {
		tracked := false
		for _, id := range tips {
			files, err := r.files(id)
			if err != nil {
				continue
			}
			for name, e := range files {
				if isAttrPath(name) {
					o, err := r.read(e.id)
					if err != nil {
						return err
					}
					if bytes.Contains(o.data, []byte("filter=lfs")) {
						tracked = true
					}
				}
			}
		}
		if !tracked {
			return nil
		}
	}
	have := map[string]bool{}
	for _, id := range refs {
		have[id] = true
	}
	ps, err := r.lfsHistory(append([]string{}, tips...), have)
	if err != nil {
		return err
	}
	for _, id := range keys(ps) {
		if err = r.lfsTransfer(ps[id], remote, true); err != nil {
			return err
		}
	}
	return nil
}
func (r *repo) lfsCommand(a []string, opt options, w io.Writer) error {
	if len(a) == 0 {
		return errors.New("expected lfs action")
	}
	sub, args := a[0], a[1:]
	switch sub {
	case "lock", "unlock", "locks":
		return r.lfsLocks(sub, args, opt, w)
	case "migrate":
		return r.migrateLFS(args, opt, w)
	case "track", "untrack":
		return r.lfsTrack(args, sub == "untrack", w)
	case "ls-files", "status", "fsck", "fetch", "push", "pull", "checkout":
	default:
		return errors.New("unknown lfs action")
	}
	remote := r.defaultRemote()
	if (sub == "push" || sub == "pull" || sub == "fetch") && len(args) > 0 {
		remote = args[0]
		args = args[1:]
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	files, err := idx.state()
	if err != nil {
		return err
	}
	if sub == "pull" && len(args) > 0 {
		return errors.New("expected lfs pull [remote]")
	}
	if len(args) > 1 && sub != "checkout" {
		return errors.New("expected one revision")
	}
	if len(args) > 0 && sub != "checkout" || r.bare {
		rev := "HEAD"
		if len(args) > 0 {
			rev = args[0]
		}
		id, err := r.resolve(rev)
		if err != nil {
			return err
		}
		files, err = r.files(id)
		if err != nil {
			return err
		}
	}
	ps, err := r.lfsPointers(files)
	if err != nil {
		return err
	}
	if opt.has("--all") {
		if sub != "fetch" && sub != "push" && sub != "fsck" {
			return errors.New("--all requires fetch, push or fsck")
		}
		refs, err := r.refs()
		if err != nil {
			return err
		}
		var tips []string
		for _, id := range refs {
			tips = append(tips, id)
		}
		ps, err = r.lfsHistory(tips, nil)
		if err != nil {
			return err
		}
	}
	for _, name := range keys(ps) {
		p := ps[name]
		switch sub {
		case "status":
			if r.bare {
				return errors.New("lfs status requires a working tree")
			}
			state := "cached"
			if !exists(r.lfsPath(p)) {
				state = "missing"
			}
			if !idx.normal(name).skip {
				disk, err := r.disk(name, files[name])
				if err != nil {
					return err
				}
				if disk != files[name] {
					state = "modified"
				}
			}
			fmt.Fprintln(w, state, p.OID[:10], name)
		case "ls-files":
			if opt.has("--name-only") {
				fmt.Fprintln(w, name)
				continue
			}
			oid := p.OID
			if !opt.has("-l") && !opt.has("--long") {
				oid = oid[:10]
			}
			mark := "-"
			if exists(r.lfsPath(p)) {
				mark = "*"
			}
			fmt.Fprintln(w, oid, mark, name)
		case "fsck":
			f, err := r.lfsOpen(p)
			if err != nil {
				return err
			}
			f.Close()
		case "fetch", "push", "pull":
			if opt.has("--dry-run") || opt.has("-n") {
				fmt.Fprintln(w, p.OID, name)
				continue
			}
			if err = r.lfsTransfer(p, remote, sub == "push"); err != nil {
				return err
			}
		}
	}
	if (sub == "pull" || sub == "checkout") && !opt.has("--dry-run") && !opt.has("-n") {
		match, err := r.workSelection(args)
		if err != nil {
			return err
		}
		return r.mutate("lfs checkout", func() error {
			for name, p := range ps {
				if !match(name) || idx.normal(name).skip || !exists(r.lfsPath(p)) {
					continue
				}
				c, err := r.watch(name, true)
				if err != nil {
					return err
				}
				if c.Before.Hash != "" && (!bytes.Equal(c.Before.data, p.bytes()) || c.Before.Mode == os.ModeSymlink) {
					continue
				}
				data, err := r.lfsSmudge(p.bytes(), false)
				if err != nil {
					return err
				}
				if err = r.setWork(name, data, os.FileMode(files[name].mode)); err != nil {
					return err
				}
			}
			return nil
		})
	}
	return nil
}
