package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type logEntry struct {
	old, new, identity, message string
	stamp                       int64
}

func logID(id string) string {
	if id == "" {
		return zeroID
	}
	return id
}

func (e logEntry) line() string {
	msg := ""
	if e.message != "" {
		msg = "\t" + e.message
	}
	return e.old + " " + e.new + " " + e.identity + msg + "\n"
}

func parseLog(data []byte) ([]logEntry, error) {
	var result []logEntry
	for len(data) > 0 {
		line, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok || bytes.IndexByte(line, 0) >= 0 {
			return nil, errors.New("incomplete reflog record")
		}
		data = rest
		header, msg, _ := strings.Cut(string(line), "\t")
		old, tail, _ := strings.Cut(header, " ")
		next, who, _ := strings.Cut(tail, " ")
		parts := strings.Fields(who)
		if !validOID(old) || !validOID(next) || len(parts) < 3 || !strings.Contains(who, "<") || !strings.Contains(who, "> ") {
			return nil, errors.New("invalid reflog record")
		}
		zone := parts[len(parts)-1]
		if len(zone) != 5 || (zone[0] != '+' && zone[0] != '-') || strings.Trim(zone[1:], "0123456789") != "" {
			return nil, errors.New("invalid reflog timezone")
		}
		stamp, err := strconv.ParseInt(parts[len(parts)-2], 10, 64)
		if err != nil {
			return nil, errors.New("invalid reflog timestamp")
		}
		result = append(result, logEntry{old, next, who, msg, stamp})
	}
	return result, nil
}

func (r *repo) logEnabled(ref string) bool {
	if r.tables {
		if _, e := r.refBytes("logs/" + ref); e == nil {
			return true
		}
	}
	if exists(r.file("logs/" + ref)) {
		return true
	}
	switch strings.ToLower(r.setting("core", "logallrefupdates")) {
	case "false", "0", "off", "no":
		return false
	case "always":
		return true
	case "":
		if r.bare {
			return false
		}
	}
	return ref == "HEAD" || strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/remotes/") || strings.HasPrefix(ref, "refs/notes/")
}

func (r *repo) appendLog(ref, old, next, msg string, force bool) error {
	if err := validRef(ref); err != nil {
		return err
	}
	if !force && !r.logEnabled(ref) {
		return nil
	}
	if old == "" && next == "" {
		return nil
	}
	c, err := r.watch("logs/"+ref, false)
	if err != nil {
		return err
	}
	if len(c.After.data) > 0 && c.After.data[len(c.After.data)-1] != '\n' {
		return fmt.Errorf("incomplete reflog for %s", ref)
	}
	who, err := r.signature("COMMITTER")
	if err != nil {
		// Switching, fetching and cloning must work before author setup.
		now := time.Now()
		who = fmt.Sprintf("Revfloe <revfloe@localhost> %d %s", now.Unix(), now.Format("-0700"))
	}
	if strings.ContainsAny(who, "\x00\t\r\n") || strings.ContainsRune(msg, 0) {
		return errors.New("invalid reflog identity or message")
	}
	line := logEntry{old: r.logOID(old), new: r.logOID(next), identity: who, message: strings.Join(strings.Fields(msg), " ")}.line()
	return r.setMeta(c.Name, append(bytes.Clone(c.After.data), line...))
}

func (r *repo) expectRef(ref, old string) error {
	if strings.HasPrefix(ref, headsPrefix) {
		if err := r.branchAvailable(ref); err != nil {
			return err
		}
	}
	if err := validRef(ref); err != nil {
		return err
	}
	c, err := r.watch(ref, false)
	if err != nil {
		return err
	}
	if ref != "HEAD" && bytes.HasPrefix(c.Before.data, []byte("ref: ")) {
		return fmt.Errorf("refusing indirect ref %s", ref)
	}
	current, err := r.ref(ref)
	if err != nil {
		return err
	}
	if current != old {
		return fmt.Errorf("%s changed or already exists", ref)
	}
	return nil
}

func (r *repo) update(ref, old, next, msg string) error {
	return r.mutate("update-ref", func() error { return r.moveRef(ref, old, next, msg, true) })
}

func (r *repo) moveRef(ref, old, next, msg string, follow bool) error {
	if !r.validID(next) {
		return errors.New("invalid target object id")
	}
	if err := r.expectRef(ref, old); err != nil {
		return err
	}
	head, _, err := r.head()
	if err != nil {
		return err
	}
	if ref == "HEAD" && head != "HEAD" {
		return errors.New("cannot replace symbolic HEAD with a ref update")
	}
	if err = r.setMeta(ref, []byte(next+"\n")); err != nil {
		return err
	}
	if err = r.appendLog(ref, old, next, msg, false); err != nil {
		return err
	}
	if follow && ref != "HEAD" && head == ref {
		return r.appendLog("HEAD", old, next, msg, false)
	}
	return nil
}

func (r *repo) setHead(ref, old, next, msg string) error {
	if err := validRef(ref); err != nil {
		return err
	}
	data := "ref: " + ref
	if ref == "HEAD" {
		if !r.validID(next) {
			return errors.New("invalid detached HEAD")
		}
		data = next
	} else {
		c, err := r.watch(ref, false)
		if err != nil {
			return err
		}
		if c.Before.equal(c.After) {
			current, err := r.ref(ref)
			if err != nil {
				return err
			}
			if current != next {
				return fmt.Errorf("branch %s changed", ref)
			}
		}
	}
	if err := r.setMeta("HEAD", []byte(data+"\n")); err != nil {
		return err
	}
	return r.appendLog("HEAD", old, next, msg, false)
}

func (r *repo) logNames() ([]string, error) {
	if r.tables {
		t, e := r.refStack()
		if e != nil {
			return nil, e
		}
		seen := map[string]bool{}
		for k := range t.logs {
			name, _, _ := strings.Cut(k, "\x00")
			if validRef(name) == nil {
				seen[name] = true
			}
		}
		return keys(seen), nil
	}
	root := r.file("logs")
	if !exists(root) {
		return nil, nil
	}
	var result []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasSuffix(p, ".lock") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		ref := filepath.ToSlash(rel)
		if validRef(ref) != nil || !d.Type().IsRegular() {
			return fmt.Errorf("invalid reflog path %q", ref)
		}
		result = append(result, ref)
		return nil
	})
	return result, err
}

func (r *repo) logName(name string) (string, error) {
	if name == "" {
		ref, _, err := r.head()
		if err != nil {
			return "", err
		}
		name = ref
	}
	if name == "stash" {
		name = "refs/stash"
	}
	if name == "@" {
		name = "HEAD"
	}
	names := []string{name}
	if name != "HEAD" && !strings.HasPrefix(name, "refs/") {
		names = []string{"refs/heads/" + name, "refs/remotes/" + name, "refs/tags/" + name}
	}
	for _, ref := range names {
		if validRef(ref) != nil {
			continue
		}
		if r.tables {
			if _, e := r.refBytes("logs/" + ref); e == nil {
				return ref, nil
			}
			continue
		}
		p, err := r.txPath("logs/"+ref, false)
		if err != nil {
			return "", err
		}
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			return ref, nil
		}
	}
	return "", fmt.Errorf("no reflog for %s", name)
}

func (r *repo) readLog(ref string) ([]logEntry, error) {
	if err := validRef(ref); err != nil {
		return nil, err
	}
	if r.tables {
		raw, err := r.refBytes("logs/" + ref)
		if err != nil {
			return nil, err
		}
		return parseLog(raw)
	}
	path, err := r.txPath("logs/"+ref, false)
	if err != nil {
		return nil, err
	}
	im, err := snapshotFile(path)
	if err != nil {
		return nil, err
	}
	if im.Hash == "" {
		return nil, fmt.Errorf("missing reflog for %s", ref)
	}
	if r.tx != nil {
		if err = r.expect("logs/"+ref, im.data); err != nil {
			return nil, err
		}
	}
	return parseLog(im.data)
}

func logTime(s string, now time.Time) (int64, error) {
	s = strings.TrimSpace(s)
	switch s {
	case "never":
		return -1, nil
	case "now", "all":
		return now.Unix(), nil
	case "yesterday":
		return now.AddDate(0, 0, -1).Unix(), nil
	}
	if t, err := strconv.ParseInt(s, 10, 64); err == nil && t >= 0 {
		return t, nil
	}
	for _, format := range []string{time.RFC3339, "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(format, s, time.Local); err == nil {
			return t.Unix(), nil
		}
	}
	fields := strings.Fields(strings.ReplaceAll(s, ".", " "))
	if len(fields) == 3 && fields[2] == "ago" {
		n, err := strconv.Atoi(fields[0])
		if err == nil && n >= 0 && n <= 100000 {
			switch strings.TrimSuffix(fields[1], "s") {
			case "second":
				return now.Add(-time.Duration(n) * time.Second).Unix(), nil
			case "minute":
				return now.Add(-time.Duration(n) * time.Minute).Unix(), nil
			case "hour":
				return now.Add(-time.Duration(n) * time.Hour).Unix(), nil
			case "day":
				return now.AddDate(0, 0, -n).Unix(), nil
			case "week":
				return now.AddDate(0, 0, -7*n).Unix(), nil
			case "month":
				return now.AddDate(0, -n, 0).Unix(), nil
			case "year":
				return now.AddDate(-n, 0, 0).Unix(), nil
			}
		}
	}
	return 0, fmt.Errorf("invalid reflog date %q", s)
}

func splitSelector(s string) (string, string, error) {
	name, rest, ok := strings.Cut(s, "@{")
	if !ok || !strings.HasSuffix(rest, "}") || len(rest) < 2 {
		return "", "", fmt.Errorf("invalid reflog selector %q", s)
	}
	return name, rest[:len(rest)-1], nil
}

func (r *repo) resolveLog(s string) (string, error) {
	name, selector, err := splitSelector(s)
	if err != nil {
		return "", err
	}
	if name == "" && strings.HasPrefix(selector, "-") {
		_, id, err := r.previousCheckout(s)
		return id, err
	}
	ref, err := r.logName(name)
	if err != nil {
		return "", err
	}
	entries, err := r.readLog(ref)
	if err != nil {
		return "", err
	}
	if n, e := strconv.Atoi(selector); e == nil {
		if n >= 0 && n < len(entries) {
			return entries[len(entries)-1-n].new, nil
		}
		if n == len(entries) && n > 0 && entries[0].old != r.zero() {
			return entries[0].old, nil
		}
	} else {
		date, err := logTime(selector, time.Now())
		if err != nil {
			return "", err
		}
		for i := len(entries) - 1; i >= 0; i-- {
			if entries[i].stamp <= date {
				return entries[i].new, nil
			}
		}
		if len(entries) > 0 {
			if entries[0].old != r.zero() {
				return entries[0].old, nil
			}
			return entries[0].new, nil
		}
	}
	return "", fmt.Errorf("reflog selector out of range: %s", s)
}

func (r *repo) previousCheckout(expr string) (string, string, error) {
	name, selector, err := splitSelector(expr)
	if err != nil || name != "" || !strings.HasPrefix(selector, "-") {
		return "", "", errors.New("invalid previous checkout")
	}
	n, err := strconv.Atoi(selector[1:])
	if err != nil || n < 1 {
		return "", "", errors.New("invalid checkout number")
	}
	entries, err := r.readLog("HEAD")
	if err != nil {
		return "", "", err
	}
	const prefix = "checkout: moving from "
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if !strings.HasPrefix(e.message, prefix) {
			continue
		}
		n--
		if n != 0 {
			continue
		}
		src, _, ok := strings.Cut(strings.TrimPrefix(e.message, prefix), " to ")
		if ok && validRef("refs/heads/"+src) == nil {
			id, err := r.ref("refs/heads/" + src)
			if err != nil {
				return "", "", err
			}
			if id != "" {
				return src, id, nil
			}
		}
		if e.old != r.zero() {
			return "", e.old, nil
		}
	}
	return "", "", fmt.Errorf("no previous checkout for %s", expr)
}
