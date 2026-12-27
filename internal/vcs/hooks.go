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

func (r *repo) hookPath(name string) string {
	if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, "\\/:.") {
		return ""
	}
	dir := r.file("hooks")
	if custom := r.setting("core", "hookspath"); custom != "" {
		if custom == "/dev/null" || strings.EqualFold(custom, "NUL") {
			return ""
		}
		dir = homePath(custom)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(r.root, dir)
		}
	}
	p := filepath.Join(dir, name)
	if st, e := os.Stat(p); e == nil && st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0111 != 0) {
		return p
	}
	return ""
}
func (r *repo) hook(name string, input io.Reader, env []string, args ...string) error {
	p := r.hookPath(name)
	if p == "" {
		return nil
	}
	c := exec.Command(p, args...)
	if runtime.GOOS == "windows" && filepath.Ext(p) == "" {
		c = exec.Command(toolPath("sh"), append([]string{p}, args...)...)
	}
	c.Dir = r.root
	if r.bare || name == "pre-receive" || name == "update" || name == "post-receive" {
		c.Dir = r.dir
	}
	c.Stdin = input
	c.Stdout = os.Stderr
	c.Stderr = os.Stderr
	c.Env = append(os.Environ(), "GIT_DIR="+r.dir, "GIT_INDEX_FILE="+r.file("index"))
	if !r.bare {
		c.Env = append(c.Env, "GIT_WORK_TREE="+r.root)
	}
	if runtime.GOOS == "windows" {
		usr := filepath.Join(filepath.Dir(systemConfigDir()), "usr", "bin")
		if isDir(usr) {
			c.Env = append(c.Env, "PATH="+usr+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
	}
	// For commit -a, expose the pending index to hooks without replacing
	// the user's partially staged index before the transaction commits.
	var staged *change
	var temp string
	if r.tx != nil && r.tx.Operation == "commit" && (r.runOpts.has("-a") || r.runOpts.has("--all")) {
		var err error
		staged, err = r.watch("index", false)
		if err != nil {
			return err
		}
		f, err := os.CreateTemp(r.dir, "index-hook-")
		if err != nil {
			return err
		}
		temp = f.Name()
		defer os.Remove(temp)
		_, err = f.Write(staged.After.data)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		env = append(env, "GIT_INDEX_FILE="+temp)
	}
	c.Env = append(c.Env, env...)
	if e := c.Run(); e != nil {
		return fmt.Errorf("%s hook: %w", name, e)
	}
	if staged != nil && name == "pre-commit" {
		im, err := snapshotFile(temp)
		if err != nil {
			return err
		}
		if im.Hash == "" {
			return errors.New("pre-commit removed the index")
		}
		staged.After = imageOf(im.data, staged.After.Mode)
	}
	return nil
}
func (r *repo) postHook(name string, in io.Reader, env []string, args ...string) {
	if e := r.hook(name, in, env, args...); e != nil {
		fmt.Fprintln(os.Stderr, "warning:", e)
	}
}
func (r *repo) hookMessage(msg string) (string, error) {
	skip := r.runOpts.has("--no-verify") || r.runOpts.has("-n")
	if r.hookPath("prepare-commit-msg") == "" && (skip || r.hookPath("commit-msg") == "") {
		return msg, nil
	}
	f, e := os.CreateTemp(r.dir, "COMMIT_EDITMSG-")
	if e != nil {
		return "", e
	}
	defer os.Remove(f.Name())
	_, e = f.WriteString(strings.TrimRight(msg, "\n") + "\n")
	e = errors.Join(e, f.Close())
	if e != nil {
		return "", e
	}
	if e = r.hook("prepare-commit-msg", nil, nil, f.Name(), "message"); e != nil {
		return "", e
	}
	if !skip {
		if e = r.hook("commit-msg", nil, nil, f.Name()); e != nil {
			return "", e
		}
	}
	b, e := os.ReadFile(f.Name())
	return strings.TrimRight(string(b), "\r\n"), e
}
func (r *repo) hookUpdates(updates []refUpdate, local bool) *bytes.Buffer {
	var lines bytes.Buffer
	for _, u := range updates {
		if local {
			src := u.src
			if u.tip == "" {
				src = "(delete)"
			}
			fmt.Fprintln(&lines, src, r.logOID(u.tip), u.ref, r.logOID(u.old))
		} else {
			fmt.Fprintln(&lines, r.logOID(u.old), r.logOID(u.tip), u.ref)
		}
	}
	return &lines
}
func (r *repo) preReceive(changes []refUpdate) error {
	if e := r.hook("pre-receive", r.hookUpdates(changes, false), r.pushEnv); e != nil {
		return e
	}
	for _, u := range changes {
		if e := r.hook("update", nil, r.pushEnv, u.ref, r.logOID(u.old), r.logOID(u.tip)); e != nil {
			return e
		}
	}
	return nil
}
func (r *repo) postReceive(changes []refUpdate) {
	r.postHook("post-receive", r.hookUpdates(changes, false), r.pushEnv)
}
