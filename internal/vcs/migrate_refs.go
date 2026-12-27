package vcs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (r *repo) migrateRefs(o options, w io.Writer) error {
	target := o["--ref-format"]
	if target != "files" && target != "reftable" {
		return errors.New("specify --ref-format=files or reftable")
	}
	if r.tables == (target == "reftable") {
		return errors.New("already using " + target)
	}
	if r.commonDir() != r.dir {
		return errors.New("run migration in the main worktree")
	}
	if items, e := os.ReadDir(r.file("worktrees")); e != nil && !os.IsNotExist(e) {
		return e
	} else if len(items) > 0 {
		return errors.New("remove linked worktrees before migrating references")
	}
	if exists(r.file("MERGE_HEAD")) || exists(r.file(replayFile)) || exists(r.file(sequenceFile)) {
		return errors.New("finish the active operation before migrating")
	}
	return r.mutate("migrate-refs", func() error {
		refs, err := r.refs()
		if err != nil {
			return err
		}
		names, err := r.logNames()
		if err != nil {
			return err
		}
		values := map[string]string{}
		for _, name := range append(keys(refs), "HEAD") {
			b, e := r.refBytes(name)
			if os.IsNotExist(e) && refs[name] != "" {
				values[name] = refs[name]
				continue
			}
			if e != nil {
				return e
			}
			v := strings.TrimSpace(string(b))
			if sym, ok := strings.CutPrefix(v, "ref: "); ok {
				if validRef(sym) != nil {
					return errTable
				}
			} else if !r.validID(v) {
				return errTable
			}
			values[name] = v
		}
		logs := map[string][]byte{}
		for _, name := range names {
			b, e := r.refBytes("logs/" + name)
			if e != nil {
				return e
			}
			if _, e = parseLog(b); e != nil {
				return e
			}
			logs[name] = b
		}
		if o.has("--dry-run") {
			fmt.Fprintf(w, "Would migrate %d references and %d reflogs to %s\n", len(values), len(logs), target)
			return nil
		}
		if r.tables {
			t, e := r.refStack()
			if e != nil {
				return e
			}
			for name, v := range t.refs {
				if _, ok := values[name]; !ok {
					if validRef(name) != nil {
						return fmt.Errorf("cannot migrate special ref %s", name)
					}
					values[name] = v
				}
			}
			if e = r.expect(tableList, t.manifest); e != nil {
				return e
			}
			// Git may leave a non-directory placeholder at refs/heads.
			stub := false
			if st, e := os.Lstat(r.file("refs/heads")); e == nil && !st.IsDir() {
				b, e := os.ReadFile(r.file("refs/heads"))
				if e != nil || !strings.Contains(string(b), "reftable") {
					return errors.New("unexpected refs/heads placeholder")
				}
				if e = r.setMeta("refs/heads", nil); e != nil {
					return e
				}
				stub = true
			}
			var packed strings.Builder
			for _, name := range keys(values) {
				v := values[name]
				if stub && strings.HasPrefix(name, headsPrefix) {
					if !r.validID(v) {
						return errors.New("symbolic branch behind placeholder")
					}
					fmt.Fprintln(&packed, v, name)
					continue
				}
				if name != "HEAD" {
					if e = r.expect(name, nil); e != nil {
						return e
					}
				}
				if e = r.setMeta(name, []byte(v+"\n")); e != nil {
					return e
				}
			}
			if packed.Len() != 0 {
				if e = r.expect("packed-refs", nil); e != nil {
					return e
				}
				if e = r.setMeta("packed-refs", []byte(packed.String())); e != nil {
					return e
				}
			}
			for name, b := range logs {
				if e = r.expect("logs/"+name, nil); e != nil {
					return e
				}
				if e = r.setMeta("logs/"+name, b); e != nil {
					return e
				}
			}
			if e = r.setMeta(tableList, nil); e != nil {
				return e
			}
		} else {
			// Keep symbolic refs, including remote HEADs, rather than flattening them.
			err = filepath.WalkDir(r.file("refs"), func(p string, d os.DirEntry, e error) error {
				if e != nil {
					return e
				}
				if d.IsDir() {
					return nil
				}
				name, e := filepath.Rel(r.dir, p)
				if e != nil {
					return e
				}
				name = filepath.ToSlash(name)
				if validRef(name) != nil || !d.Type().IsRegular() {
					return fmt.Errorf("unexpected ref %s", name)
				}
				c, e := r.watch(name, false)
				if e != nil {
					return e
				}
				v := strings.TrimSpace(string(c.Before.data))
				if dest, ok := strings.CutPrefix(v, "ref: "); ok && validRef(dest) == nil {
					values[name] = v
				}
				if values[name] != v {
					return fmt.Errorf("reference %s changed", name)
				}
				return r.setMeta(name, nil)
			})
			if err != nil {
				return err
			}
			records := map[string]logEntry{}
			maxUpdate := uint64(1)
			for name, b := range logs {
				if e := r.expect("logs/"+name, b); e != nil {
					return e
				}
				list, e := parseLog(b)
				if e != nil {
					return e
				}
				for i, v := range list {
					u := uint64(i + 1)
					maxUpdate = max(maxUpdate, u)
					records[string(be.AppendUint64([]byte(name+"\x00"), ^u))] = v
				}
				if e = r.setMeta("logs/"+name, nil); e != nil {
					return e
				}
			}
			raw, e := tableEncode(r.hashSize(), 1, maxUpdate, values, records)
			if e != nil {
				return e
			}
			name := tableName(1, maxUpdate, raw)
			if e = r.expect(tableList, nil); e != nil {
				return e
			}
			if e = r.setMeta("reftable/"+name, raw); e != nil {
				return e
			}
			if e = r.setMeta(tableList, []byte(name+"\n")); e != nil {
				return e
			}
			if e = r.setMeta("HEAD", []byte("ref: refs/heads/.invalid\n")); e != nil {
				return e
			}
			if e = r.setMeta("packed-refs", nil); e != nil {
				return e
			}
		}
		extra := "[core]\n\trepositoryformatversion = 1\n"
		if target == "reftable" {
			extra += "[extensions]\n\trefstorage = reftable\n"
		}
		return r.editConfig(func(sec, k, v, row string) string {
			if strings.EqualFold(sec, "extensions") && k == "refstorage" || strings.EqualFold(sec, "core") && k == "repositoryformatversion" {
				return ""
			}
			return row
		}, extra)
	})
}
