package vcs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
)

func setSnapshotEntry(s snapshot, name string, e entry) {
	if e.id == "" {
		delete(s, name)
	} else {
		s[name] = e
	}
}
func (r *repo) captureStash(p string, e entry) (entry, error) {
	if _, err := r.watch(p, true); err != nil {
		return entry{}, err
	}
	next, raw, err := r.readWork(p, e, false, true)
	if err == nil && next.id != "" && next != e {
		next.id, err = r.put(object{"blob", raw})
	}
	return next, err
}

// The chosen and remaining patches have the same base. Applying the
// complementary edits avoids offset errors when earlier hunks add lines.
func (r *repo) splitStash(p string, base, disk entry, in *bufio.Reader, out io.Writer) (entry, entry, bool, error) {
	if disk == base {
		return base, disk, false, nil
	}
	old, err := r.blobText(base)
	if err != nil {
		return base, disk, false, err
	}
	newText, err := r.blobText(disk)
	if err != nil {
		return base, disk, false, err
	}
	fmt.Fprintf(out, "diff --git a/%s b/%s\n", p, p)
	ask := func(msg string) string {
		fmt.Fprint(out, msg)
		s, e := in.ReadString('\n')
		if e != nil && s == "" {
			return "q"
		}
		return strings.TrimSpace(s)
	}
	if !regular(base) || !regular(disk) || base.mode != disk.mode || strings.IndexByte(old, 0) >= 0 || strings.IndexByte(newText, 0) >= 0 {
		answer := ask("Stash entire change [y,n,q]? ")
		if answer == "y" || answer == "a" {
			return disk, base, false, nil
		}
		return base, disk, answer == "q", nil
	}
	src := lines([]byte(old))
	todo := hunks(len(src), shortest(src, lines([]byte(newText))), 3)
	var selected, remaining []lineEdit
	auto := ""
	quit := false
	for len(todo) > 0 {
		h := todo[0]
		todo = todo[1:]
		answer := auto
		if answer == "" {
			h.print(out, src, nil)
			answer = ask("Stash this hunk [y,n,q,a,d,s,?]? ")
		}
		switch answer {
		case "s":
			if len(h.edits) > 1 {
				todo = append(hunks(len(src), h.edits, 0), todo...)
				continue
			}
			fmt.Fprintln(out, "Cannot split a single change.")
			todo = append([]hunk{h}, todo...)
			continue
		case "q", "d":
			quit = answer == "q"
			auto = "n"
		case "a":
			auto = "y"
		case "y", "n":
		default:
			fmt.Fprintln(out, "y stash, n skip, q quit, a stash rest, d skip rest, s split")
			todo = append([]hunk{h}, todo...)
			continue
		}
		if answer == "a" || answer == "y" {
			selected = append(selected, h.edits...)
		} else {
			remaining = append(remaining, h.edits...)
		}
	}
	if len(selected) == 0 {
		return base, disk, quit, nil
	}
	if len(remaining) == 0 {
		return disk, base, quit, nil
	}
	materialize := func(edits []lineEdit) (entry, error) {
		var b strings.Builder
		pos := 0
		for _, ed := range edits {
			b.WriteString(strings.Join(src[pos:ed.start], ""))
			b.WriteString(strings.Join(ed.replacement, ""))
			pos = ed.end
		}
		b.WriteString(strings.Join(src[pos:], ""))
		id, e := r.put(object{"blob", []byte(b.String())})
		return entry{disk.mode, id}, e
	}
	picked, err := materialize(selected)
	if err != nil {
		return base, disk, false, err
	}
	left, err := materialize(remaining)
	return picked, left, quit, err
}

func (r *repo) restoreStashChanges(idx *index, current, result snapshot) error {
	changed := map[string]bool{}
	for p, e := range current {
		if result[p] != e && !idx.normal(p).skip {
			changed[p] = true
		}
	}
	for p, e := range result {
		if current[p] != e && !idx.normal(p).skip {
			changed[p] = true
		}
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	local := maps.Clone(current)
	for _, p := range keys(changed) {
		e := current[p]
		if e.id == "" || e.mode == 0160000 {
			continue
		}
		disk, err := r.captureStash(p, e)
		if err != nil {
			return err
		}
		setSnapshotEntry(local, p, disk)
	}
	if !maps.Equal(local, current) {
		merged, conflicts, err := r.mergeSnapshots(current, local, result, "Stashed changes")
		if err != nil {
			return err
		}
		if len(conflicts) > 0 {
			return errors.New("local changes would be overwritten by stash")
		}
		for p := range merged {
			if merged[p] != local[p] {
				changed[p] = true
			}
		}
		result = merged
	}
	return r.applyFiles(current, result, result, changed, func() error { return nil })
}
