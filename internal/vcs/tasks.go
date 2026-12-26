package vcs

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Merge a bounded group of the smallest ordinary packs, then expire only
// packs with no unique objects. Neither stage prunes unreachable objects.
func (r *repo) repackBatch(limit int64, w io.Writer) error {
	if e := r.maintenanceSafe(); e != nil {
		return e
	}
	if e := r.loadPacks(); e != nil {
		return e
	}
	var small []*packIndex
	for _, p := range r.packs {
		base := strings.TrimSuffix(p.path, ".pack")
		if !packProtected(base) && !exists(base+".mtimes") {
			small = append(small, p)
		}
	}
	sort.SliceStable(small, func(i, j int) bool { return small[i].size < small[j].size })
	var total int64
	count := 0
	for _, p := range small {
		if count >= 2 && total >= limit {
			break
		}
		total += p.size
		count++
	}
	if count < 2 {
		return r.writeMulti()
	}
	ids := map[string]bool{}
	for _, p := range small[:count] {
		if err := p.verify(); err != nil {
			return err
		}
		for j := 0; j < p.n; j++ {
			ids[hex.EncodeToString(p.oid(j))] = true
		}
	}
	name, e := r.storePack(r, keys(ids), standardPack())
	if e != nil {
		return e
	}
	if e = r.checkPublished(name); e != nil {
		return e
	}
	if e = r.writeMultiPreferred(name + ".idx"); e != nil {
		return e
	}
	fmt.Fprintf(w, "Consolidated %d packs into %s\n", count, name)
	return r.expirePacks()
}
func batchSize(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	scale := int64(1)
	if k := strings.IndexByte("kmgKMG", s[len(s)-1]); k >= 0 {
		scale <<= 10 * (k%3 + 1)
		s = s[:len(s)-1]
	}
	n, e := strconv.ParseInt(s, 10, 32)
	if e != nil || n < 0 {
		return 0, errors.New("invalid batch size")
	}
	return n * scale, nil
}
func (r *repo) packRefs() error {
	if r.tables {
		return r.mutate("compact-reftable", func() error { return nil })
	}
	return r.mutate("pack-refs", func() error {
		refs, e := r.refs()
		if e != nil {
			return e
		}
		var buf strings.Builder
		buf.WriteString("# pack-refs with: sorted\n")
		for _, name := range keys(refs) {
			c, e := r.watch(name, false)
			if e != nil {
				return e
			}
			raw := strings.TrimSpace(string(c.Before.data))
			if strings.HasPrefix(raw, "ref: ") {
				continue
			}
			if raw != "" && raw != refs[name] {
				return errors.New("loose reference changed while packing")
			}
			fmt.Fprintln(&buf, refs[name], name)
			c.After = fileImage{}
		}
		return r.setMeta("packed-refs", []byte(buf.String()))
	})
}
func (r *repo) maintenanceNeeded(task string) (bool, error) {
	threshold := map[string]int{"loose-objects": 256, "incremental-repack": 10, "commit-graph": 100}[task]
	if v := r.setting("maintenance \""+task+"\"", "auto"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 0 {
			return false, errors.New("invalid maintenance threshold")
		}
		threshold = n
	}
	if threshold == 0 {
		return false, nil
	}
	switch task {
	case "loose-objects":
		entries, e := r.looseObjects()
		return len(entries) >= threshold, e
	case "incremental-repack":
		e := r.loadPacks()
		return len(r.packs) >= threshold, e
	case "commit-graph":
		if len(r.shallow) > 0 {
			return false, nil
		}
		g, e := r.readGraph()
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return false, e
		}
		todo, _, _, e := r.revSet(nil, options{"--all": ""})
		if e != nil {
			return false, e
		}
		seen := map[string]bool{}
		for len(todo) > 0 {
			id := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if seen[id] {
				continue
			}
			raw, _ := hex.DecodeString(id)
			if g != nil && g.search(raw) >= 0 {
				continue
			}
			seen[id] = true
			if len(seen) >= threshold {
				return true, nil
			}
			c, e := r.getCommit(id)
			if e != nil {
				return false, e
			}
			todo = append(todo, c.parents...)
		}
	}
	return false, nil
}
func (r *repo) runMaintenance(o options, w io.Writer) error {
	if o.has("--interval") || o.has("--auto") && o.has("--schedule") {
		return errors.New("invalid maintenance options")
	}
	defaults := "loose-objects\nincremental-repack\ncommit-graph"
	if o.has("--schedule") {
		switch o["--schedule"] {
		case "hourly":
			defaults = "commit-graph"
		case "daily":
			defaults = "loose-objects\ncommit-graph"
		case "weekly":
			defaults += "\npack-refs"
		default:
			return errors.New("invalid maintenance schedule")
		}
	}
	tasks := strings.Split(o.get("--task", defaults), "\n")
	for _, task := range tasks {
		switch task {
		case "commit-graph", "incremental-repack", "loose-objects", "pack-refs", "gc", "multi-pack-index":
		default:
			return fmt.Errorf("unknown maintenance task %q", task)
		}
	}
	lock, e := r.serviceLock("maintenance-run")
	if e != nil {
		return e
	}
	defer lock.Close()
	done := map[string]bool{}
	for _, task := range tasks {
		if done[task] {
			continue
		}
		done[task] = true
		if o.has("--auto") && task != "gc" {
			needed, e := r.maintenanceNeeded(task)
			if e != nil {
				return e
			}
			if !needed {
				continue
			}
		}
		fmt.Fprintln(w, "Running", task)
		switch task {
		case "loose-objects":
			e = r.maintenance("repack", options{"-d": ""}, w)
		case "incremental-repack":
			e = r.storageIndex("multi-pack-index", "repack", options{"--batch-size": "16m"}, w)
		case "multi-pack-index":
			e = r.storageIndex("multi-pack-index", "write", nil, w)
		case "commit-graph":
			opts := options{"--reachable": ""}
			if o.has("--auto") {
				opts["--append"] = ""
			}
			e = r.storageIndex(task, "write", opts, w)
		case "pack-refs":
			e = r.packRefs()
		case "gc":
			e = r.maintenance("gc", o, w)
		}
		if e != nil {
			return e
		}
		r.clearPacks()
	}
	return nil
}
