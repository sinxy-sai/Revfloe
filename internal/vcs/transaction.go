package vcs

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// Mutable files form one write set per repository operation. Immutable
// objects may safely be written ahead of it: abort leaves them unreachable.
type fileImage struct {
	Hash string
	Mode os.FileMode
	data []byte
}

func imageOf(data []byte, mode os.FileMode) fileImage {
	if data == nil {
		return fileImage{}
	}
	if mode&os.ModeSymlink != 0 {
		return fileImage{fmt.Sprintf("%x", sha256.Sum256(data)), os.ModeSymlink, data}
	}
	// Windows reports only the writable bit and does not store Unix modes.
	if runtime.GOOS == "windows" {
		if mode&0200 != 0 {
			mode = 0666
		} else {
			mode = 0444
		}
	}
	return fileImage{fmt.Sprintf("%x", sha256.Sum256(data)), mode.Perm(), data}
}

func (im fileImage) equal(other fileImage) bool {
	return im.Hash == other.Hash && im.Mode == other.Mode
}

func snapshotFile(path string) (fileImage, error) { return snapshotPath(path, false) }
func snapshotPath(path string, work bool) (fileImage, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileImage{}, nil
	}
	if err != nil {
		return fileImage{}, err
	}
	if work && st.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return fileImage{}, err
		}
		return imageOf([]byte(target), os.ModeSymlink), nil
	}
	if !st.Mode().IsRegular() {
		return fileImage{}, fmt.Errorf("refusing non-regular file: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fileImage{}, err
	}
	return imageOf(data, st.Mode()), nil
}

type change struct {
	Name          string
	Work          bool
	Before, After fileImage
}

type transaction struct {
	Version   int
	Operation string
	IndexPath string
	Changes   []*change
	paths     map[string]*change
	packed    map[string]string // cached original values, protected by the packed-refs watch
}

func (r *repo) txPath(name string, work bool) (string, error) {
	if !utf8.ValidString(name) || safeName(name) != nil {
		return "", fmt.Errorf("unsafe transaction path %q", name)
	}
	if !work && name == "index" && r.indexFile != "" {
		return r.indexFile, nil
	}
	if work {
		if r.bare {
			return "", errors.New("worktree path in bare transaction")
		}
		if err := r.checkPath(name); err != nil {
			return "", err
		}
		return r.work(name), nil
	}
	switch name {
	case sequenceFile, "CHERRY_PICK_HEAD", "REVERT_HEAD", "MERGE_RR", "REVFLOE_AUTOSTASH", "info/sparse-checkout", "config.worktree", "REVFLOE_BISECT", "HEAD", "index", "config", "packed-refs", "shallow", "ORIG_HEAD", "MERGE_HEAD", "MERGE_MSG", "REVFLOE_MERGE", replayFile, "REBASE_HEAD", "FETCH_HEAD":
	default:
		ref := strings.TrimPrefix(name, "logs/")
		if validRef(ref) != nil && !legacyLooseRef(ref) && !rrPath(name) && !tableMeta(name) {
			return "", fmt.Errorf("unsupported metadata path: %s", name)
		}
	}
	path := r.file(name)
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		st, err := os.Lstat(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err == nil && (!st.IsDir() || st.Mode()&os.ModeSymlink != 0) {
			return "", fmt.Errorf("unsafe metadata directory: %s", dir)
		}
		if dir == r.dir || dir == r.commonDir() {
			break
		}
		if dir == filepath.Dir(dir) {
			return "", errors.New("metadata path escapes repository")
		}
	}
	return path, nil
}

// watch also records read dependencies such as HEAD during a commit.
func (r *repo) watch(name string, work bool) (*change, error) {
	if r.tx == nil {
		return nil, errors.New("no active transaction")
	}
	if r.tables && r.tx.Operation != "migrate-refs" && !work && tableKey(name) {
		return r.watchTable(name)
	}
	p, err := r.txPath(name, work)
	if err != nil {
		return nil, err
	}
	if prior := r.tx.paths[key(p)]; prior != nil {
		if prior.Name != name || prior.Work != work {
			return nil, fmt.Errorf("overlapping transaction paths: %s", name)
		}
		return prior, nil
	}
	im, err := snapshotPath(p, work)
	if err != nil {
		return nil, err
	}
	c := &change{name, work, im, im}
	r.tx.Changes = append(r.tx.Changes, c)
	r.tx.paths[key(p)] = c
	return c, nil
}

func (r *repo) setMeta(name string, data []byte) error {
	c, err := r.watch(name, false)
	if err != nil {
		return err
	}
	mode := os.FileMode(0644)
	if c.Before.Hash != "" {
		mode = c.Before.Mode
	}
	c.After = imageOf(data, mode)
	return nil
}

func (r *repo) setWork(name string, data []byte, mode os.FileMode) error {
	c, err := r.watch(name, true)
	if err != nil {
		return err
	}
	c.After = imageOf(data, mode)
	return nil
}

func (r *repo) expect(name string, old []byte) error {
	c, err := r.watch(name, false)
	if err != nil {
		return err
	}
	if (old == nil) != (c.Before.Hash == "") || !bytes.Equal(c.Before.data, old) {
		return fmt.Errorf("%s changed concurrently", name)
	}
	return nil
}

// Revfloe operations are serialized across processes. A kernel lock, unlike
// a PID or an exclusive-create file, cannot survive a dead owner.
func (r *repo) guard() (*os.File, error) {
	st, err := os.Lstat(r.dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsafe repository metadata directory")
	}
	p := r.file("revfloe.guard")
	if fi, err := os.Lstat(p); err == nil && !fi.Mode().IsRegular() {
		return nil, errors.New("invalid transaction guard")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockGuard(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("repository is busy: %w", err)
	}
	return f, nil
}

// Merge conflicts deliberately publish a conflicted index, then report
// a nonzero exit to the caller. Ordinary planning errors publish nothing.
type mergeConflict struct{ error }

func (r *repo) mutate(op string, plan func() error) error {
	if r.tx != nil {
		return plan()
	}
	guard, err := r.guard()
	if err != nil {
		return err
	}
	defer guard.Close()
	if err = r.finishPrevious(); err != nil {
		return err
	}
	t := &transaction{Version: 1, Operation: op, IndexPath: r.indexFile, paths: map[string]*change{}}
	r.tx = t
	defer func() {
		r.tx = nil
		r.stack = nil
		r.privateTables = nil
		r.sharedTables = nil
		r.cfg = nil
		r.cfgErr = nil
	}()
	if _, err = r.watch("HEAD", false); err != nil {
		return err
	}
	ref, _, err := r.head()
	if err != nil {
		return err
	}
	if ref != "HEAD" && op != "migrate-refs" {
		if _, err = r.watch(ref, false); err != nil {
			return err
		}
	}
	if _, err = r.watch("packed-refs", false); err != nil {
		return err
	}
	c, err := r.watch("shallow", false)
	if err != nil {
		return err
	}
	before, err := parseBoundary(c.Before.data)
	if err != nil || !maps.Equal(before, r.shallow) {
		return errors.New("shallow boundary changed, retry the operation")
	}
	err = plan()
	var conflict mergeConflict
	if err != nil && !errors.As(err, &conflict) {
		return err
	}
	if r.tables && op != "migrate-refs" {
		if e := r.planTable(op == "compact-reftable"); e != nil {
			return e
		}
	}
	for _, c := range t.Changes {
		if !c.Before.equal(c.After) {
			if e := r.publish(t); e != nil {
				return e
			}
			break
		}
	}
	return err
}
