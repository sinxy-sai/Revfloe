package vcs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const replayFile = "REVFLOE_REBASE"

// Every pause is a transaction boundary. The original branch still points
// to Original until the last step, while HEAD is detached at Head.
type rebaseState struct {
	Version                   int
	Ref, Original, Onto, Head string
	Strategy                  string
	Applied                   int
	Phase                     string
	Step                      replayStep
	Todo                      []replayStep
	Paths                     []string
	Preserve                  bool
	Labels                    map[string]string
	Rewritten                 map[string]string
	Parents                   []string
	Empty                     string
}

func (r *repo) readRebase() (*rebaseState, error) {
	var raw []byte
	if r.tx != nil {
		c, err := r.watch(replayFile, false)
		if err != nil {
			return nil, err
		}
		raw = c.Before.data
	} else {
		var err error
		raw, err = os.ReadFile(r.file(replayFile))
		if err != nil {
			return nil, err
		}
	}
	s := &rebaseState{}
	invalid := errors.New("invalid Revfloe rebase state")
	if len(raw) == 0 {
		return nil, errors.New("no Revfloe rebase in progress")
	}
	if json.Unmarshal(raw, s) != nil || s.Version != 1 || !validOID(s.Original) || !validOID(s.Head) || s.Onto != "" && !validOID(s.Onto) || s.Applied < 0 {
		return nil, invalid
	}
	if s.Ref != "HEAD" && (!strings.HasPrefix(s.Ref, "refs/heads/") || validRef(s.Ref) != nil) {
		return nil, invalid
	}
	for label, id := range s.Labels {
		if !replayLabel(label) || id != "" && !validOID(id) {
			return nil, invalid
		}
	}
	if s.Preserve && s.Rewritten == nil {
		return nil, invalid
	}
	for _, p := range s.Parents {
		if !validOID(p) {
			return nil, invalid
		}
	}
	for a, b := range s.Rewritten {
		if !validOID(a) || b != "" && !validOID(b) {
			return nil, invalid
		}
	}
	if s.Phase == "exec" && s.Step.Action != "exec" {
		return nil, invalid
	}
	if s.Phase != "exec" && s.Phase != "edit" && s.Phase != "break" && s.Phase != "conflict" {
		return nil, invalid
	}
	if s.Phase == "break" && s.Step.Action != "break" || s.Phase == "edit" && s.Step.Action != "edit" || s.Phase == "conflict" && s.Step.ID == "" {
		return nil, invalid
	}
	for _, step := range append([]replayStep{s.Step}, s.Todo...) {
		if (step.Action == "label" || step.Action == "reset") && replayLabel(step.ID) {
			continue
		}
		if step.Action == "exec" && step.ID != "" && !strings.ContainsAny(step.ID, "\r\n\x00") {
			continue
		}
		if step.Action == "break" && step.ID == "" {
			continue
		}
		if !validOID(step.ID) || todoActions[step.Action] != step.Action && !foldStep(step.Action) && !mergeStep(step.Action) || step.Action == "" {
			return nil, invalid
		}
	}
	for _, p := range s.Paths {
		if r.validatePath(p) != nil {
			return nil, invalid
		}
	}
	return s, nil
}

func (r *repo) resumeState() (*rebaseState, error) {
	s, err := r.readRebase()
	if err != nil {
		return nil, err
	}
	ref, tip, err := r.head()
	if err != nil {
		return nil, err
	}
	if ref != "HEAD" || tip != s.Head {
		return nil, errors.New("HEAD changed outside the paused rebase")
	}
	if s.Ref != "HEAD" {
		if err := r.expectRef(s.Ref, s.Original); err != nil {
			return nil, err
		}
	}
	if s.Step.ID != "" && s.Step.Action != "exec" {
		if err := r.expect("REBASE_HEAD", []byte(s.Step.ID+"\n")); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (r *repo) saveRebase(s *rebaseState) error {
	var data, step []byte
	if s != nil {
		raw, err := json.Marshal(s)
		if err != nil {
			return err
		}
		data = append(raw, '\n')
		if s.Step.ID != "" && s.Step.Action != "exec" {
			step = []byte(s.Step.ID + "\n")
		}
	}
	if err := r.setMeta(replayFile, data); err != nil {
		return err
	}
	return r.setMeta("REBASE_HEAD", step)
}

func (r *repo) rebaseStatus(w io.Writer) error {
	if exists(r.file(replayFile)) {
		s, err := r.readRebase()
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "Rebasing %s (%s), %d steps remaining.\n", strings.TrimPrefix(s.Ref, "refs/heads/"), s.Phase, len(s.Todo))
		if s.Phase == "conflict" {
			fmt.Fprintln(w, "Resolve conflicts with add or rm, or run rebase --skip.")
		}
		fmt.Fprintln(w, "Run rebase --continue to resume or rebase --abort to restore the original checkout.")
	} else if exists(r.file("MERGE_HEAD")) {
		fmt.Fprintln(w, "Merge in progress. Resolve conflicts with add or rm, then run merge --continue or merge --abort.")
	}
	return nil
}

func affectedPaths(before, after snapshot, conflicts map[string][]record) []string {
	changed := map[string]bool{}
	for name, e := range before {
		if after[name] != e {
			changed[name] = true
		}
	}
	for name, e := range after {
		if before[name] != e {
			changed[name] = true
		}
	}
	for name := range conflicts {
		changed[name] = true
	}
	return keys(changed)
}

// Abort and skip may discard tracked conflict contents, including paths
// already staged as resolved. Preserve unrelated edits and never classify
// an untracked obstruction as a file owned by the operation.
func (r *repo) discardStep(before, after snapshot, paths []string, conflicts map[string][]record, skipping bool, finish func() error) error {
	if exists(r.file("MERGE_RR")) {
		if err := r.setMeta("MERGE_RR", nil); err != nil {
			return err
		}
	}
	if len(conflicts) > 0 {
		var err error
		conflicts, err = r.reuseRR(after, conflicts)
		if err != nil {
			return err
		}
	}
	if err := r.checkSnapshot(after); err != nil {
		return err
	}
	idx, err := r.readIndex()
	if err != nil {
		return err
	}
	r.attr = r.attributesFor(idx.attrSource(), fromWork)
	sparse, err := r.sparseRules()
	if err != nil {
		return err
	}
	changed := map[string]bool{}
	from := snapshot{}
	if skipping {
		// The next patch can touch a file unrelated to the skipped one.
		// Never overwrite edits made there while resolving conflicts.
		owned := map[string]bool{}
		for _, p := range paths {
			owned[p] = true
		}
		for _, p := range affectedPaths(before, after, conflicts) {
			if owned[p] {
				continue
			}
			rec := idx.normal(p)
			if rec.entry != before[p] || rec.intent || len(idx.entries[p]) > 0 && rec.id == "" {
				return fmt.Errorf("staged changes in %s", p)
			}
			if rec.skip || rec.id == "" {
				continue
			}
			if _, err := r.watch(p, true); err != nil {
				return err
			}
			disk, err := r.disk(p, rec.entry)
			if err != nil {
				return err
			}
			if disk != rec.entry {
				return fmt.Errorf("local changes in %s", p)
			}
		}
	}
	for _, p := range append(affectedPaths(before, after, conflicts), paths...) {
		if changed[p] {
			continue
		}
		list := idx.entries[p]
		skip := idx.normal(p).skip || len(list) == 0 && sparse.excluded(p)
		if len(list) != 0 {
			from[p] = list[0].entry
		}
		delete(idx.entries, p)
		delete(idx.undo, p)
		if e := after[p]; e.id != "" {
			idx.entries[p] = []record{{entry: e, skip: skip}}
		}
		if unmerged := conflicts[p]; len(unmerged) > 0 {
			if skip {
				return fmt.Errorf("conflict outside sparse checkout: %s", p)
			}
			idx.entries[p] = unmerged
		}
		if !skip {
			changed[p] = true
		}
	}
	return r.applyFiles(from, after, after, changed, func() error { return r.replaceIndex(idx, finish) })
}

func (r *repo) abortRebase(s *rebaseState, w io.Writer) error {
	before, err := r.files(s.Head)
	if err != nil {
		return err
	}
	original, err := r.files(s.Original)
	if err != nil {
		return err
	}
	err = r.discardStep(before, original, s.Paths, nil, false, func() error {
		if err := r.setHead(s.Ref, s.Head, s.Original, "rebase (abort): returning to "+s.Ref); err != nil {
			return err
		}
		return r.saveRebase(nil)
	})
	if err == nil {
		fmt.Fprintln(w, "Rebase aborted. Restored", s.Original[:7])
	}
	return err
}

func (r *repo) amend(message string, w io.Writer) error {
	if exists(r.file("MERGE_HEAD")) {
		return errors.New("cannot amend during a merge")
	}
	ref, tip, err := r.head()
	if err != nil {
		return err
	}
	if r.shallow[tip] {
		return errors.New("deepen history before amending a shallow boundary")
	}
	c, err := r.getCommit(tip)
	if err != nil {
		return err
	}
	var s *rebaseState
	if exists(r.file(replayFile)) {
		s, err = r.resumeState()
		if err != nil {
			return err
		}
		if s.Phase != "edit" {
			return errors.New("amend requires an edit stop")
		}
	}
	idx, err := r.commitStage()
	if err != nil {
		return err
	}
	files, err := idx.state()
	if err != nil {
		return err
	}
	if message == "" {
		message = c.message
	}
	message, err = r.hookMessage(message)
	if err != nil {
		return err
	}
	id, err := r.commitAs(files, c.parents, message, c.author)
	if err != nil {
		return err
	}
	if err = r.update(ref, tip, id, "commit (amend): "+strings.Split(message, "\n")[0]); err != nil {
		return err
	}
	if s != nil {
		s.Head = id
		if err = r.saveRebase(s); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "[amend %s] %s\n", id[:7], strings.Split(message, "\n")[0])
	return nil
}
