package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Attribute files can select a driver, never supply its command. Local
// definitions need consent from outside the repository.
func (r *repo) driverCommand(key string) string {
	allow := false
	for _, v := range r.configItems() {
		if v.scope != "local" && v.scope != "worktree" && v.key == "revfloe.trustdrivers" {
			allow = v.value == "true" || v.value == "1"
		}
	}
	var command string
	for _, v := range r.configItems() {
		if v.key == key && (allow || v.scope != "local" && v.scope != "worktree") {
			command = v.value
		}
	}
	return command
}
func (r *repo) driver(line string, vars map[string]string, in io.Reader, out io.Writer) error {
	if line == "" {
		return errors.New("no trusted driver configured")
	}
	c := exec.Command(toolPath("sh"), "-c", line)
	c.Dir = r.root
	c.Stdin = in
	c.Stderr = os.Stderr
	c.Stdout = out
	c.Env = append(os.Environ(), "GIT_DIR="+r.dir, "GIT_WORK_TREE="+r.root, "GIT_INDEX_FILE="+r.file("index"))
	for k, v := range vars {
		c.Env = append(c.Env, k+"="+v)
	}
	if runtime.GOOS == "windows" {
		usr := filepath.Join(filepath.Dir(systemConfigDir()), "usr", "bin")
		if isDir(usr) {
			c.Env = append(c.Env, "PATH="+usr+";"+os.Getenv("PATH"))
		}
	}
	return c.Run()
}
func (r *repo) applyFilter(p, name, mode string, b []byte) ([]byte, error) {
	if name == "" || name == "lfs" || isAttrPath(p) {
		return b, nil
	}
	command := r.driverCommand("filter." + name + "." + mode)
	required := r.boolean(fmt.Sprintf("filter %q", name), "required", false)
	if command == "" && !required {
		return b, nil
	}
	var buf bytes.Buffer
	err := r.driver(strings.NewReplacer("%%", "%", "%f", "\"$REVFLOE_PATH\"").Replace(command), map[string]string{"REVFLOE_PATH": p}, bytes.NewReader(b), &buf)
	if err != nil {
		if required {
			return nil, fmt.Errorf("required filter %q %s: %w", name, mode, err)
		}
		return b, nil
	}
	return buf.Bytes(), nil
}
func toolFiles(name string, parts map[string][]byte, fn func(map[string]string) error) error {
	d, e := os.MkdirTemp("", "revfloe-driver-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(d)
	vars := map[string]string{"MERGED_PATH": name}
	for key, b := range parts {
		p := filepath.Join(d, key+filepath.Ext(filepath.Base(name)))
		if e = os.WriteFile(p, b, 0600); e != nil {
			return e
		}
		vars[key] = filepath.ToSlash(p)
	}
	return fn(vars)
}
func driverResult(p string) ([]byte, error) {
	st, e := os.Lstat(p)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Size() > 512<<20 {
		return nil, errors.New("expected regular driver output of at most 512 MiB")
	}
	return os.ReadFile(p)
}
func (r *repo) externalMerge(command, name string, b [3][]byte, o mergeTextOptions) (out []byte, ok bool, err error) {
	err = toolFiles(name, map[string][]byte{"BASE": b[0], "LOCAL": b[1], "REMOTE": b[2]}, func(vars map[string]string) error {
		width := o.width
		if width == 0 {
			width = 7
		}
		vars["LABEL_OURS"] = o.ours
		vars["LABEL_THEIRS"] = o.theirs
		vars["LABEL_BASE"] = o.base
		line := strings.NewReplacer("%%", "%", "%O", "\"$BASE\"", "%A", "\"$LOCAL\"", "%B", "\"$REMOTE\"", "%P", "\"$MERGED_PATH\"", "%L", fmt.Sprint(width), "%S", "\"$LABEL_BASE\"", "%X", "\"$LABEL_OURS\"", "%Y", "\"$LABEL_THEIRS\"").Replace(command)
		e := r.driver(line, vars, nil, os.Stderr)
		ok = e == nil
		if e != nil {
			var status *exec.ExitError
			if !errors.As(e, &status) || status.ExitCode() != 1 {
				return e
			}
		}
		out, e = driverResult(vars["LOCAL"])
		return e
	})
	return
}
func (r *repo) toolCommand(kind string, o options) string {
	name := o.get("-t", o.get("--tool", r.setting(kind, "tool")))
	if name == "" && kind == "diff" {
		name = r.setting("merge", "tool")
	}
	return r.driverCommand(kind + "tool." + name + ".cmd")
}
func (r *repo) diffTool(o options, p string, left, right []byte, w io.Writer) error {
	line := r.toolCommand("diff", o)
	if ext := o.get("-x", o["--extcmd"]); ext != "" {
		line = ext + " \"$LOCAL\" \"$REMOTE\""
	}
	return toolFiles(p, map[string][]byte{"LOCAL": left, "REMOTE": right}, func(vars map[string]string) error {
		vars["MERGED"] = filepath.ToSlash(r.work(p))
		err := r.driver(line, vars, os.Stdin, w)
		var status *exec.ExitError
		if !o.has("--trust-exit-code") && errors.As(err, &status) && status.ExitCode() == 1 {
			return nil
		}
		return err
	})
}
func (r *repo) mergeTool(a []string, o options, w io.Writer) error {
	line := r.toolCommand("merge", o)
	if line == "" {
		return errors.New("configure mergetool.<name>.cmd in trusted configuration")
	}
	match, e := r.workSelection(a)
	if e != nil {
		return e
	}
	idx, e := r.readIndex()
	if e != nil {
		return e
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	count := 0
	for _, p := range keys(idx.entries) {
		list := idx.entries[p]
		if !match(p) || list[0].stage == 0 {
			continue
		}
		if e = r.checkPath(p); e != nil {
			return e
		}
		st := indexStages(list)
		files := map[string][]byte{}
		for i, k := range []string{"BASE", "LOCAL", "REMOTE"} {
			if st[i].id != "" && !regular(st[i]) {
				return fmt.Errorf("non-file conflict at %s", p)
			}
			b, e := r.blobText(st[i])
			if e != nil {
				return e
			}
			files[k] = []byte(b)
		}
		c, e := r.watch(p, true)
		if e != nil {
			return e
		}
		files["MERGED"] = c.Before.data
		mode := st[1].mode
		if mode == 0 {
			mode = st[2].mode
		}
		e = toolFiles(p, files, func(vars map[string]string) error {
			if e := r.driver(line, vars, os.Stdin, w); e != nil {
				return e
			}
			raw, e := driverResult(vars["MERGED"])
			if e != nil {
				return e
			}
			data, e := r.clean(p, raw, st[1], false, true)
			if e != nil {
				return e
			}
			id, e := r.put(object{"blob", data})
			if e != nil {
				return e
			}
			idx.resolve(p)
			idx.entries[p] = []record{{entry: entry{mode, id}}}
			return r.setWork(p, raw, os.FileMode(mode))
		})
		if e != nil {
			return e
		}
		count++
	}
	if count == 0 {
		return errors.New("no matching unmerged files")
	}
	return r.saveIndex(idx)
}
