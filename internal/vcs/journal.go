package vcs

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const journalDir = "revfloe-txn"

var interrupted = errors.New("interrupted transaction; inspect with 'revfloe recover --status' and run 'revfloe recover' or 'revfloe recover --continue'")

// Synchronous failpoints are set only by the in-package crash tests.
func (r *repo) checkpoint(stage string) {
	if r.onCheckpoint != nil {
		r.onCheckpoint(stage)
	}
}

func (r *repo) journal(file string) string { return r.file(journalDir + "/" + file) }

func writeSynced(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// Install a checksummed manifest only after every referenced byte is durable.
// An interrupted preparation cannot have touched any target file.
func (r *repo) prepare(t *transaction) error {
	dir := r.journal("")
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err := syncDir(r.dir); err != nil {
		return err
	}
	if err := writeSynced(r.journal("fence"), nil, 0600); err != nil {
		return err
	}
	stored := map[string]bool{"": true}
	for _, c := range t.Changes {
		for _, im := range []fileImage{c.Before, c.After} {
			if stored[im.Hash] {
				continue
			}
			if err := writeSynced(r.journal(im.Hash), im.data, 0600); err != nil {
				return err
			}
			stored[im.Hash] = true
		}
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	if err = writeSynced(r.journal("preparing"), append(sum[:], raw...), 0600); err != nil {
		return err
	}
	if err = syncDir(dir); err != nil {
		return err
	}
	r.checkpoint("prepared")
	return durableRename(r.journal("preparing"), r.journal("active"))
}

func digestName(s string) bool { return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == "" }

func (r *repo) loadTransaction(state string) (*transaction, error) {
	im, err := snapshotFile(r.journal(state))
	if err != nil {
		return nil, err
	}
	if len(im.data) <= sha256.Size {
		return nil, errors.New("missing or truncated transaction manifest")
	}
	raw := im.data[sha256.Size:]
	sum := sha256.Sum256(raw)
	if !bytes.Equal(im.data[:sha256.Size], sum[:]) {
		return nil, errors.New("transaction manifest checksum mismatch")
	}
	t := &transaction{paths: map[string]*change{}}
	if err = json.Unmarshal(raw, t); err != nil || t.Version != 1 || len(t.Changes) == 0 || t.Operation == "" {
		return nil, errors.New("invalid transaction manifest")
	}
	if t.IndexPath != r.indexFile {
		return nil, errors.New("restore the original GIT_INDEX_FILE for transaction recovery")
	}
	for _, c := range t.Changes {
		if c == nil {
			return nil, errors.New("invalid transaction entry")
		}
		p, err := r.txPath(c.Name, c.Work)
		if err != nil {
			return nil, err
		}
		if t.paths[key(p)] != nil {
			return nil, fmt.Errorf("duplicate transaction target %s", c.Name)
		}
		t.paths[key(p)] = c
		for _, im := range []*fileImage{&c.Before, &c.After} {
			if im.Hash == "" && im.Mode == 0 {
				continue
			}
			if !digestName(im.Hash) || (im.Mode != im.Mode.Perm() && (!c.Work || im.Mode != os.ModeSymlink)) {
				return nil, errors.New("invalid transaction image")
			}
			if state == "done" {
				continue
			}
			copy, err := snapshotFile(r.journal(im.Hash))
			if err != nil {
				return nil, err
			}
			if copy.Hash != im.Hash {
				return nil, fmt.Errorf("transaction backup missing or corrupt: %s", c.Name)
			}
			im.data = copy.data
		}
	}
	return t, nil
}

func (r *repo) journalState() (string, error) {
	dir := r.journal("")
	st, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("unsafe transaction directory")
	}
	state := "preparing"
	for _, name := range []string{"active", "done"} {
		if _, err := os.Lstat(r.journal(name)); err == nil {
			if state != "preparing" {
				return "", errors.New("ambiguous transaction state")
			}
			state = name
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return state, nil
}

// Only remove our own scratch files. No recursive deletion or path supplied
// by a manifest is used for housekeeping.
func (r *repo) discardScratch() error {
	files, err := os.ReadDir(r.journal(""))
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.Name() == "replacement" && f.Type()&os.ModeSymlink != 0 {
			continue
		}
		if !f.Type().IsRegular() || (!digestName(f.Name()) && !parallelScratch(f.Name()) && f.Name() != "preparing" && f.Name() != "fence" && f.Name() != "replacement") {
			return fmt.Errorf("unexpected transaction file %q", f.Name())
		}
	}
	for _, f := range files {
		if err = os.Remove(r.journal(f.Name())); err != nil {
			return err
		}
	}
	if err = os.Remove(r.journal("")); err != nil {
		return err
	}
	return syncDir(r.dir)
}

func (r *repo) finishPrevious() error {
	state, err := r.journalState()
	if err != nil {
		return err
	}
	switch state {
	case "":
		return nil
	case "active":
		return interrupted
	case "done":
		t, err := r.loadTransaction(state)
		if err != nil {
			return err
		}
		if err = r.releaseLocks(t); err != nil {
			return err
		}
		if err = os.Remove(r.journal("done")); err != nil {
			return err
		}
		if err = syncDir(r.journal("")); err != nil {
			return err
		}
	}
	return r.discardScratch()
}

// A hard link gives each Git-compatible .lock a verifiable owner after a
// crash. Never infer ownership from the filename or a timestamp.
func (r *repo) locks(t *transaction, acquire bool) error {
	fence, err := os.Lstat(r.journal("fence"))
	if err != nil || !fence.Mode().IsRegular() {
		return errors.New("missing transaction fence")
	}
	for _, c := range t.Changes {
		if c.Work {
			continue
		}
		p, err := r.txPath(c.Name, false)
		if err != nil {
			return err
		}
		lock := p + ".lock"
		st, err := os.Lstat(lock)
		if errors.Is(err, os.ErrNotExist) {
			if !acquire {
				continue
			}
			if err = mkdirDurable(filepath.Dir(lock)); err != nil {
				return err
			}
			if err = os.Link(r.journal("fence"), lock); err != nil {
				return fmt.Errorf("lock %s: %w", c.Name, err)
			}
		} else if err != nil {
			return err
		} else if !os.SameFile(fence, st) || !st.Mode().IsRegular() {
			if acquire {
				return fmt.Errorf("file is locked by another writer: %s", c.Name)
			}
			continue
		} else if acquire {
			continue
		} else if err = os.Remove(lock); err != nil {
			return err
		}
		if err = syncDir(filepath.Dir(lock)); err != nil {
			return err
		}
	}
	return nil
}
func (r *repo) releaseLocks(t *transaction) error { return r.locks(t, false) }

func mkdirDurable(dir string) error {
	if st, err := os.Lstat(dir); err == nil {
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe directory: %s", dir)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(dir)
	if dir == parent {
		return errors.New("invalid parent directory")
	}
	if err := mkdirDurable(parent); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	return syncDir(parent)
}

// Check the entire set before restoring any path. Recovery accepts a mixture
// of both endpoints, never a third state (e.g. a post-crash user edit).
func (r *repo) verifyState(t *transaction, strict bool) error {
	for _, c := range t.Changes {
		p, err := r.txPath(c.Name, c.Work)
		if err != nil {
			return err
		}
		now, err := snapshotPath(p, c.Work)
		if err != nil {
			return err
		}
		if !now.equal(c.Before) && (strict || !now.equal(c.After)) {
			return fmt.Errorf("%s changed outside the transaction; refusing to overwrite", c.Name)
		}
	}
	return nil
}

func (r *repo) install(c *change, forward bool, scratch string) error {
	p, err := r.txPath(c.Name, c.Work)
	if err != nil {
		return err
	}
	current, err := snapshotPath(p, c.Work)
	if err != nil {
		return err
	}
	from, to := c.Before, c.After
	if !forward {
		from, to = to, from
	}
	if current.equal(to) {
		return nil
	}
	if !current.equal(from) {
		return fmt.Errorf("%s changed concurrently", c.Name)
	}
	if to.Hash == "" {
		if err = os.Remove(p); err != nil {
			return err
		}
		return syncDir(filepath.Dir(p))
	}
	if err = mkdirDurable(filepath.Dir(p)); err != nil {
		return err
	}
	temp := r.journal(scratch)
	if err = os.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if to.Mode == os.ModeSymlink && c.Work {
		err = os.Symlink(string(to.data), temp)
	} else {
		err = writeSynced(temp, to.data, to.Mode)
	}
	if err != nil {
		return err
	}
	return durableRename(temp, p)
}

// Worktree, then index and bookkeeping, then refs. Changes are undone in
// reverse order. The durable active -> done rename is the commit point.
func priority(c *change) int {
	switch {
	case c.Work:
		return 0
	case c.Name == "index":
		return 1
	case c.Name == tableList || c.Name == "worktree-"+tableList:
		return 5
	case c.Name == "HEAD":
		return 4
	case strings.HasPrefix(c.Name, "refs/"):
		return 3
	default:
		return 2
	}
}

func parallelScratch(name string) bool {
	suffix, ok := strings.CutPrefix(name, "replacement-")
	return ok && len(suffix) == 8 && strings.Trim(suffix, "0123456789abcdef") == ""
}
func (r *repo) applyTransaction(t *transaction, forward bool) error {
	if err := r.verifyState(t, false); err != nil {
		return err
	}
	start := 0
	if forward && r.onCheckpoint == nil && len(t.Changes) > 1 && t.Changes[0].Work {
		n := r.workers("checkout", "workers")
		minFiles := 32
		if raw := r.setting("checkout", "thresholdforparallelism"); raw != "" {
			if v, e := strconv.Atoi(raw); e == nil && v >= 0 {
				minFiles = v
			}
		}
		if n > 1 {
			files := []*change{}
			for _, c := range t.Changes {
				if !c.Work || c.After.Hash == "" || c.After.Mode&os.ModeSymlink != 0 || c.Before.Mode&os.ModeSymlink != 0 {
					break
				}
				files = append(files, c)
			}
			if len(files) >= minFiles && len(files) > 1 {
				// Establish parent directories serially. Only regular worktree files
				// are installed concurrently, never refs, links or index metadata.
				r.paths()
				for _, c := range files {
					p, e := r.txPath(c.Name, true)
					if e != nil {
						return e
					}
					if e = mkdirDurable(filepath.Dir(p)); e != nil {
						return e
					}
				}
				if err := parallel(len(files), n, func(i int) error { return r.install(files[i], true, fmt.Sprintf("replacement-%08x", i)) }); err != nil {
					return err
				}
				start = len(files)
			}
		}
	}
	for i := start; i < len(t.Changes); i++ {
		k := i
		if !forward {
			k = len(t.Changes) - 1 - i
		}
		c := t.Changes[k]
		if c.Before.equal(c.After) {
			continue
		}
		if err := r.install(c, forward, "replacement"); err != nil {
			return err
		}
		r.checkpoint("applied:" + c.Name)
	}
	if err := durableRename(r.journal("active"), r.journal("done")); err != nil {
		return err
	}
	r.checkpoint("done")
	return nil
}

func (r *repo) publish(t *transaction) error {
	sort.SliceStable(t.Changes, func(i, j int) bool { return priority(t.Changes[i]) < priority(t.Changes[j]) })
	if err := r.verifyState(t, true); err != nil {
		return err
	}
	if err := r.prepare(t); err != nil {
		return errors.Join(err, r.finishPrevious())
	}
	r.checkpoint("active")
	err := r.locks(t, true)
	if err == nil {
		err = r.verifyState(t, true)
	}
	if err != nil {
		// No target has been touched by us yet.
		if e := durableRename(r.journal("active"), r.journal("done")); e != nil {
			return errors.Join(err, e)
		}
		return errors.Join(err, r.finishPrevious())
	}
	if err = r.applyTransaction(t, true); err != nil {
		if exists(r.journal("active")) {
			if undo := r.applyTransaction(t, false); undo != nil {
				return errors.Join(err, undo, interrupted)
			}
		}
	}
	return errors.Join(err, r.finishPrevious())
}

// Objects are immutable and outside the journal. An external GC may have
// removed a previously unpublished commit since the crash. Refuse to roll
// forward to a missing target, but still permit a rollback.
func (r *repo) verifyRecoveryObjects(t *transaction) error {
	view := *r
	var ids []string
	for _, c := range t.Changes {
		if !c.Work && c.Name == "shallow" {
			b, err := parseBoundary(c.After.data)
			if err != nil {
				return err
			}
			view.shallow = b
			if err = view.checkBoundary(b); err != nil {
				return err
			}
		}
		if c.Work || c.After.Hash == "" {
			continue
		}
		switch {
		case c.Name == "FETCH_HEAD":
			for _, row := range strings.Split(strings.TrimSuffix(string(c.After.data), "\n"), "\n") {
				if row != "" {
					id, _, _ := strings.Cut(row, "\t")
					ids = append(ids, id)
				}
			}
		case c.Name == "index":
			idx, err := r.decodeIndex(c.After.data)
			if err != nil {
				return err
			}
			for _, entries := range idx.entries {
				for _, e := range entries {
					if e.mode != 0160000 {
						if view.promisor != "" && blobMode(e.mode) {
							ok, err := view.hasObject(e.id)
							if err != nil {
								return err
							}
							if !ok && view.promised(e.id) {
								continue
							}
						}
						ids = append(ids, e.id)
					}
				}
			}
		case c.Name == "HEAD" || strings.HasPrefix(c.Name, "refs/") || c.Name == "MERGE_HEAD" || c.Name == "CHERRY_PICK_HEAD" || c.Name == "REVERT_HEAD" || c.Name == "REVFLOE_AUTOSTASH" || c.Name == "REBASE_HEAD":
			value := strings.TrimSpace(string(c.After.data))
			if strings.HasPrefix(value, "ref: ") {
				continue
			}
			ids = append(ids, strings.Fields(value)...)
		}
	}
	if _, err := view.reachable(ids, nil); err != nil {
		return fmt.Errorf("cannot resume with missing or invalid objects: %w", err)
	}
	return nil
}

func (r *repo) recoverTransaction(status, forward bool, out io.Writer) error {
	guard, err := r.guard()
	if err != nil {
		return err
	}
	defer guard.Close()
	state, err := r.journalState()
	if err != nil {
		return err
	}
	if state == "" {
		fmt.Fprintln(out, "No pending transaction.")
		return nil
	}
	if state != "active" {
		if status {
			fmt.Fprintf(out, "Transaction %s; cleanup only.\n", state)
			return nil
		}
		if err = r.finishPrevious(); err != nil {
			return err
		}
		fmt.Fprintln(out, "Cleaned up transaction.")
		return nil
	}
	t, err := r.loadTransaction(state)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Interrupted %s transaction\n", t.Operation)
	for _, c := range t.Changes {
		if !c.Before.equal(c.After) {
			where := "metadata"
			if c.Work {
				where = "worktree"
			}
			fmt.Fprintf(out, "  %s %s\n", where, c.Name)
		}
	}
	if err = r.verifyState(t, false); err != nil {
		return err
	}
	if status {
		return nil
	}
	if forward {
		if err = r.verifyRecoveryObjects(t); err != nil {
			return err
		}
	}
	if err = r.locks(t, true); err != nil {
		return err
	}
	if err = r.applyTransaction(t, forward); err != nil {
		return err
	}
	if err = r.finishPrevious(); err != nil {
		return err
	}
	if forward {
		fmt.Fprintln(out, "Transaction completed.")
	} else {
		fmt.Fprintln(out, "Transaction rolled back.")
	}
	return nil
}
