package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

func mergeFiles(a []string, o options, w io.Writer) error {
	if len(a) != 3 {
		return errors.New("expected current, base, and other files")
	}
	var parts [3][]byte
	for i, p := range a {
		st, e := os.Stat(p)
		if e != nil || !st.Mode().IsRegular() || st.Size() > maxObject {
			return fmt.Errorf("invalid file %q", p)
		}
		data, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		if bytes.IndexByte(data, 0) >= 0 {
			return errors.New("cannot merge binary files")
		}
		parts[i] = data
	}
	labels := append([]string{}, a...)
	if o.has("-L") {
		v := strings.Split(o["-L"], "\x00")
		if len(v) > 3 {
			return errors.New("too many labels")
		}
		copy(labels, v)
	}
	width, e := strconv.Atoi(o.get("--marker-size", "7"))
	if e != nil || width < 1 || width > 4096 {
		return errors.New("invalid marker size")
	}
	cfg := mergeTextOptions{ours: labels[0], base: labels[1], theirs: labels[2], width: width}
	for _, k := range []string{"--diff3", "--zdiff3", "--union"} {
		if o.has(k) {
			cfg.style = k[2:]
		}
	}
	if o.has("--ours") {
		cfg.favor = "ours"
	} else if o.has("--theirs") {
		cfg.favor = "theirs"
	}
	result, clean := mergeText(parts[1], parts[0], parts[2], cfg)
	if o.has("-p") || o.has("--stdout") {
		_, e = w.Write(result)
	} else {
		st, err := os.Lstat(a[0])
		if err != nil || !st.Mode().IsRegular() {
			return errors.New("expected regular file")
		}
		if e = atomicFile(a[0], result); e == nil {
			e = os.Chmod(a[0], st.Mode().Perm())
		}
	}
	if e != nil {
		return e
	}
	if !clean {
		return ErrNoMatch
	}
	return nil
}
func (r *repo) mergeTrees(a []string, o options, w io.Writer) error {
	if len(a) != 2 && len(a) != 3 {
		return errors.New("expected two branches and optional base")
	}
	a1, a2 := a[len(a)-2], a[len(a)-1]
	x, e := r.commitID(a1)
	if e != nil {
		return e
	}
	y, e := r.commitID(a2)
	if e != nil {
		return e
	}
	var common snapshot
	if len(a) == 3 || o.has("--merge-base") {
		base, e := r.resolve(o.get("--merge-base", a[0]))
		if e != nil {
			return e
		}
		common, e = r.files(base)
		if e != nil {
			return e
		}
	} else {
		ids, e := r.bestBases([]string{x}, y)
		if e != nil {
			return e
		}
		if len(ids) == 0 {
			if !o.has("--allow-unrelated-histories") {
				return errors.New("unrelated histories")
			}
			common = snapshot{}
		} else {
			common, e = r.mergeAncestor(ids, 0)
			if e != nil {
				return e
			}
		}
	}
	left, e := r.files(x)
	if e != nil {
		return e
	}
	right, e := r.files(y)
	if e != nil {
		return e
	}
	cfg, e := r.mergeSettings(a2, o)
	if e != nil {
		return e
	}
	cfg.text.ours = a1
	result, conf, e := r.combine(common, left, right, cfg)
	if e != nil {
		return e
	}
	id, e := r.writeTree(result)
	if e != nil {
		return e
	}
	end := "\n"
	if o.has("-z") {
		end = "\x00"
	}
	fmt.Fprint(w, id, end)
	for _, p := range keys(conf) {
		if o.has("--name-only") {
			fmt.Fprint(w, p, end)
			continue
		}
		for _, s := range conf[p] {
			fmt.Fprintf(w, "%06o %s %d\t%s%s", s.mode, s.id, s.stage, p, end)
		}
	}
	if len(conf) > 0 {
		return ErrNoMatch
	}
	return nil
}
func (r *repo) diffCommand(cmd string, a []string, o options, w io.Writer) error {
	var paths []string
	if o.has("--") {
		n, _ := strconv.Atoi(o["--"])
		a, paths = a[:n], a[n:]
	}
	if !o.has("--name-status") && !o.has("--name-only") && !o.has("-p") && !o.has("--patch") && !o.has("--stat") && !o.has("--numstat") {
		o["--raw"] = ""
	}
	if !o.has("--find-renames") {
		o["--no-renames"] = ""
	}
	switch cmd {
	case "diff-files":
		if o.has("--raw") || o.has("--name-only") || o.has("--name-status") {
			o["stat-only"] = ""
		}
		if len(a) != 0 {
			return errors.New("expected paths after --")
		}
	case "diff-index":
		if len(a) != 1 {
			return errors.New("expected tree")
		}
	case "diff-tree":
		if len(a) == 1 && !strings.Contains(a[0], "..") {
			id, e := r.commitID(a[0])
			if e != nil {
				return e
			}
			c, e := r.getCommit(id)
			if e != nil {
				return e
			}
			if len(c.parents) > 1 || len(c.parents) == 0 && !o.has("--root") {
				return nil
			}
			if !o.has("--no-commit-id") && !o.has("--quiet") {
				fmt.Fprintln(w, id)
			}
			if len(c.parents) == 0 {
				files, e := r.files(id)
				if e != nil {
					return e
				}
				return r.diffTrees(w, o, snapshot{}, files, nil, nil, paths...)
			}
			a = []string{c.parents[0], id}
		} else if len(a) != 2 && !(len(a) == 1 && strings.Contains(a[0], "..")) {
			return errors.New("expected commit or tree pair")
		}
	}
	if len(paths) > 0 {
		o["--"] = strconv.Itoa(len(a))
	} else {
		delete(o, "--")
	}
	return r.diff(w, o, append(a, paths...))
}
