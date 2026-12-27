package vcs

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var ErrMissingRef = errors.New("reference does not exist")

func pseudoRef(s string) bool {
	switch s {
	case "CHERRY_PICK_HEAD", "REVERT_HEAD", "ORIG_HEAD", "MERGE_HEAD", "REBASE_HEAD", "FETCH_HEAD":
		return true
	}
	return false
}

// Existence does not dereference symbolic refs or require the target object.
func (r *repo) refExists(name string) error {
	if name != "HEAD" && !pseudoRef(name) && (!strings.HasPrefix(name, "refs/") || safeName(name) != nil) {
		return ErrMissingRef
	}
	if r.tables && !pseudoRef(name) {
		t, e := r.refStack()
		if e != nil {
			return e
		}
		if _, ok := t.refs[name]; ok {
			return nil
		}
		return ErrMissingRef
	}
	p := r.file(name)
	for parent := filepath.Dir(p); parent != r.dir && parent != r.commonDir(); parent = filepath.Dir(parent) {
		if parent == filepath.Dir(parent) {
			return ErrMissingRef
		}
		if st, e := os.Lstat(parent); e == nil && (!st.IsDir() || st.Mode()&os.ModeSymlink != 0) {
			return ErrMissingRef
		}
	}
	if st, e := os.Lstat(p); e == nil && st.Mode().IsRegular() {
		return nil
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	if strings.HasPrefix(name, "refs/") {
		refs, e := r.packedRefs()
		if e != nil {
			return e
		}
		if refs[name] != "" {
			return nil
		}
	}
	return ErrMissingRef
}
func (r *repo) excludeRefs(o options, w io.Writer) error {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "^{}")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		name := f[len(f)-1]
		if !strings.HasPrefix(name, o["--exclude-existing"]) || validRef(name) != nil {
			continue
		}
		if e := r.refExists(name); errors.Is(e, ErrMissingRef) {
			fmt.Fprintln(w, line)
		} else if e != nil {
			return e
		}
	}
	return sc.Err()
}

// A loose ref written by a legacy tool can have consecutive dots inside
// one component. Permit its removal without admitting traversal or
// allowing update-ref to create a new invalid name.
func legacyLooseRef(name string) bool {
	if !strings.HasPrefix(name, "refs/") || safeName(name) != nil || !strings.Contains(name, "..") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return validRef(strings.ReplaceAll(name, "..", "__")) == nil
}

func (r *repo) deleteLegacyRef(name string) error {
	return r.mutate("delete-legacy-ref", func() error {
		c, err := r.watch(name, false)
		if err != nil {
			return err
		}
		if !r.validID(strings.TrimSpace(string(c.Before.data))) {
			return fmt.Errorf("invalid loose ref %q", name)
		}
		if err = r.setMeta(name, nil); err != nil {
			return err
		}
		return r.setMeta("logs/"+name, nil)
	})
}

func (r *repo) editPseudo(a []string, o options) error {
	name := a[0]
	a = a[1:]
	if exists(r.file(sequenceFile)) || exists(r.file(replayFile)) || exists(r.file("REVFLOE_MERGE")) {
		return errors.New("cannot edit an active operation")
	}
	return r.mutate("update-ref", func() error {
		c, e := r.watch(name, false)
		if e != nil {
			return e
		}
		old := strings.TrimSpace(string(c.Before.data))
		var next []byte
		if !o.has("-d") {
			if len(a) < 1 {
				return errors.New("missing new object")
			}
			id, e := r.commitID(a[0])
			if e != nil {
				return e
			}
			next = []byte(id + "\n")
			a = a[1:]
		}
		if len(a) > 1 {
			return errors.New("unexpected ref arguments")
		}
		if len(a) > 0 {
			expected := ""
			if a[0] != "" && !isZero(a[0]) {
				expected, e = r.commitID(a[0])
				if e != nil {
					return e
				}
			}
			if old != expected {
				return errors.New("pseudoref changed")
			}
		}
		return r.setMeta(name, next)
	})
}
