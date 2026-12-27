package vcs

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type maintenancePlan struct {
	full, remove, dry, auto, verbose bool
	pruneOnly                        bool
	expire                           int64
	compression                      packOptions
}

func packSettings(opts options) (packOptions, error) {
	opt := standardPack()
	if opts.has("--aggressive") {
		opt.window = 64
		opt.depth = 50
	}
	for _, v := range []struct {
		key    string
		target *int
		limit  int
	}{{"--window", &opt.window, 256}, {"--depth", &opt.depth, maxPackDepth}, {"--threads", &opt.threads, 32}} {
		if opts.has(v.key) {
			n, err := strconv.Atoi(opts[v.key])
			if err != nil || n < 0 || n > v.limit {
				return opt, fmt.Errorf("%s must be 0..%d", v.key, v.limit)
			}
			*v.target = n
		}
	}
	return opt, nil
}

func (r *repo) maintenance(cmd string, opt options, w io.Writer) error {
	var err error
	plan := maintenancePlan{
		full:   cmd == "gc" || opt.has("-a") || opt.has("-A") || opt.has("--all"),
		remove: cmd != "repack" || opt.has("-d") || opt.has("--delete"),
		dry:    opt.has("-n") || opt.has("--dry-run"),
		auto:   opt.has("--auto"), verbose: opt.has("-v") || opt.has("--verbose"),
		pruneOnly: cmd == "prune", expire: -1,
	}
	plan.compression, err = packSettings(opt)
	if err != nil {
		return err
	}
	if opt.has("--no-prune") && opt.has("--prune") {
		return errors.New("choose --prune or --no-prune")
	}
	if cmd != "repack" && !opt.has("--no-prune") {
		expiry := r.setting("gc", "pruneexpire")
		if expiry == "" {
			expiry = "2.weeks.ago"
		}
		expiry = opt.get("--expire", opt.get("--prune", expiry))
		plan.expire, err = logTime(expiry, time.Now())
		if err != nil {
			return fmt.Errorf("invalid prune date %q", expiry)
		}
	}
	if !plan.dry {
		guard, err := r.guard()
		if err != nil {
			return err
		}
		defer guard.Close()
		if err = r.finishPrevious(); err != nil {
			return err
		}
	}
	if err = r.maintenanceSafe(); err != nil {
		return err
	}
	r.clearPacks()
	if err = r.loadPacks(); err != nil {
		return err
	}
	loose, err := r.looseObjects()
	if err != nil {
		return err
	}
	if plan.auto {
		threshold, limit := 6700, 50
		for k, p := range map[string]*int{"auto": &threshold, "autopacklimit": &limit} {
			if s := r.setting("gc", k); s != "" {
				v, err := strconv.Atoi(s)
				if err != nil || v < 0 {
					return fmt.Errorf("invalid gc.%s value %q", k, s)
				}
				*p = v
			}
		}
		if threshold == 0 || len(loose) < threshold && (limit == 0 || len(r.packs) < limit) {
			fmt.Fprintln(w, "No automatic maintenance needed.")
			return nil
		}
	}
	if !plan.full && (opt.has("-b") || opt.has("--write-bitmap-index")) {
		return errors.New("bitmap requires repack -a")
	}
	if !plan.full && !plan.pruneOnly {
		return r.incremental(plan, loose, w)
	}
	if err = r.compact(plan, loose, w); err != nil {
		return err
	}
	if !plan.dry && plan.expire >= 0 && len(r.shallow) == 0 && (exists(r.file(graphPath)) || exists(r.file(graphChain))) {
		var rebuild options
		if exists(r.file(graphChain)) {
			rebuild = options{"--split": "replace"}
		}
		if err = r.writeGraph(rebuild); err != nil {
			return err
		}
	}
	if !plan.dry && (opt.has("-b") || opt.has("--write-bitmap-index")) {
		r.clearPacks()
		return r.writeBitmap(false)
	}
	return nil
}

type retiredPack struct {
	base                string
	data, index, mtimes os.FileInfo
}

func packProtected(base string) bool {
	for _, ext := range []string{".keep", ".promisor"} {
		if _, err := os.Lstat(base + ext); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func (r *repo) compact(plan maintenancePlan, loose looseObjects, w io.Writer) error {
	roots, err := r.roots(true, true)
	if err != nil {
		return err
	}
	ages := map[string]int64{}
	retained := map[string]bool{}
	var retire []retiredPack
	var recent []string
	for _, p := range r.packs {
		base := strings.TrimSuffix(p.path, ".pack")
		st, err := os.Lstat(p.path)
		if err != nil {
			return err
		}
		index, err := os.Lstat(base + ".idx")
		if err != nil {
			return err
		}
		if exists(base + ".promisor") {
			return errors.New("maintenance of partial clones is not supported")
		}
		timestamps, info, err := p.times()
		if err != nil {
			return err
		}
		keep := !plan.full || packProtected(base) || info != nil && plan.expire < 0
		if !keep {
			retire = append(retire, retiredPack{base, st, index, info})
		}
		if plan.remove {
			if err = p.verify(); err != nil {
				return fmt.Errorf("cannot retire %s: %w", base, err)
			}
		}
		for i := 0; i < p.n; i++ {
			id := hex.EncodeToString(p.oid(i))
			stamp := st.ModTime().Unix()
			if timestamps != nil {
				stamp = int64(be.Uint32(timestamps[i*4:]))
			}
			ages[id] = max(stamp, ages[id])
			if keep {
				retained[id] = true
			}
			if plan.expire >= 0 && (keep || stamp > plan.expire) {
				recent = append(recent, id)
			}
		}
	}
	for id, info := range loose {
		ages[id] = max(info.ModTime().Unix(), ages[id])
		if plan.expire >= 0 && info.ModTime().Unix() > plan.expire {
			recent = append(recent, id)
		}
		if plan.remove {
			if _, err = r.readLoose(id); err != nil {
				return fmt.Errorf("cannot retire %s: %w", id, err)
			}
		}
	}
	live, err := r.walkObjects(roots, nil, nil, false)
	if err != nil {
		return err
	}
	protected := map[string]bool{}
	cruft := map[string]bool{}
	for _, id := range live {
		if _, ok := ages[id]; !ok {
			return fmt.Errorf("missing reachable object %s", id)
		}
		protected[id] = true
	}
	// Recent objects can refer to older, otherwise unreachable objects.
	// Preserve their transitive closure before making the deletion plan.
	if len(recent) > 0 {
		ids, err := r.walkObjects(recent, protected, nil, false)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if _, ok := ages[id]; !ok {
				return fmt.Errorf("missing object %s", id)
			}
			protected[id] = true
			cruft[id] = true
		}
	}
	var create, remove, keepRecent []string
	expired := 0
	for _, id := range keys(ages) {
		drop := plan.expire >= 0 && !protected[id] && !retained[id]
		if drop {
			expired++
			if plan.verbose || plan.dry {
				fmt.Fprintln(w, "prune", id)
			}
		}
		pack := !plan.pruneOnly && !drop && !retained[id]
		if pack {
			if cruft[id] {
				keepRecent = append(keepRecent, id)
			} else {
				create = append(create, id)
			}
		}
		if loose[id] != nil && plan.remove && (pack || drop || retained[id]) {
			remove = append(remove, id)
		}
	}
	retireCount := len(retire)
	if !plan.remove {
		retireCount = 0
	}

	name := ""
	if !plan.dry {
		name, err = r.storePack(r, create, plan.compression)
		if err != nil {
			return err
		}
		if name != "" {
			fmt.Fprintln(w, name)
		}
		cruftName, err := r.storeCruft(keepRecent, ages, plan.compression)
		if err != nil {
			return err
		}
		if cruftName != "" {
			fmt.Fprintln(w, cruftName, "(cruft)")
		}
		if plan.remove {
			// From this point onwards every kept object has a verified copy.
			// Failures can leave duplicates but cannot require the old set to
			// be restored before the repository can be read.
			if r.onCheckpoint != nil {
				r.onCheckpoint("pack:before-cleanup")
			}
			if err = r.maintenanceSafe(); err != nil {
				return err
			}
			if err = r.checkPublished(name, cruftName); err != nil {
				return err
			}
			after, err := r.roots(true, true)
			if err != nil {
				return err
			}
			if !slices.Equal(roots, after) {
				return errors.New("repository roots changed during maintenance")
			}
			for _, old := range retire {
				if filepath.Base(old.base) == name || filepath.Base(old.base) == cruftName {
					retireCount--
					continue
				}
				if err = old.check(); err != nil {
					return err
				}
			}
			for _, id := range remove {
				if err = checkUnchanged(r.objectPath(id), loose[id]); err != nil {
					return err
				}
			}
			rebuild := exists(r.file(midxPath)) && len(retire) > 0
			if rebuild {
				if err = os.Remove(r.file(midxPath)); err != nil {
					return err
				}
				if err = syncDir(filepath.Dir(r.file(midxPath))); err != nil {
					return err
				}
			}
			defer r.clearPacks()
			for _, old := range retire {
				if filepath.Base(old.base) == name || filepath.Base(old.base) == cruftName {
					continue
				}
				if err = old.retire(); err != nil {
					return err
				}
			}
			if rebuild {
				r.clearPacks()
				if err = r.writeMulti(); err != nil {
					return err
				}
			}
			if err := r.removeLoose(remove, loose); err != nil {
				return err
			}
		}
	}
	prefix := ""
	if plan.dry {
		prefix = "Dry run. "
	}
	fmt.Fprintf(w, "%sObjects to pack: %d, cruft: %d, loose copies to remove: %d, old packs to retire: %d, expired objects: %d\n", prefix, len(create), len(keepRecent), len(remove), retireCount, expired)
	return nil
}

func checkUnchanged(path string, expected os.FileInfo) error {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(st, expected) || st.Size() != expected.Size() || !st.ModTime().Equal(expected.ModTime()) {
		return fmt.Errorf("object storage changed during maintenance: %s", path)
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() || parent.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe parent of %s", path)
	}
	return nil
}
func (p retiredPack) check() error {
	if packProtected(p.base) {
		return fmt.Errorf("pack became protected: %s", p.base)
	}
	if p.mtimes != nil {
		if err := checkUnchanged(p.base+".mtimes", p.mtimes); err != nil {
			return err
		}
	} else if exists(p.base + ".mtimes") {
		return errors.New("unexpected cruft metadata")
	}
	if err := checkUnchanged(p.base+".idx", p.index); err != nil {
		return err
	}
	return checkUnchanged(p.base+".pack", p.data)
}
func (p retiredPack) retire() error {
	if err := p.check(); err != nil {
		return err
	}
	components := []string{".bitmap", ".rev", ".idx"}
	if p.mtimes != nil {
		components = append(components, ".mtimes")
	}
	for _, ext := range append(components, ".pack") {
		name := p.base + ext
		st, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) && (ext == ".rev" || ext == ".bitmap") {
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("invalid pack component: %s", name)
		}
		if err = os.Remove(name); err != nil {
			return err
		}
		if ext == ".idx" {
			if err := syncDir(filepath.Dir(name)); err != nil {
				return err
			}
		}
	}
	return syncDir(filepath.Dir(p.base))
}

func (r *repo) removeLoose(remove []string, loose looseObjects) error {
	dirs := map[string]bool{}
	for _, id := range remove {
		path := r.objectPath(id)
		if err := checkUnchanged(path, loose[id]); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		dirs[filepath.Dir(path)] = true
	}
	for dir := range dirs {
		if err := syncDir(dir); err != nil {
			return err
		}
	}
	return nil
}

// Reopen published pairs before retiring the previous set. In particular
// an index removed by another process must not count as a durable copy.
func (r *repo) checkPublished(names ...string) error {
	r.clearPacks()
	if err := r.loadPacks(); err != nil {
		return err
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		found := false
		for _, p := range r.packs {
			if filepath.Base(p.path) == name+".pack" {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("published pack missing: %s", name)
		}
	}
	return nil
}

// Incremental repack neither expires objects nor replaces existing packs.
// Its work is proportional to the loose set plus loading the pack indexes.
func (r *repo) incremental(plan maintenancePlan, loose looseObjects, w io.Writer) error {
	var create, remove []string
	for _, id := range keys(loose) {
		if p, _ := r.findPacked(id); p == nil {
			create = append(create, id)
		} else if plan.remove {
			// A loose duplicate may currently be the only intact copy.
			if _, err := r.checkedPacked(id); err != nil {
				return err
			}
		}
		if plan.remove {
			remove = append(remove, id)
		}
	}
	if plan.dry {
		fmt.Fprintf(w, "Would pack %d objects and remove %d loose copies (dry run)\n", len(create), len(remove))
		return nil
	}
	name, err := r.storePack(r, create, plan.compression)
	if err != nil {
		return err
	}
	if name != "" {
		fmt.Fprintln(w, name)
	}
	if len(remove) > 0 {
		if r.onCheckpoint != nil {
			r.onCheckpoint("pack:before-cleanup")
		}
		if err = r.maintenanceSafe(); err != nil {
			return err
		}
		if err = r.checkPublished(name); err != nil {
			return err
		}
		for _, id := range remove {
			if p, _ := r.findPacked(id); p == nil {
				return fmt.Errorf("no packed copy of %s", id)
			}
		}
		if err = r.removeLoose(remove, loose); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "Packed %d objects, removed %d loose copies\n", len(create), len(remove))
	return nil
}
