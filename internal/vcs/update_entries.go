package vcs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

func (r *repo) updateEntries(idx *index, paths []string, o options) error {
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	if o.has("--index-info") && o.has("--stdin") || o.has("--cacheinfo") && (o.has("--index-info") || o.has("--stdin")) {
		return errors.New("choose one index input mode")
	}
	for k := range o {
		switch k {
		case "--index-info", "--cacheinfo", "--stdin", "--refresh", "--add", "--remove", "--replace", "--force-remove", "-z", "--quiet", "-q":
		default:
			return fmt.Errorf("incompatible with %s", k)
		}
	}
	// --replace resolves file/directory collisions in the index only.
	clearConflicts := func(name string) {
		if !o.has("--replace") {
			return
		}
		for p := range idx.entries {
			if strings.HasPrefix(p, name+"/") || strings.HasPrefix(name, p+"/") {
				idx.resolve(p)
			}
		}
	}
	info := func(name, mode, id string, stage int) error {
		p, e := r.relative(name)
		if e != nil {
			return e
		}
		if e = r.checkPath(p); e != nil {
			return e
		}
		n, e := strconv.ParseUint(mode, 8, 32)
		if e != nil || !r.validID(id) || stage < 0 || stage > 3 {
			return errors.New("invalid cache entry")
		}
		if n == 0 {
			idx.resolve(p)
			return nil
		}
		v := record{entry: entry{uint32(n), strings.ToLower(id)}, stage: stage}
		if err := checkRecord(v); err != nil {
			return err
		}
		if stage == 0 {
			clearConflicts(p)
			idx.resolve(p)
			idx.entries[p] = []record{v}
			return nil
		}
		list := idx.entries[p]
		if len(list) > 0 && list[0].stage == 0 {
			list = nil
		}
		for i, prev := range list {
			if prev.stage == stage {
				list[i] = v
				return nil
			}
		}
		idx.entries[p] = append(list, v)
		return nil
	}
	if o.has("--cacheinfo") {
		pieces := strings.SplitN(o["--cacheinfo"], ",", 3)
		if len(pieces) == 1 && len(paths) == 2 {
			pieces = append(pieces, paths...)
		} else if len(paths) != 0 {
			return errors.New("unexpected path with --cacheinfo")
		}
		if len(pieces) != 3 {
			return errors.New("expected mode,object,path")
		}
		if !o.has("--add") {
			p, e := r.relative(pieces[2])
			if e != nil || len(idx.entries[p]) == 0 {
				return errors.New("use --add for new paths")
			}
		}
		if e := info(pieces[2], pieces[0], pieces[1], 0); e != nil {
			return e
		}
		return r.saveIndex(idx)
	}
	if o.has("--index-info") || o.has("--stdin") {
		if len(paths) > 0 {
			return errors.New("unexpected paths with stdin")
		}
		br := bufio.NewReader(os.Stdin)
		sep := byte('\n')
		if o.has("-z") {
			sep = 0
		}
		for {
			raw, e := br.ReadString(sep)
			if e != nil && !errors.Is(e, io.EOF) {
				return e
			}
			if raw == "" {
				break
			}
			raw = strings.TrimSuffix(raw, string(sep))
			if !o.has("--index-info") {
				paths = append(paths, raw)
				continue
			}
			left, name, ok := strings.Cut(raw, "\t")
			fields := strings.Fields(left)
			if !ok || len(fields) < 2 || len(fields) > 3 {
				return errors.New("invalid --index-info input")
			}
			if sep != 0 && strings.HasPrefix(name, "\"") {
				var er error
				name, er = strconv.Unquote(name)
				if er != nil {
					return er
				}
			}
			stage := 0
			oid := fields[1]
			if len(fields) == 3 {
				if r.validID(fields[2]) {
					oid = fields[2]
				} else {
					var er error
					stage, er = strconv.Atoi(fields[2])
					if er != nil {
						return er
					}
				}
			}
			if e = info(name, fields[0], oid, stage); e != nil {
				return e
			}
		}
	}
	if o.has("--refresh") && len(paths) == 0 {
		for _, p := range keys(idx.entries) {
			paths = append(paths, r.work(p))
		}
	}
	for _, name := range paths {
		p, e := r.relative(name)
		if e != nil {
			return e
		}
		if e = r.checkPath(p); e != nil {
			return e
		}
		if o.has("--force-remove") {
			idx.resolve(p)
			continue
		}
		rec := idx.normal(p)
		if rec.skip || rec.assume {
			continue
		}
		if rec.id == "" && !o.has("--add") {
			return fmt.Errorf("use --add for %s", p)
		}
		if rec.mode != 0160000 {
			if _, e = r.watch(p, true); e != nil {
				return e
			}
		}
		item, b, e := r.readWork(p, rec.entry, false, true)
		if e != nil {
			return e
		}
		if o.has("--refresh") && item != rec.entry {
			if o.has("-q") || o.has("--quiet") {
				continue
			}
			return fmt.Errorf("%s: needs update", p)
		}
		if item.id == "" && !o.has("--remove") {
			return fmt.Errorf("use --remove for %s", p)
		}
		idx.resolve(p)
		if item.id != "" {
			if item.mode != 0160000 {
				if _, e = r.put(object{"blob", b}); e != nil {
					return e
				}
			}
			clearConflicts(p)
			idx.entries[p] = []record{r.record(p, item)}
		}
	}
	return r.saveIndex(idx)
}
