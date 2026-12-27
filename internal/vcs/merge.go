package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
)

type mergeOptions struct {
	text      mergeTextOptions
	threshold int
}

func (r *repo) mergeSettings(label string, opt options) (mergeOptions, error) {
	threshold, err := r.renameThreshold("merge", opt)
	if opt.get("-s", opt["--strategy"]) == "resolve" {
		threshold = 0
	}
	if err != nil {
		return mergeOptions{}, err
	}
	style := strings.ToLower(opt.get("--conflict", r.setting("merge", "conflictstyle")))
	switch style {
	case "", "merge", "diff3", "zdiff3":
	default:
		return mergeOptions{}, errors.New("expected merge, diff3 or zdiff3 conflict style")
	}
	favor := opt.get("-X", opt["--strategy-option"])
	if strings.HasPrefix(favor, "subtree=") || favor == "subtree" {
		favor = ""
	}
	switch favor {
	case "", "ours", "theirs":
	case "no-renames":
		threshold, favor = 0, ""
	default:
		key, val, _ := strings.Cut(favor, "=")
		if key != "find-renames" {
			return mergeOptions{}, errors.New("expected ours, theirs, find-renames or no-renames")
		}
		threshold, err = r.renameThreshold("merge", options{"--find-renames": val})
		if err != nil {
			return mergeOptions{}, err
		}
		favor = ""
	}
	if strings.ContainsAny(label, "\x00\r\n") {
		return mergeOptions{}, errors.New("invalid merge label")
	}
	return mergeOptions{mergeTextOptions{ours: "HEAD", base: "base", theirs: label, style: style, favor: favor}, threshold}, nil
}

type stages [3]entry

func (s stages) records() []record {
	var result []record
	for i, item := range s {
		if item.id != "" {
			result = append(result, record{entry: item, stage: i + 1})
		}
	}
	return result
}

func indexStages(list []record) stages {
	var s stages
	for _, rec := range list {
		if rec.stage > 0 {
			s[rec.stage-1] = rec.entry
		}
	}
	return s
}

// Merge executable mode and content independently. A delete/modify or
// binary conflict keeps a real side in the worktree, never synthetic text.
func (r *repo) mergeFile(s stages, attrs attributes, opt mergeTextOptions, names ...string) (entry, bool, error) {
	base, a, b := s[0], s[1], s[2]
	if a.id == "" {
		return b, false, nil
	}
	if b.id == "" {
		return a, false, nil
	}
	mode, modeOK := a.mode, true
	if a.mode != b.mode {
		switch {
		case a.mode == base.mode || opt.favor == "theirs" && b.mode != base.mode:
			mode = b.mode
		case b.mode != base.mode && opt.favor == "":
			modeOK = false
		}
	}
	switch {
	case a.id == b.id || b.id == base.id:
		return entry{mode, a.id}, modeOK, nil
	case a.id == base.id:
		return entry{mode, b.id}, modeOK, nil
	}
	binary := func() (entry, bool, error) {
		if opt.favor == "theirs" {
			return b, true, nil
		}
		return a, opt.favor == "ours", nil
	}
	driver := attrs["merge"]
	if driver == "-" || driver == "=binary" {
		return binary()
	}
	var contents [3][]byte
	var external string
	if strings.HasPrefix(driver, "=") && driver != "=text" && driver != "=union" {
		external = r.driverCommand("merge." + driver[1:] + ".driver")
	}
	for i, e := range s {
		if e.id == "" {
			continue
		}
		if !regular(e) {
			return binary()
		}
		o, err := r.read(e.id)
		if err != nil {
			return entry{}, false, err
		}
		if o.kind != "blob" {
			return entry{}, false, errors.New("unsupported merge entry")
		}
		if external == "" && bytes.IndexByte(o.data, 0) >= 0 {
			return binary()
		}
		contents[i] = o.data
	}
	if driver == "=union" {
		opt.style = "union"
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(attrs["conflict-marker-size"], "=")); err == nil && n > 0 && n <= 1024 {
		opt.width = n
	}
	if external != "" {
		name := ""
		if len(names) > 0 {
			name = names[0]
		}
		b, ok, err := r.externalMerge(external, name, contents, opt)
		if err != nil {
			return entry{}, false, err
		}
		id, err := r.put(object{"blob", b})
		return entry{mode, id}, ok && modeOK, err
	}
	merged, clean := mergeText(contents[0], contents[1], contents[2], opt)
	id, err := r.put(object{"blob", merged})
	return entry{mode, id}, clean && modeOK, err
}

// Align an ancestor and the opposite side with each renamed destination.
// When destinations collide, retain independent additions and surface any
// remaining source edits as modify/delete instead of losing a version.
func (r *repo) alignRenames(base, left, right snapshot, threshold int) (map[string]bool, error) {
	ours, err := r.renames(base, left, threshold, "merge")
	if err != nil {
		return nil, err
	}
	theirs, err := r.renames(base, right, threshold, "merge")
	if err != nil {
		return nil, err
	}
	forced := map[string]bool{}
	if mode := strings.ToLower(r.setting("merge", "directoryrenames")); mode == "" || mode == "conflict" || gitTrue(mode) {
		moveAdditions(base, left, right, ours, theirs, forced, !gitTrue(mode))
		moveAdditions(base, right, left, theirs, ours, forced, !gitTrue(mode))
	}
	all := maps.Clone(ours)
	maps.Copy(all, theirs)
	for _, src := range keys(all) {
		a, b := ours[src].to, theirs[src].to
		if a != "" && b != "" && a != b {
			forced[src], forced[a], forced[b] = true, true, true
			continue
		}
		dst, opposite := a, right
		if a == "" {
			dst, opposite = b, left
		}
		if a != b && opposite[dst].id != "" {
			forced[dst] = true
			continue
		}
		base[dst] = base[src]
		delete(base, src)
		if a != b {
			if e, ok := opposite[src]; ok {
				opposite[dst] = e
				delete(opposite, src)
			} else {
				forced[dst] = true
			}
		}
	}
	return forced, nil
}

func (r *repo) mergeSnapshots(common, original, target snapshot, label string) (snapshot, map[string][]record, error) {
	cfg, err := r.mergeSettings(label, nil)
	if err != nil {
		return nil, nil, err
	}
	return r.combine(common, original, target, cfg)
}

func (r *repo) combine(common, original, target snapshot, cfg mergeOptions) (snapshot, map[string][]record, error) {
	files := snapshot{}
	conflicts := map[string][]record{}
	source := r.attributesFor(original, fromTree)
	common, original, target = maps.Clone(common), maps.Clone(original), maps.Clone(target)
	forced, err := r.alignRenames(common, original, target, cfg.threshold)
	if err != nil {
		return nil, nil, err
	}
	union := maps.Clone(common)
	maps.Copy(union, original)
	maps.Copy(union, target)
	for _, name := range keys(union) {
		x, a, b := common[name], original[name], target[name]
		s := stages{x, a, b}
		var e entry
		clean := true
		switch {
		case !forced[name] && (a == b || x == b):
			e = a
		case !forced[name] && x == a:
			e = b
		default:
			attrs, err := source.collect(name)
			if err != nil {
				return nil, nil, err
			}
			e, clean, err = r.mergeFile(s, attrs, cfg.text, name)
			if err != nil {
				return nil, nil, err
			}
			if !clean || forced[name] {
				conflicts[name] = s.records()
			}
		}
		if e.id != "" {
			files[name] = e
		}
	}
	if err := r.checkSnapshot(files); err != nil {
		return nil, nil, fmt.Errorf("cannot safely check out merge result: %w", err)
	}
	return files, conflicts, nil
}

// For criss-cross histories form a virtual ancestor by recursively
// merging the best common ancestors. A conflicted text base keeps both
// variants with wider markers; only the final merge produces index stages.
func (r *repo) mergeAncestor(ids []string, depth int) (snapshot, error) {
	if len(ids) == 0 {
		return snapshot{}, nil
	}
	if depth >= 32 {
		return nil, errors.New("excessive recursive merge depth")
	}
	current, err := r.files(ids[0])
	if err != nil {
		return nil, err
	}
	for i := 1; i < len(ids); i++ {
		bases, err := r.bestBases(ids[:i], ids[i])
		if err != nil {
			return nil, err
		}
		base, err := r.mergeAncestor(bases, depth+1)
		if err != nil {
			return nil, err
		}
		other, err := r.files(ids[i])
		if err != nil {
			return nil, err
		}
		cfg, e := r.mergeSettings("Temporary merge branch 2", nil)
		if e != nil {
			return nil, e
		}
		cfg.text.ours = "Temporary merge branch 1"
		cfg.text.width = 9 + depth*2
		merged, conflicts, err := r.combine(base, current, other, cfg)
		if err != nil {
			return nil, err
		}
		for name, list := range conflicts {
			st := indexStages(list)
			if !regular(st[1]) || !regular(st[2]) || merged[name] == st[1] || merged[name] == st[2] {
				return nil, fmt.Errorf("cannot form a virtual base for non-text conflict %s", name)
			}
		}
		current = merged
	}
	return current, nil
}
