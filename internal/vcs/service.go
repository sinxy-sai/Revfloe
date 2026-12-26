package vcs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Repository-local processes take OS locks. Never trust a PID in a file
// enough to send a signal: shutdown is a request for one random generation.
func nonce() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func (r *repo) servicePath(cmd, suffix string) string { return r.file("revfloe-" + cmd + "." + suffix) }
func (r *repo) serviceLock(cmd string) (*os.File, error) {
	p := r.servicePath(cmd, "guard")
	if st, e := os.Lstat(p); e == nil && !st.Mode().IsRegular() {
		return nil, errors.New("unsafe background lock")
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = lockGuard(f); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
func (r *repo) running(cmd string) string {
	raw, e := os.ReadFile(r.servicePath(cmd, "ready"))
	if e != nil || !hexName(string(raw), 32) {
		return ""
	}
	if f, e := r.serviceLock(cmd); e == nil {
		f.Close()
		return ""
	}
	return string(raw)
}
func (r *repo) serviceCommand(cmd string, a []string, o options, w io.Writer, invalid error) error {
	if len(a) == 0 {
		return invalid
	}
	if cmd == monitorName && r.bare {
		return errors.New("filesystem monitor requires a worktree")
	}
	if cmd == monitorName && a[0] == "query" {
		if len(a) == 3 && a[1] == "2" {
			a = a[1:]
		}
		if len(a) > 2 {
			return invalid
		}
		old := ""
		if len(a) == 2 {
			old = a[1]
		}
		return r.queryMonitor(old, w)
	}
	if len(a) != 1 {
		return invalid
	}
	if cmd == "maintenance" && a[0] == "run" {
		return r.runMaintenance(o, w)
	}
	if o.has("--task") || o.has("--auto") || o.has("--schedule") {
		return invalid
	}
	interval := time.Hour
	if cmd == monitorName {
		interval = 0
	}
	if v, ok := o["--interval"]; ok {
		d, e := time.ParseDuration(v)
		if e != nil || d < time.Second || d > 7*24*time.Hour || a[0] != "start" && a[0] != "daemon" {
			return invalid
		}
		interval = d
	}
	ready, stop := r.servicePath(cmd, "ready"), r.servicePath(cmd, "stop")
	cur := r.running(cmd)
	switch a[0] {
	case "status":
		if cur == "" {
			return fmt.Errorf("%s is stopped", cmd)
		}
		fmt.Fprintln(w, cmd, "is running")
		return nil
	case "stop":
		if cur == "" {
			return nil
		}
		if e := write(stop, cur); e != nil {
			return e
		}
		for wait := time.Now().Add(30 * time.Second); time.Now().Before(wait); {
			if r.running(cmd) != cur {
				return nil
			}
			time.Sleep(30 * time.Millisecond)
		}
		return errors.New("stop requested, waiting for the current task to finish")
	case "start":
		if cur != "" {
			return nil
		}
		exe, e := os.Executable()
		if e != nil {
			return e
		}
		args := []string{"-C", r.root, cmd, "run"}
		if cmd == "maintenance" {
			args[3] = "daemon"
			args = append(args, "--interval="+interval.String())
		}
		proc := exec.Command(exe, args...)
		proc.Dir = r.root
		detachService(proc)
		// Do not retain network credentials or test-helper commands in a daemon.
		for _, pair := range os.Environ() {
			k, _, _ := strings.Cut(pair, "=")
			switch strings.ToUpper(k) {
			case "PATH", "HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "SYSTEMROOT", "TMP", "TEMP", "TMPDIR", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "GIT_ATTR_NOSYSTEM":
				proc.Env = append(proc.Env, pair)
			}
		}
		if e = proc.Start(); e != nil {
			return e
		}
		done := make(chan error, 1)
		go func() { done <- proc.Wait() }()
		until := time.NewTimer(30 * time.Second)
		defer until.Stop()
		for {
			select {
			case e := <-done:
				if e == nil {
					e = errors.New("background process exited")
				}
				return e
			case <-until.C:
				return errors.New("background service did not become ready")
			case <-time.After(25 * time.Millisecond):
				if r.running(cmd) != "" {
					fmt.Fprintln(w, cmd, "started")
					return nil
				}
			}
		}
	case "daemon", "run":
		if (cmd == monitorName) != (a[0] == "run") {
			return invalid
		}
		lock, e := r.serviceLock(cmd)
		if e != nil {
			return fmt.Errorf("%s busy: %w", cmd, e)
		}
		defer lock.Close()
		generation := nonce()
		defer func() { os.Remove(ready); os.Remove(stop) }()
		announce := func() error { return write(ready, generation) }
		stopped := func() bool { b, _ := os.ReadFile(stop); return string(b) == generation || !exists(r.file("HEAD")) }
		if cmd == monitorName {
			return r.watchTree(announce, stopped)
		}
		if e = announce(); e != nil {
			return e
		}
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		next := time.Now()
		for now := range tick.C {
			if stopped() {
				return nil
			}
			if now.Before(next) {
				continue
			}
			next = now.Add(interval)
			fresh, e := openRepo(r.root, false)
			if e == nil {
				e = fresh.runMaintenance(options{"--auto": ""}, io.Discard)
			}
			result := "ok"
			if e != nil {
				result = e.Error()
			}
			if e = write(r.servicePath(cmd, "last"), now.UTC().Format(time.RFC3339)+" "+result+"\n"); e != nil {
				return e
			}
		}
	}
	return invalid
}
