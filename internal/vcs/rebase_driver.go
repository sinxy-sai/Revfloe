package vcs

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

const autoStashFile = "REVFLOE_AUTOSTASH"

func (r *repo) startAuto(w io.Writer) error {
	return r.mutate("rebase-autostash", func() error {
		if exists(r.file(autoStashFile)) || exists(r.file("MERGE_HEAD")) {
			return errors.New("another operation is in progress")
		}
		if e := r.saveStash(options{"-m": "autostash"}, w); e != nil {
			return e
		}
		c, e := r.watch(stashRef, false)
		if e != nil {
			return e
		}
		if c.After.Hash == c.Before.Hash {
			return nil
		}
		return r.setMeta(autoStashFile, c.After.data)
	})
}
func (r *repo) finishAuto(quit bool, w io.Writer) error {
	if !exists(r.file(autoStashFile)) {
		return nil
	}
	var attempted string
	err := r.mutate("rebase-autostash", func() error {
		c, e := r.watch(autoStashFile, false)
		if e != nil {
			return e
		}
		id := strings.TrimSpace(string(c.Before.data))
		top, e := r.ref(stashRef)
		if e != nil {
			return e
		}
		if e = r.setMeta(autoStashFile, nil); e != nil {
			return e
		}
		if quit || !validOID(id) || id != top {
			fmt.Fprintln(w, "Autostash retained. Check stash list.")
			return nil
		}
		attempted = id
		if e = r.stashCommand([]string{"pop"}, options{"--index": ""}, w); e != nil {
			return fmt.Errorf("restore autostash %s: %w", id, e)
		}
		fmt.Fprintln(w, "Applied autostash.")
		return nil
	})
	if err != nil && attempted != "" && exists(r.file(autoStashFile)) {
		// A failed index restore leaves the normal stash entry intact. Release
		// only our exact marker so it cannot pop a later stash on another rebase.
		cleanup := r.mutate("autostash-retain", func() error {
			if e := r.expect(autoStashFile, []byte(attempted+"\n")); e != nil {
				return e
			}
			return r.setMeta(autoStashFile, nil)
		})
		return errors.Join(err, cleanup)
	}
	return err
}

// Exec runs only after the checkout transaction is durably published and
// the writer lock released. A failed command is a resumable stop.
func (r *repo) rebaseCommand(args []string, o options, w io.Writer) error {
	active := exists(r.file(replayFile))
	start := !active && !o.has("--continue") && !o.has("--abort") && !o.has("--skip") && !o.has("--quit") && !o.has("--edit-todo") && !o.has("--show-current-patch")
	if start && len(args) == 0 && !o.has("--root") {
		ref, _, e := r.head()
		if e != nil {
			return e
		}
		if ref != "HEAD" {
			if id, e := r.commitID("@{upstream}"); e == nil {
				args = []string{id}
			}
		}
	}
	auto := start && !o.has("--no-autostash") && (o.has("--autostash") || gitTrue(r.setting("rebase", "autostash")))
	if auto {
		if e := r.startAuto(w); e != nil {
			return e
		}
	}
	for {
		var report strings.Builder
		err := r.mutate("rebase", func() error { return r.rebase(args, o, &report) })
		if err == nil {
			fmt.Fprint(w, report.String())
		}
		if !exists(r.file(replayFile)) {
			if auto || active {
				if e := r.finishAuto(o.has("--quit"), w); e != nil {
					return errors.Join(err, e)
				}
			}
			return err
		}
		if err != nil || o.has("--show-current-patch") || o.has("--edit-todo") {
			return err
		}
		s, e := r.readRebase()
		if e != nil {
			return e
		}
		if s.Phase != "exec" {
			return nil
		}
		line := s.Step.ID
		fmt.Fprintln(w, "Executing:", line)
		cmd := exec.Command("/bin/sh", "-c", line)
		if runtime.GOOS == "windows" {
			cmd = exec.Command("cmd.exe", "/d", "/s", "/c", line)
		}
		cmd.Dir = r.root
		cmd.Stdin = os.Stdin
		cmd.Stdout = w
		cmd.Stderr = w
		cmd.Env = childEnv()
		if e = cmd.Run(); e != nil {
			return fmt.Errorf("exec failed: %w. Fix and run rebase --continue or --abort", e)
		}
		active = true
		args = nil
		o = options{"--continue": ""}
	}
}

func (r *repo) mergeParents(parents []string, cfg mergeOptions) (snapshot, map[string][]record, error) {
	current, e := r.files(parents[0])
	if e != nil {
		return nil, nil, e
	}
	for i := 1; i < len(parents); i++ {
		bases, e := r.bestBases(parents[:i], parents[i])
		if e != nil {
			return nil, nil, e
		}
		base, e := r.mergeAncestor(bases, 0)
		if e != nil {
			return nil, nil, e
		}
		right, e := r.files(parents[i])
		if e != nil {
			return nil, nil, e
		}
		merged, problems, e := r.combine(base, current, right, cfg)
		if e != nil || len(problems) > 0 {
			if i < len(parents)-1 {
				return nil, nil, errors.New("cannot rebuild conflicted octopus merge")
			}
			return merged, problems, e
		}
		current = merged
	}
	return current, nil, nil
}
func (r *repo) rebuildMerge(parents []string, c commit, patch snapshot, cfg mergeOptions) (snapshot, map[string][]record, error) {
	result, problems, e := r.mergeParents(parents, cfg)
	if e != nil {
		return nil, nil, e
	}
	old, conflicts, e := r.mergeParents(c.parents, cfg)
	if e != nil {
		return nil, nil, e
	}
	// Only reuse manual resolutions when all three original stage IDs and
	// modes are unchanged. A changed input must stay visible to the user.
	for name, list := range problems {
		prior, ok := conflicts[name]
		if !ok || indexStages(prior) != indexStages(list) {
			continue
		}
		setSnapshotEntry(result, name, patch[name])
		delete(problems, name)
	}
	if len(problems) > 0 {
		return result, problems, nil
	}
	for name := range conflicts {
		if result[name] != patch[name] && result[name] != old[name] {
			setSnapshotEntry(old, name, patch[name])
		}
	}
	if maps.Equal(old, patch) {
		return result, nil, nil
	}
	return r.combine(old, result, patch, cfg)
}
