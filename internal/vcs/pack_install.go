package vcs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (r *repo) tempPack() (*os.File, error) {
	for _, name := range []string{"objects", "objects/pack"} {
		dir := r.file(name)
		if err := mkdirDurable(dir); err != nil {
			return nil, err
		}
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("unsafe object directory %s", dir)
		}
	}
	return os.CreateTemp(r.file("objects/pack"), "tmp_revfloe_pack_")
}
func discardTemp(f *os.File) { f.Close(); os.Remove(f.Name()) }
func finishTemp(f *os.File) error {
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

// Install the data first and publish the index last. Hard links give
// create-if-absent semantics, including when another writer won the race.
func publishFile(tmp, dest string) error {
	if err := os.Link(tmp, dest); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		// Retry after an interrupted publication only if both copies match.
		var first []byte
		for _, path := range []string{tmp, dest} {
			st, err := os.Lstat(path)
			if err != nil || !st.Mode().IsRegular() {
				return fmt.Errorf("invalid pack destination %s", path)
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			sum := sha256.New()
			_, err = io.Copy(sum, f)
			f.Close()
			if err != nil {
				return err
			}
			if first == nil {
				first = sum.Sum(nil)
			} else if !bytes.Equal(first, sum.Sum(nil)) {
				return fmt.Errorf("pack destination differs: %s", dest)
			}
		}
	}
	return syncDir(filepath.Dir(dest))
}
func (r *repo) installPack(pack *os.File, records []packRecord, digest []byte, verify bool) (string, error) {
	if len(records) == 0 {
		return "", nil
	}
	idx, err := os.CreateTemp(filepath.Dir(pack.Name()), "tmp_revfloe_idx_")
	if err != nil {
		return "", err
	}
	defer discardTemp(idx)
	if err = writePackIndex(idx, records, digest); err != nil {
		return "", err
	}
	if err = finishTemp(idx); err != nil {
		return "", err
	}
	if err = finishTemp(pack); err != nil {
		return "", err
	}
	p, err := r.openPackIndex(pack.Name(), idx.Name())
	if err != nil {
		return "", err
	}
	if verify {
		if err = p.verify(); err != nil {
			return "", err
		}
	}
	name := "pack-" + hex.EncodeToString(digest)
	base := r.file("objects/pack/" + name)
	if err = publishFile(pack.Name(), base+".pack"); err != nil {
		return "", err
	}
	if r.onCheckpoint != nil {
		r.onCheckpoint("pack:data")
	}
	if r.receiving {
		if err = write(base+".promisor", ""); err != nil {
			return "", err
		}
		r.promises = nil
	}
	if err = publishFile(idx.Name(), base+".idx"); err != nil {
		return "", err
	}
	r.clearPacks()
	if r.onCheckpoint != nil {
		r.onCheckpoint("pack:index")
	}
	return name, nil
}
func (r *repo) storePack(source *repo, ids []string, opt packOptions) (string, error) {
	if source.hashSize() != r.hashSize() {
		return "", errors.New("object formats differ")
	}
	if len(ids) == 0 {
		return "", nil
	}
	f, err := r.tempPack()
	if err != nil {
		return "", err
	}
	defer discardTemp(f)
	entries := make([]packRecord, 0, len(ids))
	digest, err := source.writePack(f, ids, opt, &entries)
	if err != nil {
		return "", err
	}
	return r.installPack(f, entries, digest, true)
}

func (r *repo) verifyPacks(args []string, verbose bool, out io.Writer) error {
	if err := r.loadPacks(); err != nil {
		return err
	}
	selected := map[string]bool{}
	for _, name := range args {
		file := filepath.Base(name)
		file = strings.TrimSuffix(strings.TrimSuffix(file, ".idx"), ".pack")
		selected[file] = true
	}
	for _, p := range r.packs {
		name := strings.TrimSuffix(filepath.Base(p.path), ".pack")
		if len(args) > 0 && !selected[name] {
			continue
		}
		if err := p.verify(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if verbose {
			for i := 0; i < p.n; i++ {
				fmt.Fprintf(out, "%x %d %08x\n", p.oid(i), p.offset(i), p.crc(i))
			}
		}
		fmt.Fprintf(out, "%s.pack: ok (%d objects)\n", name, p.n)
		delete(selected, name)
	}
	if len(selected) > 0 {
		return fmt.Errorf("pack not found: %s", keys(selected)[0])
	}
	return nil
}
