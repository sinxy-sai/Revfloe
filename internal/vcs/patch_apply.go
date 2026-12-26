package vcs

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
)

func patchData(args []string) ([]string, error) {
	if len(args) == 0 {
		args = []string{"-"}
	}
	var result []string
	for _, name := range args {
		var src io.Reader = os.Stdin
		if name != "-" {
			f, e := os.Open(name)
			if e != nil {
				return nil, e
			}
			src = f
		}
		b, e := io.ReadAll(io.LimitReader(src, maxObject+1))
		if name != "-" {
			src.(*os.File).Close()
		}
		if e != nil {
			return nil, e
		}
		if len(b) > maxObject {
			return nil, errors.New("patch too large")
		}
		result = append(result, string(b))
	}
	return result, nil
}
func (r *repo) patchTree(before snapshot, raw map[string][]byte, patches []filePatch, three, check bool) (snapshot, map[string][]record, error) {
	after := maps.Clone(before)
	conflicts := map[string][]record{}
	read := func(name string) ([]byte, error) {
		if data, ok := raw[name]; ok {
			return data, nil
		}
		s, e := r.blobText(before[name])
		return []byte(s), e
	}
	writes := map[string]bool{}
	removed := map[string]bool{}
	for _, p := range patches {
		if p.from != "" && !p.copy {
			if removed[p.from] {
				return nil, nil, errPatch
			}
			removed[p.from] = true
			delete(after, p.from)
		}
	}
	for _, p := range patches {
		src := before[p.from]
		if !p.added && src.id == "" {
			return nil, nil, fmt.Errorf("patch source missing: %s", p.from)
		}
		if p.to != "" {
			if writes[p.to] || !removed[p.to] && before[p.to].id != "" {
				return nil, nil, fmt.Errorf("patch target exists: %s", p.to)
			}
			writes[p.to] = true
		}
		if p.oldMode != 0 && p.oldMode != src.mode {
			return nil, nil, fmt.Errorf("mode mismatch: %s", p.from)
		}
		mode := p.mode
		if mode == 0 {
			mode = src.mode
		}
		if mode == 0 {
			mode = 0100644
		}
		data, e := read(p.from)
		if e != nil {
			return nil, nil, e
		}
		if len(p.binary) > 0 && (len(p.base) != 2*r.hashSize() || len(p.result) != 2*r.hashSize()) {
			return nil, nil, errPatch
		}
		if len(p.binary) > 0 && !p.added && !strings.HasPrefix(src.id, p.base) {
			return nil, nil, errors.New("binary base mismatch")
		}
		next, e := p.apply(data)
		if e != nil && three && p.base != "" && p.from == p.to && regular(src) && len(p.binary) == 0 {
			id, err := r.resolve(p.base)
			if err != nil {
				return nil, nil, e
			}
			blob, err := r.read(id)
			if err != nil || blob.kind != "blob" {
				return nil, nil, e
			}
			theirs, err := p.apply(blob.data)
			if err != nil {
				return nil, nil, e
			}
			cfg, err := r.mergeSettings("theirs", nil)
			if err != nil {
				return nil, nil, err
			}
			var clean bool
			next, clean = mergeText(blob.data, data, theirs, cfg.text)
			if !clean {
				t := object{"blob", theirs}
				if !check {
					if _, err = r.put(t); err != nil {
						return nil, nil, err
					}
				}
				conflicts[p.to] = stages{entry{src.mode, id}, src, entry{mode, r.oid(t)}}.records()
			}
			e = nil
		}
		if e != nil {
			return nil, nil, e
		}
		if p.deleted {
			if len(p.binary) > 0 && len(next) != 0 {
				return nil, nil, errPatch
			}
			if len(p.parts)+len(p.binary) == 0 && len(data) > 0 && (p.base == "" || !strings.HasPrefix(src.id, p.base)) {
				return nil, nil, errors.New("cannot delete unmatched contents")
			}
			continue
		}
		if p.added && len(p.parts)+len(p.binary) == 0 && p.result != "" && !strings.HasPrefix(r.oid(object{"blob", nil}), p.result) {
			return nil, nil, errPatch
		}
		obj := object{"blob", next}
		id := r.oid(obj)
		if len(p.binary) > 0 && (len(p.result) != 2*r.hashSize() || id != p.result) {
			return nil, nil, errors.New("binary result mismatch")
		}
		if mode == 0160000 {
			id = strings.TrimPrefix(strings.TrimSpace(string(next)), "Subproject commit ")
			if !validOID(id) {
				return nil, nil, errPatch
			}
		} else if !check {
			if _, e = r.put(obj); e != nil {
				return nil, nil, e
			}
		}
		after[p.to] = entry{mode, id}
	}
	if e := r.checkSnapshot(after); e != nil {
		return nil, nil, e
	}
	return after, conflicts, nil
}

func (r *repo) applyCommand(args []string, o options, w io.Writer) error {
	inputs, e := patchData(args)
	if e != nil {
		return e
	}
	var patches []filePatch
	for _, input := range inputs {
		list, e := parsePatch(input, o)
		if e != nil {
			return e
		}
		for j := range list {
			list[j].requireContext = !o.has("--unidiff-zero")
		}
		patches = append(patches, list...)
	}
	if o.has("--stat") || o.has("--numstat") {
		var d diffSummary
		for _, p := range patches {
			add, del := 0, 0
			for _, h := range p.parts {
				for _, x := range shortest(h.old, h.new) {
					add += len(x.replacement)
					del += x.end - x.start
				}
			}
			name := p.to
			if name == "" {
				name = p.from
			}
			d.file(w, name, add, del, len(p.binary) > 0, o)
		}
		d.total(w, o)
		return nil
	}
	idx, e := r.readIndex()
	if e != nil {
		return e
	}
	before, e := idx.state()
	if e != nil {
		return e
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	cached, check, three := o.has("--cached"), o.has("--check"), o.has("-3") || o.has("--3way")
	stage := cached || three || o.has("--index")
	raw := map[string][]byte{}
	for _, p := range patches {
		for _, name := range []string{p.from, p.to} {
			if name == "" {
				continue
			}
			if e = r.checkPath(name); e != nil {
				return e
			}
			if idx.normal(name).skip {
				return fmt.Errorf("outside sparse checkout: %s", name)
			}
			if cached {
				continue
			}
			if _, ok := raw[name]; ok {
				continue
			}
			if !check {
				if _, e = r.watch(name, true); e != nil {
					return e
				}
			}
			rec := idx.normal(name)
			x, data, e := r.readWork(name, rec.entry, false, !check)
			if e != nil {
				return e
			}
			if stage && rec.entry != x {
				return fmt.Errorf("%s does not match the index", name)
			}
			raw[name] = data
			if x.id == "" {
				delete(before, name)
			} else {
				before[name] = x
			}
		}
	}
	after, conflicts, e := r.patchTree(before, raw, patches, three, check)
	if e != nil {
		return e
	}
	if check {
		if len(conflicts) > 0 {
			return errors.New("patch would conflict")
		}
		return nil
	}
	unresolved := conflicts
	if !cached && len(conflicts) > 0 {
		unresolved, e = r.reuseRR(after, conflicts)
		if e != nil {
			return e
		}
	}
	changed := map[string]bool{}
	for _, name := range affectedPaths(before, after, conflicts) {
		changed[name] = true
		if stage {
			idx.resolve(name)
			if x := after[name]; x.id != "" {
				idx.entries[name] = []record{{entry: x}}
			}
			if len(unresolved[name]) > 0 {
				idx.entries[name] = unresolved[name]
			}
		}
	}
	finish := func() error {
		if stage {
			return r.saveIndex(idx)
		}
		return nil
	}
	if cached {
		e = finish()
	} else {
		e = r.applyFiles(before, after, after, changed, finish)
	}
	if e != nil {
		return e
	}
	if len(conflicts) > 0 {
		return mergeConflict{fmt.Errorf("patch conflicts in %s", strings.Join(keys(conflicts), ", "))}
	}
	return nil
}
