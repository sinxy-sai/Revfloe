package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ErrNoMatch = errors.New("no matches")

func (r *repo) grepCommand(a []string, opt options, w io.Writer) error {
	end := len(a)
	if opt.has("--") {
		end, _ = strconv.Atoi(opt["--"])
	}
	pattern, ok := opt["-e"]
	if !ok {
		if len(a) == 0 {
			return errors.New("missing search pattern")
		}
		pattern = a[0]
		a = a[1:]
		end--
	}
	if opt.has("-F") || opt.has("--fixed-strings") {
		pattern = regexp.QuoteMeta(pattern)
	}
	if opt.has("-w") {
		pattern = "\\b(?:" + pattern + ")\\b"
	}
	if opt.has("-i") || opt.has("--ignore-case") {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return err
	}
	prefix := ""
	files := snapshot{}
	if end > 0 && len(a) > 0 && !opt.has("--cached") {
		if id, e := r.resolve(a[0]); e == nil {
			files, err = r.files(id)
			if err != nil {
				return err
			}
			prefix = a[0] + ":"
			a = a[1:]
		}
	}
	var idx *index
	if prefix == "" {
		if r.bare {
			return errors.New("grep in a bare repository requires a revision")
		}
		idx, err = r.readIndex()
		if err != nil {
			return err
		}
		for p := range idx.entries {
			files[p] = idx.normal(p).entry
		}
		if opt.has("--untracked") {
			if err = r.untracked(idx, false, false, true, func(p string) error { files[p] = entry{mode: 0100644}; return nil }); err != nil {
				return err
			}
		}
	}
	match, err := r.workSelection(a)
	if err != nil {
		return err
	}
	found := false
	for _, name := range keys(files) {
		e := files[name]
		if !match(name) || !regular(e) {
			continue
		}
		var data []byte
		if prefix != "" || opt.has("--cached") || idx.normal(name).skip {
			o, err := r.read(e.id)
			if err != nil {
				return err
			}
			data = o.data
		} else {
			if err = r.checkPath(name); err != nil {
				return err
			}
			st, err := os.Lstat(r.work(name))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if !st.Mode().IsRegular() {
				continue
			}
			data, err = os.ReadFile(r.work(name))
			if err != nil {
				return err
			}
		}
		binary := bytes.IndexByte(data, 0) >= 0
		if binary && opt.has("-I") {
			continue
		}
		count := 0
		display := prefix + name
		for i, row := range lines(data) {
			text := strings.TrimSuffix(row, "\n")
			if re.MatchString(text) == (opt.has("-v") || opt.has("--invert-match")) {
				continue
			}
			count++
			found = true
			if opt.has("-q") || opt.has("--quiet") {
				return nil
			}
			if opt.has("-l") || opt.has("--files-with-matches") {
				fmt.Fprintln(w, display)
				break
			}
			if opt.has("-c") || opt.has("--count") {
				continue
			}
			if binary {
				fmt.Fprintln(w, "Binary file", display, "matches")
				break
			}
			fmt.Fprint(w, display, ":")
			if opt.has("-n") || opt.has("--line-number") {
				fmt.Fprint(w, i+1, ":")
			}
			fmt.Fprintln(w, text)
		}
		if count > 0 && (opt.has("-c") || opt.has("--count")) {
			fmt.Fprintf(w, "%s:%d\n", display, count)
		}
	}
	if !found {
		return ErrNoMatch
	}
	return nil
}

type blameLine struct {
	id, path        string
	line            int
	author, summary string
	boundary        bool
}

// Map unchanged lines in the new file to coordinates in a parent. A line
// introduced in this change has no parent coordinate.
func unchangedLines(before, after []string) map[int]int {
	same := map[int]int{}
	i, j := 0, 0
	for _, edit := range lineEdits(before, after) {
		for i < edit.start {
			same[j] = i
			i++
			j++
		}
		i = edit.end
		j += len(edit.replacement)
	}
	for i < len(before) && j < len(after) {
		same[j] = i
		i++
		j++
	}
	return same
}
func (r *repo) blameCommand(a []string, opt options, w io.Writer) error {
	if len(a) < 1 || len(a) > 2 {
		return errors.New("blame [revision] -- file")
	}
	p, err := r.relative(a[len(a)-1])
	if err != nil {
		return err
	}
	rev := "HEAD"
	if len(a) == 2 {
		rev = a[0]
	}
	id, err := r.commitID(rev)
	if err != nil {
		return err
	}
	files, err := r.files(id)
	if err != nil {
		return err
	}
	e := files[p]
	if !blobMode(e.mode) {
		return errors.New("no file to blame")
	}
	o, err := r.read(e.id)
	if err != nil {
		return err
	}
	text := lines(o.data)
	current := text
	if len(a) == 1 && !r.bare {
		disk, b, err := r.readWork(p, e, false, false)
		if err != nil {
			return err
		}
		if disk.id != "" {
			current = lines(b)
		}
	}
	owners := make([]blameLine, len(current))
	start, end := 1, len(current)
	if opt.has("-L") {
		left, right, _ := strings.Cut(opt["-L"], ",")
		if left != "" {
			start, err = strconv.Atoi(left)
			if err != nil {
				return err
			}
		}
		if right != "" {
			end, err = strconv.Atoi(right)
			if err != nil {
				return err
			}
			if strings.HasPrefix(right, "+") {
				end += start - 1
			}
		}
		if start < 1 || start > end || end > len(current) {
			return errors.New("invalid line range")
		}
	}
	type task struct {
		id, p   string
		text    []string
		files   snapshot
		pending map[int]int
	}
	pending := map[int]int{}
	same := unchangedLines(text, current)
	for i := start - 1; i < end; i++ {
		if old, ok := same[i]; ok {
			pending[old] = i
		} else {
			owners[i] = blameLine{r.zero(), p, i + 1, "Not Committed Yet <not.committed.yet> 0 +0000", "working tree", false}
		}
	}
	queue := []task{{id, p, text, files, pending}}
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		c, err := r.getCommit(t.id)
		if err != nil {
			return err
		}
		for _, parent := range c.parents {
			if len(t.pending) == 0 {
				break
			}
			prev, err := r.files(parent)
			if err != nil {
				return err
			}
			oldPath := t.p
			if prev[oldPath].id == "" {
				moves, err := r.renames(prev, t.files, 50, "diff")
				if err != nil {
					return err
				}
				for _, m := range moves {
					if m.to == t.p {
						oldPath = m.from
						break
					}
				}
			}
			if !blobMode(prev[oldPath].mode) {
				continue
			}
			before := t.text
			pass := map[int]int{}
			if prev[oldPath].id == t.files[t.p].id {
				pass = t.pending
				t.pending = nil
			} else {
				old, err := r.read(prev[oldPath].id)
				if err != nil {
					return err
				}
				before = lines(old.data)
				for now, old := range unchangedLines(before, t.text) {
					if dst, ok := t.pending[now]; ok {
						pass[old] = dst
						delete(t.pending, now)
					}
				}
			}
			if len(pass) > 0 {
				queue = append(queue, task{parent, oldPath, before, prev, pass})
			}
		}
		for n, dst := range t.pending {
			owners[dst] = blameLine{t.id, t.p, n + 1, c.author, strings.Split(c.message, "\n")[0], len(c.parents) == 0}
		}
	}
	printed := map[string]bool{}
	for i := start - 1; i < end; i++ {
		v := owners[i]
		author, tail, _ := strings.Cut(v.author, " <")
		mail, stamp, _ := strings.Cut(tail, "> ")
		seconds, zone, _ := strings.Cut(stamp, " ")
		ts, _ := strconv.ParseInt(seconds, 10, 64)
		if opt.has("--porcelain") || opt.has("--line-porcelain") || opt.has("-p") {
			fmt.Fprintf(w, "%s %d %d 1\n", v.id, v.line, i+1)
			if !printed[v.id] || opt.has("--line-porcelain") {
				fmt.Fprintf(w, "author %s\nauthor-mail <%s>\nauthor-time %s\nauthor-tz %s\nsummary %s\n", author, mail, seconds, zone, v.summary)
				if v.boundary {
					fmt.Fprintln(w, "boundary")
				}
				fmt.Fprintln(w, "filename", v.path)
				printed[v.id] = true
			}
			fmt.Fprint(w, "\t")
		} else {
			if opt.has("-e") {
				author = "<" + mail + ">"
			}
			oid := v.id
			if !opt.has("-l") {
				oid = oid[:8]
			}
			if v.boundary && !opt.has("--root") {
				oid = "^" + oid[:len(oid)-1]
			}
			if opt.has("-s") {
				fmt.Fprintf(w, "%s %d) ", oid, i+1)
			} else {
				fmt.Fprintf(w, "%s (%s %s %d) ", oid, author, time.Unix(ts, 0).UTC().Format("2006-01-02 15:04:05 -0700"), i+1)
			}
		}
		fmt.Fprintln(w, strings.TrimSuffix(current[i], "\n"))
	}
	return nil
}
