package vcs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

func (r *repo) interactiveIndex(cmd string, args []string, o options, in io.Reader, w io.Writer) error {
	for k := range o {
		switch k {
		case "-p", "--patch", "--interactive", "-i", "--", "-S", "--staged", "--source", "-s":
		default:
			return fmt.Errorf("unsupported interactive option %s", k)
		}
	}
	if cmd == "restore" && !o.has("-S") && !o.has("--staged") {
		return errors.New("use restore --staged --patch to unstage changes")
	}
	source := "HEAD"
	if cmd == "restore" {
		source = o.get("--source", o.get("-s", "HEAD"))
	}
	if cmd == "reset" {
		split := -1
		if o.has("--") {
			split, _ = strconv.Atoi(o["--"])
			if split > 1 {
				return errors.New("specify one reset source")
			}
		}
		if len(args) > 0 && split != 0 {
			if _, e := r.resolve(args[0]); e == nil || split == 1 {
				source, args = args[0], args[1:]
			}
		}
	}
	idx, e := r.readIndex()
	if e != nil {
		return e
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	var paths []string
	for _, p := range args {
		x, e := r.relative(p)
		if e != nil {
			return e
		}
		paths = append(paths, r.pathKey(x))
	}
	reader := bufio.NewReader(in)
	ask := func(prompt string) string {
		fmt.Fprint(w, prompt)
		s, err := reader.ReadString('\n')
		if err != nil && s == "" {
			return "q"
		}
		return strings.TrimSpace(s)
	}
	if o.has("-i") || o.has("--interactive") {
		selected, action, e := r.indexMenu(idx, args, ask, w)
		if e != nil || len(selected) == 0 {
			return e
		}
		paths = nil
		for _, p := range selected {
			paths = append(paths, r.pathKey(p))
		}
		if action == "revert" {
			cmd = "reset"
		}
		if action == "update" || action == "untracked" {
			for i, p := range selected {
				selected[i] = r.work(p)
			}
			return r.add(selected, options{})
		}
	}
	verb := "Stage"
	var target snapshot
	candidates := map[string]bool{}
	for p := range idx.entries {
		candidates[p] = true
	}
	if cmd != "add" {
		verb = "Unstage"
		id, e := r.resolve(source)
		if e != nil {
			return e
		}
		target, e = r.files(id)
		if e != nil {
			return e
		}
		for p := range target {
			candidates[p] = true
		}
	}
	dirty, quit := false, false
	for _, p := range keys(candidates) {
		rec := idx.normal(p)
		if quit {
			break
		}
		match := len(paths) == 0
		key := r.pathKey(p)
		for _, v := range paths {
			glob, _ := path.Match(v, key)
			if v == "" || v == key || glob || strings.HasPrefix(key, v+"/") {
				match = true
			}
		}
		if !match || rec.skip || rec.assume {
			continue
		}
		if len(idx.entries[p]) > 0 && (rec.stage != 0 || rec.id == "") {
			fmt.Fprintln(w, "Unmerged path", p)
			continue
		}
		if e = r.checkPath(p); e != nil {
			return e
		}
		var next entry
		var data []byte
		if cmd == "add" {
			if _, e = r.watch(p, true); e != nil {
				return e
			}
			next, data, e = r.readWork(p, rec.entry, false, true)
		} else {
			next = target[p]
			var s string
			s, e = r.blobText(next)
			data = []byte(s)
		}
		if e != nil {
			return e
		}
		if next == rec.entry && !rec.intent {
			continue
		}
		prev, e := r.blobText(rec.entry)
		if e != nil {
			return e
		}
		fmt.Fprintln(w, "diff --git a/"+p+" b/"+p)
		selected, mode := false, rec.mode
		if strings.IndexByte(prev, 0) >= 0 || strings.IndexByte(string(data), 0) >= 0 || !regular(rec.entry) || next.id != "" && !regular(next) || next.id == "" || len(data) == 0 && len(prev) == 0 {
			switch ask(verb + " entire change [y,n,q]? ") {
			case "y", "a":
				selected = true
				mode = next.mode
			case "q":
				quit = true
			}
		} else {
			if next.mode != mode {
				fmt.Fprintf(w, "old mode %o\nnew mode %o\n", mode, next.mode)
				switch ask(verb + " mode change [y,n,q]? ") {
				case "y":
					mode = next.mode
					selected = true
				case "q":
					quit = true
				}
			}
			old := lines([]byte(prev))
			todo := hunks(len(old), shortest(old, lines(data)), 3)
			all := false
			pos := 0
			var result strings.Builder
			for len(todo) > 0 && !quit {
				h := todo[0]
				todo = todo[1:]
				answer := "y"
				if !all {
					h.print(w, old, nil)
					answer = ask(verb + " this hunk [y,n,q,a,d,s,e,?]? ")
				}
				switch answer {
				case "q":
					quit = true
					continue
				case "d":
					todo = nil
					continue
				case "n":
					continue
				case "s":
					if len(h.edits) > 1 {
						var split []hunk
						offset := h.next - h.start
						for _, ed := range h.edits {
							x := hunks(len(old), []lineEdit{ed}, 0)[0]
							x.next += offset
							offset += len(ed.replacement) - (ed.end - ed.start)
							split = append(split, x)
						}
						todo = append(split, todo...)
						continue
					}
					fmt.Fprintln(w, "Cannot split a single change.")
					todo = append([]hunk{h}, todo...)
					continue
				case "a":
					all = true
				case "e":
					var patch strings.Builder
					h.print(&patch, old, nil)
					edited, e := r.editText(false, patch.String(), false)
					if e != nil {
						return e
					}
					if strings.TrimSpace(edited) == "" {
						continue
					}
					ll := lines([]byte(edited))
					if len(ll) < 2 || !strings.HasPrefix(ll[0], "@@") {
						return errors.New("invalid edited hunk")
					}
					a, b, e := hunkLines(ll[1:])
					if e != nil {
						return e
					}
					if strings.Join(a, "") != strings.Join(old[h.start:h.end], "") {
						return errors.New("edited hunk changes original context")
					}
					h.edits = []lineEdit{{h.start, h.end, b}}
				case "y":
				default:
					fmt.Fprintln(w, "y stage, n skip, q quit, a stage rest of file, d skip rest, s split, e edit")
					todo = append([]hunk{h}, todo...)
					continue
				}
				selected = true
				for _, ed := range h.edits {
					result.WriteString(strings.Join(old[pos:ed.start], ""))
					result.WriteString(strings.Join(ed.replacement, ""))
					pos = ed.end
				}
			}
			result.WriteString(strings.Join(old[pos:], ""))
			data = []byte(result.String())
		}
		if !selected {
			continue
		}
		idx.resolve(p)
		dirty = true
		if next.id != "" {
			if mode != 0160000 {
				next.id, e = r.put(object{"blob", data})
				if e != nil {
					return e
				}
			}
			idx.entries[p] = []record{{entry: entry{mode, next.id}}}
		}
	}
	if dirty {
		if e = r.recordRR(idx, false); e != nil {
			return e
		}
		return r.saveIndex(idx)
	}
	return nil
}

// Interactive mode selects files before the hunk loop. A single update is
// published at the end, including when the user quits part way through.
func (r *repo) indexMenu(idx *index, args []string, ask func(string) string, w io.Writer) ([]string, string, error) {
	match, e := r.workSelection(args)
	if e != nil {
		return nil, "", e
	}
	_, tip, e := r.head()
	if e != nil {
		return nil, "", e
	}
	head, e := r.files(tip)
	if e != nil {
		return nil, "", e
	}
	staged, e := idx.state()
	if e != nil {
		return nil, "", e
	}
	candidates := map[string]bool{}
	for _, p := range affectedPaths(head, staged, nil) {
		if match(p) {
			candidates[p] = true
		}
	}
	for p, x := range staged {
		if !match(p) || idx.normal(p).skip || idx.normal(p).assume {
			continue
		}
		y, e := r.disk(p, x)
		if e != nil {
			return nil, "", e
		}
		if x != y {
			candidates[p] = true
		}
	}
	for {
		paths := keys(candidates)
		for i, p := range paths {
			fmt.Fprintf(w, "%d  %s\n", i+1, p)
		}
		k := ask("1 status  2 update  3 revert  4 add untracked  5 patch  6 diff  7 quit\nWhat now? ")
		var action string
		switch k {
		case "q", "7", "quit", "":
			return nil, "", nil
		case "1", "s", "status":
			if e = r.status(w, options{"-s": ""}); e != nil {
				return nil, "", e
			}
			continue
		case "2", "u", "update":
			action = "update"
		case "3", "r", "revert":
			action = "revert"
		case "4", "a", "add":
			paths = nil
			action = "untracked"
			if e = r.untracked(idx, false, false, true, func(p string) error {
				if match(p) {
					paths = append(paths, p)
					fmt.Fprintf(w, "%d  %s\n", len(paths), p)
				}
				return nil
			}); e != nil {
				return nil, "", e
			}
		case "5", "p", "patch":
			action = "patch"
		case "6", "d", "diff":
			if e = r.diff(w, options{"--cached": ""}, nil); e != nil {
				return nil, "", e
			}
			continue
		default:
			continue
		}
		if len(paths) == 0 {
			continue
		}
		choice := ask("Select file numbers or * for all: ")
		if choice == "*" {
			return paths, action, nil
		}
		var selected []string
		for _, v := range strings.Fields(strings.ReplaceAll(choice, ",", " ")) {
			n, e := strconv.Atoi(v)
			if e != nil || n <= 0 || n > len(paths) {
				return nil, "", errors.New("invalid file selection")
			}
			selected = append(selected, paths[n-1])
		}
		if len(selected) > 0 {
			return selected, action, nil
		}
	}
}
