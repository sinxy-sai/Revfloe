package vcs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const monitorName = "fsmonitor--daemon"
const cookiePrefix = "revfloe-query-"

type watchLog struct {
	Epoch    string
	Sequence uint64
	Changed  map[string]uint64
}

func (l *watchLog) reset()        { *l = watchLog{nonce(), 1, map[string]uint64{}} }
func (l *watchLog) token() string { return l.Epoch + "-" + strconv.FormatUint(l.Sequence, 10) }
func (l *watchLog) since(old string) map[string]bool {
	epoch, s, ok := strings.Cut(old, "-")
	n, e := strconv.ParseUint(s, 10, 64)
	if !ok || e != nil || epoch != l.Epoch || n == 0 || n > l.Sequence {
		return nil
	}
	changes := map[string]bool{}
	for name, v := range l.Changed {
		if v > n {
			changes[name] = true
		}
	}
	return changes
}
func writeCache(file string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return atomicFile(file, append(checksum(32, b), b...))
}
func readCache(file string, v any) bool {
	b, e := os.ReadFile(file)
	return e == nil && len(b) > 32 && bytes.Equal(b[:32], checksum(32, b[32:])) && json.Unmarshal(b[32:], v) == nil
}

// Query cookies share a watcher with the worktree. Events preceding the
// cookie are reflected in the returned token. Lost events invalidate every
// old token instead of claiming that the worktree is unchanged.
func (r *repo) watchTree(announce func() error, stopped func() bool) error {
	watcher, e := fsnotify.NewBufferedWatcher(4096)
	if e != nil {
		return e
	}
	defer watcher.Close()
	if e = watcher.Add(r.dir); e != nil {
		return e
	}
	dirs := map[string]bool{}
	add := func(root string) error {
		return filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if !d.IsDir() {
				return nil
			}
			if p != r.root && (reserved(d.Name()) || nestedRepo(p)) {
				return filepath.SkipDir
			}
			if !dirs[p] {
				if e = watcher.Add(p); e != nil {
					return e
				}
				dirs[p] = true
			}
			return nil
		})
	}
	if e = add(r.root); e != nil {
		return e
	}
	var state watchLog
	state.reset()
	if e = announce(); e != nil {
		return e
	}
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if stopped() {
				return nil
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				return errors.New("filesystem watcher closed")
			}
			// An overflow may have hidden a directory creation. A fresh process
			// must enumerate watches again before issuing usable tokens.
			return err
		case ev, ok := <-watcher.Events:
			if !ok {
				return errors.New("filesystem watcher closed")
			}
			name := filepath.Clean(ev.Name)
			// A metadata write may also emit a modification for the .git
			// directory itself on Windows. It is not a worktree change.
			if name == r.dir || name == r.root {
				continue
			}
			if filepath.Dir(name) == r.dir {
				if suffix, ok := strings.CutPrefix(filepath.Base(name), cookiePrefix); ok && hexName(suffix, 32) && ev.Has(fsnotify.Create) {
					if e = writeCache(name+".reply", state); e != nil {
						return e
					}
				}
				continue
			}
			rel, e := filepath.Rel(r.root, name)
			if e != nil || !filepath.IsLocal(rel) {
				state.reset()
				continue
			}
			rel = filepath.ToSlash(rel)
			if reserved(filepath.Base(name)) || safeName(rel) != nil {
				state.reset()
				continue
			}
			if dirs[name] && (ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename)) {
				for d := range dirs {
					if name == d || strings.HasPrefix(d, name+string(filepath.Separator)) {
						delete(dirs, d)
						_ = watcher.Remove(d)
					}
				}
				state.reset()
				continue
			}
			if ev.Has(fsnotify.Create) {
				if st, e := os.Lstat(name); e == nil && st.IsDir() {
					state.reset()
					if e = add(name); e != nil && !os.IsNotExist(e) {
						return e
					}
					continue
				}
			}
			if isAttrPath(rel) || len(state.Changed) >= 65536 {
				state.reset()
			}
			state.Sequence++
			state.Changed[rel] = state.Sequence
		}
	}
}
func (r *repo) watchSnapshot() *watchLog {
	gen := r.running(monitorName)
	if gen == "" {
		return nil
	}
	p := r.file(cookiePrefix + nonce())
	f, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil
	}
	f.Close()
	defer os.Remove(p)
	defer os.Remove(p + ".reply")
	until := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(until) {
		var l watchLog
		if readCache(p+".reply", &l) && hexName(l.Epoch, 32) && l.Changed != nil {
			if r.running(monitorName) != gen {
				return nil
			}
			return &l
		}
		time.Sleep(3 * time.Millisecond)
	}
	return nil
}
func (r *repo) queryMonitor(token string, w io.Writer) error {
	l := r.watchSnapshot()
	if l == nil {
		_, e := io.WriteString(w, "disabled\x00/\x00")
		return e
	}
	if _, e := io.WriteString(w, l.token()+"\x00"); e != nil {
		return e
	}
	names := l.since(token)
	if names == nil {
		_, e := io.WriteString(w, "/\x00")
		return e
	}
	for _, n := range keys(names) {
		if _, e := io.WriteString(w, n+"\x00"); e != nil {
			return e
		}
	}
	return nil
}

// A dirty path must be rehashed until it is clean. The cache never
// participates in add, checkout, merge, reset, or transaction recovery.
type cleanCache struct {
	Token string
	Files map[string]string
}
type statusMonitor struct {
	previous cleanCache
	next     cleanCache
	changes  map[string]bool
	hits     int
}

func (r *repo) statusMonitor() *statusMonitor {
	if !r.boolean("core", "fsmonitor", true) {
		return nil
	}
	l := r.watchSnapshot()
	if l == nil {
		return nil
	}
	m := &statusMonitor{next: cleanCache{l.token(), map[string]string{}}}
	if readCache(r.servicePath(monitorName, "clean"), &m.previous) {
		if names := l.since(m.previous.Token); names != nil {
			m.changes = map[string]bool{}
			for p := range names {
				m.changes[r.pathKey(p)] = true
			}
		}
	}
	return m
}
func (m *statusMonitor) disk(r *repo, name string, prior entry) (entry, error) {
	if m == nil || prior.mode != 0100644 && prior.mode != 0100755 || r.checkPath(name) != nil {
		return r.disk(name, prior)
	}
	st, e := os.Lstat(r.work(name))
	if e != nil || !st.Mode().IsRegular() {
		return r.disk(name, prior)
	}
	a, e := r.attr.collect(name)
	if e != nil {
		return entry{}, e
	}
	attrs, e := json.Marshal(a)
	if e != nil {
		return entry{}, e
	}
	sig := fmt.Sprintf("%s/%d/%d/%d/%d/%t/%s/%s/%s", prior.id, prior.mode, st.Size(), st.ModTime().UnixNano(), st.Mode(), r.paths().fileMode, r.setting("core", "autocrlf"), r.setting("core", "eol"), attrs)
	if m.changes != nil && !m.changes[r.pathKey(name)] && m.previous.Files[name] == sig {
		m.hits++
		m.next.Files[name] = sig
		return prior, nil
	}
	now, e := r.disk(name, prior)
	if e == nil && prior == now {
		m.next.Files[name] = sig
	}
	return now, e
}
