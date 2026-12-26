package vcs

import (
	"bytes"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
)

func rrPath(p string) bool {
	parts := strings.Split(p, "/")
	return len(parts) == 3 && parts[0] == "rr-cache" && validOID(parts[1]) && (parts[2] == "preimage" || parts[2] == "postimage")
}
func (r *repo) rrEnabled() bool {
	s := r.setting("rerere", "enabled")
	return gitTrue(s) || s == "" && exists(r.file("rr-cache"))
}

// Only the sorted sides, terminated by NUL, identify a conflict. Context
// remains in the preimage to allow three-way reuse after nearby edits.
func canonicalRR(data []byte) (string, []byte) {
	h := sha1.New()
	var out, a, b bytes.Buffer
	state, width, count := 0, 0, 0
	for _, l := range lines(data) {
		marker := l[0]
		n := len(l) - len(strings.TrimLeft(l, string(marker)))
		if strings.ContainsRune("<|=>", rune(marker)) && n >= 3 && (n == len(l) || l[n] == ' ' || l[n] == '\n' || l[n] == '\t') {
			if state == 0 && marker == '<' {
				width = n
				state = 1
				continue
			}
			if width == n {
				if marker == '|' && state == 1 {
					state = 2
					continue
				}
				if marker == '=' && (state == 1 || state == 2) {
					state = 3
					continue
				}
				if marker == '>' && state == 3 {
					x, y := a.Bytes(), b.Bytes()
					if bytes.Compare(x, y) > 0 {
						x, y = y, x
					}
					h.Write(x)
					h.Write([]byte{0})
					h.Write(y)
					h.Write([]byte{0})
					out.WriteString(strings.Repeat("<", width) + "\n")
					out.Write(x)
					out.WriteString(strings.Repeat("=", width) + "\n")
					out.Write(y)
					out.WriteString(strings.Repeat(">", width) + "\n")
					a.Reset()
					b.Reset()
					state = 0
					count++
					continue
				}
			}
			if state != 0 {
				return "", nil
			}
		}
		switch state {
		case 0:
			out.WriteString(l)
		case 1:
			a.WriteString(l)
		case 3:
			b.WriteString(l)
		}
	}
	if state != 0 || count == 0 {
		return "", nil
	}
	return fmt.Sprintf("%x", h.Sum(nil)), out.Bytes()
}
func (r *repo) rrPending() (map[string]string, error) {
	c, e := r.watch("MERGE_RR", false)
	if e != nil {
		return nil, e
	}
	pending := map[string]string{}
	for _, s := range strings.Split(string(c.After.data), "\x00") {
		if s == "" {
			continue
		}
		id, p, _ := strings.Cut(s, "\t")
		if !validOID(id) || r.validatePath(p) != nil {
			return nil, errors.New("invalid MERGE_RR")
		}
		pending[p] = id
	}
	return pending, nil
}
func (r *repo) rrSave(pending map[string]string) error {
	var b bytes.Buffer
	for _, p := range keys(pending) {
		fmt.Fprintf(&b, "%s\t%s\x00", pending[p], p)
	}
	return r.setMeta("MERGE_RR", b.Bytes())
}
func (r *repo) reuseRR(files snapshot, conflicts map[string][]record) (map[string][]record, error) {
	if !r.rrEnabled() {
		return conflicts, nil
	}
	pending := map[string]string{}
	left := maps.Clone(conflicts)
	for _, p := range keys(conflicts) {
		if !regular(files[p]) {
			continue
		}
		file, e := r.read(files[p].id)
		if e != nil {
			return nil, e
		}
		id, pre := canonicalRR(file.data)
		if id == "" {
			continue
		}
		base := "rr-cache/" + id + "/"
		old, e := r.watch(base+"preimage", false)
		if e != nil {
			return nil, e
		}
		saved, e := r.watch(base+"postimage", false)
		if e != nil {
			return nil, e
		}
		if saved.After.Hash != "" && old.After.Hash != "" {
			merged, ok := mergeLines(old.After.data, pre, saved.After.data)
			if ok {
				blob, e := r.put(object{"blob", merged})
				if e != nil {
					return nil, e
				}
				files[p] = entry{files[p].mode, blob}
				if gitTrue(r.setting("rerere", "autoupdate")) {
					delete(left, p)
				}
				continue
			}
			continue
		}
		if e = r.setMeta(base+"preimage", pre); e != nil {
			return nil, e
		}
		pending[p] = id
	}
	return left, r.rrSave(pending)
}
func (r *repo) recordRR(idx *index, work bool) error {
	if !r.rrEnabled() || !exists(r.file("MERGE_RR")) {
		return nil
	}
	pending, e := r.rrPending()
	if e != nil {
		return e
	}
	for p, id := range pending {
		file := idx.normal(p).entry
		var data []byte
		if work {
			if _, e = r.watch(p, true); e != nil {
				return e
			}
			file, data, e = r.readWork(p, file, false, false)
			if e != nil {
				return e
			}
		} else if regular(file) {
			obj, e := r.read(file.id)
			if e != nil {
				return e
			}
			data = obj.data
		}
		if !regular(file) {
			continue
		}
		if k, _ := canonicalRR(data); k != "" {
			continue
		}
		if e = r.setMeta("rr-cache/"+id+"/postimage", append([]byte{}, data...)); e != nil {
			return e
		}
		delete(pending, p)
	}
	return r.rrSave(pending)
}

// A manual invocation can also adopt conflicts created by Git or those
// already present when rerere was enabled. Never overwrite a hand edit.
func (r *repo) rerereWork(idx *index) error {
	if !r.rrEnabled() {
		return nil
	}
	if e := r.recordRR(idx, true); e != nil {
		return e
	}
	pending, e := r.rrPending()
	if e != nil {
		return e
	}
	files := snapshot{}
	conflicts := map[string][]record{}
	for p, list := range idx.entries {
		if len(list) == 0 || list[0].stage == 0 || pending[p] != "" {
			continue
		}
		versions := indexStages(list)
		if !regular(versions[1]) || !regular(versions[2]) {
			continue
		}
		if _, e = r.watch(p, true); e != nil {
			return e
		}
		file, data, e := r.readWork(p, versions[1], false, false)
		if e != nil {
			return e
		}
		if !regular(file) {
			continue
		}
		id, _ := canonicalRR(data)
		if id == "" {
			continue
		}
		if _, e = r.put(object{"blob", data}); e != nil {
			return e
		}
		files[p] = file
		conflicts[p] = list
	}
	if len(conflicts) == 0 {
		return nil
	}
	before := maps.Clone(files)
	unresolved, e := r.reuseRR(files, conflicts)
	if e != nil {
		return e
	}
	extra, e := r.rrPending()
	if e != nil {
		return e
	}
	maps.Copy(pending, extra)
	if e = r.rrSave(pending); e != nil {
		return e
	}
	stage := false
	changed := map[string]bool{}
	for p, x := range files {
		if x != before[p] {
			changed[p] = true
		}
		if len(unresolved[p]) == 0 {
			idx.resolve(p)
			idx.entries[p] = []record{{entry: x}}
			stage = true
		}
	}
	return r.applyFiles(before, files, idx.attrSource(), changed, func() error {
		if stage {
			return r.saveIndex(idx)
		}
		return nil
	})
}
func (r *repo) rerere(args []string, o options, w io.Writer) error {
	op := ""
	if len(args) > 0 {
		op = args[0]
		args = args[1:]
	}
	if op != "forget" && len(args) > 0 {
		return errors.New("unexpected rerere arguments")
	}
	pending, e := r.rrPending()
	if e != nil {
		return e
	}
	idx, e := r.readIndex()
	if e != nil {
		return e
	}
	switch op {
	case "remaining":
		for p, list := range idx.entries {
			if len(list) > 0 && list[0].stage > 0 {
				if _, ok := pending[p]; !ok {
					_, data, e := r.readWork(p, list[0].entry, false, false)
					if e != nil {
						return e
					}
					if id, _ := canonicalRR(data); id != "" || !regular(list[0].entry) || len(list) < 2 {
						pending[p] = id
					}
				}
			}
		}
		fallthrough
	case "status":
		for _, p := range keys(pending) {
			fmt.Fprintln(w, p)
		}
	case "clear":
		return r.setMeta("MERGE_RR", nil)
	case "diff":
		for _, p := range keys(pending) {
			pre, e := r.watch("rr-cache/"+pending[p]+"/preimage", false)
			if e != nil {
				return e
			}
			_, data, e := r.readWork(p, entry{}, false, false)
			if e != nil {
				return e
			}
			old := lines(pre.Before.data)
			fmt.Fprintln(w, "--- a/"+p+"\n+++ b/"+p)
			for _, h := range hunks(len(old), shortest(old, lines(data)), 3) {
				h.print(w, old, nil)
			}
		}
	case "forget":
		if len(args) == 0 {
			return errors.New("specify a path")
		}
		for _, arg := range args {
			p, e := r.relative(arg)
			if e != nil {
				return e
			}
			id := pending[p]
			if id == "" {
				list := idx.entries[p]
				if len(list) == 0 || list[0].stage == 0 {
					list = idx.undo[p]
				}
				if len(list) == 0 {
					return fmt.Errorf("no recorded conflict for %s", p)
				}
				cfg, e := r.mergeSettings("theirs", nil)
				if e != nil {
					return e
				}
				file, _, e := r.mergeFile(indexStages(list), nil, cfg.text)
				if e != nil {
					return e
				}
				obj, e := r.read(file.id)
				if e != nil {
					return e
				}
				id, _ = canonicalRR(obj.data)
				if id == "" {
					return errors.New("no conflict markers")
				}
			}
			if e = r.setMeta("rr-cache/"+id+"/postimage", nil); e != nil {
				return e
			}
			pending[p] = id
		}
		return r.rrSave(pending)
	case "":
		return r.rerereWork(idx)
	default:
		return errors.New("unknown rerere action")
	}
	return nil
}
