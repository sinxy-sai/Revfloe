package vcs

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

func (r *repo) commitID(rev string) (string, error) {
	id, err := r.resolve(rev)
	if err != nil {
		return "", err
	}
	return r.peel(id, "commit")
}

func (r *repo) planRebase(args []string, opt options) (*rebaseState, error) {
	ref, tip, err := r.head()
	if err != nil {
		return nil, err
	}
	if tip == "" {
		return nil, errors.New("no commits yet")
	}
	interactive := opt.has("-i") || opt.has("--interactive") || opt.has("--todo")
	if opt.has("--autosquash") && !interactive {
		return nil, errors.New("--autosquash requires interactive rebase")
	}
	if mode := opt["--rebase-merges"]; mode != "" && mode != "no-rebase-cousins" && mode != "rebase-cousins" {
		return nil, errors.New("invalid --rebase-merges mode")
	}
	if opt.has("--root") && len(args) != 0 || !opt.has("--root") && len(args) != 1 {
		return nil, errors.New("specify one upstream or --root")
	}
	var onto, base, upstream string
	if !opt.has("--root") {
		onto, err = r.commitID(args[0])
		if err != nil {
			return nil, err
		}
		base, err = r.base(tip, onto)
		if err != nil {
			return nil, err
		}
		if base == "" {
			return nil, errors.New("unrelated histories")
		}
		upstream = onto
		if base == onto && !interactive && !opt.has("--onto") && !opt.has("--exec") && !opt.has("-f") && !opt.has("--force-rebase") && !opt.has("-r") && !opt.has("--rebase-merges") {
			return nil, nil
		}
	}
	if opt.has("--onto") {
		onto, err = r.commitID(opt["--onto"])
		if err != nil {
			return nil, err
		}
	}
	if _, err = r.mergeSettings("rebase", opt); err != nil {
		return nil, err
	}
	s := &rebaseState{Version: 1, Ref: ref, Original: tip, Onto: onto, Head: onto, Strategy: opt.get("-X", opt["--strategy-option"])}
	s.Preserve = opt.has("-r") || opt.has("--rebase-merges")
	s.Empty = opt.get("--empty", "drop")
	if opt.has("--keep-empty") {
		s.Empty = "keep"
	}
	switch s.Empty {
	case "keep", "drop", "stop", "ask":
	default:
		return nil, errors.New("expected --empty=keep, drop or stop")
	}
	if s.Preserve {
		s.Rewritten = map[string]string{}
	}
	rangeArgs := []string{tip}
	if upstream != "" {
		rangeArgs = append(rangeArgs, "^"+upstream)
	}
	list, e := r.walkHistory(rangeArgs, options{"--reverse": ""})
	if e != nil {
		return nil, e
	}
	for _, v := range list {
		if r.shallow[v.id] {
			return nil, errors.New("deepen history before replaying a shallow boundary")
		}
		if len(v.c.parents) > 1 && !s.Preserve {
			continue
		}
		s.Todo = append(s.Todo, replayStep{"pick", v.id})
	}
	if interactive && len(s.Todo) > 0 {
		if opt.has("--autosquash") || gitTrue(r.setting("rebase", "autosquash")) && !opt.has("--no-autosquash") {
			s.Todo, err = r.autosquash(s.Todo)
			if err != nil {
				return nil, err
			}
		}
		s.Todo, err = r.editTodo(s.Todo, false, opt)
		if err != nil {
			return nil, err
		}
	}
	if err = s.checkPlan(); err != nil {
		return nil, err
	}
	if opt.has("--exec") {
		commands := strings.Split(opt["--exec"], "\n")
		steps := s.Todo
		s.Todo = nil
		for i, step := range steps {
			s.Todo = append(s.Todo, step)
			if step.Action == "label" || step.Action == "reset" || step.Action == "drop" || step.Action == "break" || step.Action == "exec" || i+1 < len(steps) && foldStep(steps[i+1].Action) {
				continue
			}
			for _, line := range commands {
				if strings.TrimSpace(line) == "" || strings.ContainsAny(line, "\r\x00") {
					return nil, errors.New("invalid exec command")
				}
				s.Todo = append(s.Todo, replayStep{"exec", line})
			}
		}
	}
	return s, nil
}

func (s *rebaseState) checkPlan() error {
	for _, step := range s.Todo {
		if step.Action == "label" || step.Action == "reset" || mergeStep(step.Action) {
			if !s.Preserve {
				return errors.New("label, reset and merge require --rebase-merges")
			}
			if s.Labels == nil {
				s.Labels = map[string]string{"onto": s.Onto}
			}
		}
	}
	return nil
}
func firstParent(c commit) string {
	if len(c.parents) == 0 {
		return ""
	}
	return c.parents[0]
}

func (r *repo) rebase(args []string, opt options, w io.Writer) error {
	if exists(r.file("MERGE_HEAD")) || exists(r.file("CHERRY_PICK_HEAD")) || exists(r.file("REVERT_HEAD")) {
		return errors.New("finish the other history operation first")
	}
	action := ""
	for _, flag := range []string{"--continue", "--abort", "--skip", "--quit", "--edit-todo", "--show-current-patch"} {
		if !opt.has(flag) {
			continue
		}
		if len(args) != 0 || len(opt) > 1 && !(flag == "--edit-todo" && opt.has("--todo") && len(opt) == 2) {
			return errors.New("invalid combination of rebase options")
		}
		action = flag
	}
	if action == "" {
		if exists(r.file(replayFile)) || exists(r.file("REBASE_HEAD")) {
			return errors.New("rebase already in progress")
		}
		if opt.has("--autosquash") && opt.has("--no-autosquash") {
			return errors.New("conflicting autosquash options")
		}
		s, err := r.planRebase(args, opt)
		if err != nil {
			return err
		}
		if s == nil {
			fmt.Fprintln(w, "Already up to date.")
			return nil
		}
		if err = r.setMeta("ORIG_HEAD", []byte(s.Original+"\n")); err != nil {
			return err
		}
		if s.Onto != "" {
			if err = r.appendLog("HEAD", s.Original, s.Onto, "rebase (start): checkout "+s.Onto, false); err != nil {
				return err
			}
		}
		return r.runSteps(s, action, w)
	}
	if action == "--quit" {
		if !exists(r.file(replayFile)) {
			return errors.New("no Revfloe rebase in progress")
		}
		if err := r.setMeta("MERGE_RR", nil); err != nil {
			return err
		}
		return r.saveRebase(nil)
	}
	s, err := r.resumeState()
	if err != nil {
		return err
	}
	switch action {
	case "--abort":
		return r.abortRebase(s, w)
	case "--edit-todo":
		if len(s.Todo) == 0 {
			return errors.New("no remaining rebase steps")
		}
		s.Todo, err = r.editTodo(s.Todo, s.Applied > 0 || s.Phase == "conflict", opt)
		if err != nil {
			return err
		}
		if err = s.checkPlan(); err != nil {
			return err
		}
		return r.saveRebase(s)
	case "--show-current-patch":
		if s.Step.ID == "" || s.Step.Action == "exec" {
			return errors.New("no current patch")
		}
		c, err := r.getCommit(s.Step.ID)
		if err != nil {
			return err
		}
		a, err := r.files(firstParent(c))
		if err != nil {
			return err
		}
		b, err := r.files(s.Step.ID)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "commit %s\n\n%s\n", s.Step.ID, c.message)
		return r.diffTrees(w, nil, a, b, nil, nil)
	case "--skip":
		if s.Phase != "conflict" && s.Phase != "exec" {
			return errors.New("--skip requires a conflicted patch or exec stop")
		}
	}
	return r.runSteps(s, action, w)
}

func (r *repo) recordStep(s *rebaseState, files snapshot, empty bool) error {
	step := s.Step
	c, err := r.getCommit(step.ID)
	if err != nil {
		return err
	}
	author, msg := c.author, c.message
	parents := []string{s.Head}
	if s.Preserve {
		parents = s.Parents
		if len(parents) == 0 {
			parents = []string{s.Head}
		}
		defer func() { s.Rewritten[step.ID] = s.Head }()
	}
	if foldStep(step.Action) {
		if s.Applied == 0 {
			return errors.New("no preceding replayed commit to fold into")
		}
		last, err := r.getCommit(s.Head)
		if err != nil {
			return err
		}
		author, parents = last.author, last.parents
		switch step.Action {
		case "fixup":
			msg = last.message
		case "squash":
			msg, err = r.editMessage(strings.TrimRight(last.message, "\n")+"\n\n"+msg, true)
		case "fixup -C", "fixup -c":
			if strings.HasPrefix(msg, "amend! ") {
				_, msg, _ = strings.Cut(msg, "\n\n")
			}
			if step.Action == "fixup -c" {
				msg, err = r.editMessage(msg, false)
			}
		}
	} else {
		if empty && s.Head != "" && step.Action == "pick" && s.Empty != "keep" && len(parents) < 2 {
			parent, err := r.files(firstParent(c))
			if err != nil {
				return err
			}
			original, err := r.files(step.ID)
			if err != nil {
				return err
			}
			if !maps.Equal(parent, original) {
				return nil
			}
		}
		if step.Action == "reword" || strings.HasPrefix(step.Action, "merge -c ") {
			msg, err = r.editMessage(msg, false)
		}
		s.Applied++
	}
	if err != nil {
		return err
	}
	next, err := r.commitAs(files, parents, msg, author)
	if err != nil {
		return err
	}
	if err = r.appendLog("HEAD", s.Head, next, "rebase ("+step.Action+"): "+strings.Split(msg, "\n")[0], false); err != nil {
		return err
	}
	s.Head = next
	return nil
}

// Compute an uninterrupted sequence on immutable snapshots. Only publish
// once per command: at a deliberate stop, a conflict, or the final update.
func (r *repo) runSteps(s *rebaseState, action string, w io.Writer) error {
	_, tip, err := r.head()
	if err != nil {
		return err
	}
	from, err := r.files(tip)
	if err != nil {
		return err
	}
	current, err := r.files(s.Head)
	if err != nil {
		return err
	}
	discard := s.Paths
	s.Paths = nil
	phase := s.Phase
	s.Phase = ""
	var conflicts map[string][]record
	if action == "--continue" {
		idx, err := r.readIndex()
		if err != nil {
			return err
		}
		resolved, err := idx.state()
		if err != nil {
			return err
		}
		if phase == "conflict" {
			if err = r.recordRR(idx, false); err != nil {
				return err
			}
			if err = r.recordStep(s, resolved, maps.Equal(resolved, current)); err != nil {
				return err
			}
			if s.Step.Action == "edit" {
				s.Phase = "edit"
				s.Paths = discard
			}
			from, current = resolved, resolved
		} else if !maps.Equal(resolved, current) {
			return errors.New("staged changes remain. Commit them or use commit --amend before continuing")
		}
	}
	if s.Preserve && s.Step.ID != "" && (phase == "edit" || action == "--skip" && phase == "conflict") {
		s.Rewritten[s.Step.ID] = s.Head
	}
	for s.Phase == "" && len(s.Todo) > 0 {
		step := s.Todo[0]
		s.Step, s.Todo = step, s.Todo[1:]
		if step.Action == "label" || step.Action == "reset" {
			if s.Labels == nil {
				return errors.New("invalid label plan")
			}
			if step.Action == "label" {
				s.Labels[step.ID] = s.Head
			} else {
				head, ok := s.Labels[step.ID]
				if !ok {
					return fmt.Errorf("unknown rebase label %s", step.ID)
				}
				s.Head = head
				current, err = r.files(head)
				if err != nil {
					return err
				}
			}
			continue
		}
		if step.Action == "exec" {
			if s.Head == "" {
				return errors.New("cannot execute before root")
			}
			s.Phase = "exec"
			break
		}
		if step.Action == "drop" && !s.Preserve {
			continue
		}
		if step.Action == "break" {
			if s.Head == "" {
				return errors.New("cannot break before the root commit")
			}
			s.Phase = "break"
			break
		}
		c, err := r.getCommit(step.ID)
		if err != nil {
			return err
		}
		if s.Labels != nil {
			s.Parents = []string{s.Head}
			if step.Action == "drop" {
				continue
			}
			if mergeStep(step.Action) {
				if len(c.parents) < 2 {
					return errors.New("expected original merge commit")
				}
				for _, label := range strings.Fields(step.Action)[2:] {
					id, ok := s.Labels[label]
					if !ok || id == "" || s.Head == "" {
						return fmt.Errorf("missing merge parent %q", label)
					}
					if !slices.Contains(s.Parents, id) {
						s.Parents = append(s.Parents, id)
					}
				}
			}
		} else if s.Preserve {
			s.Parents = nil
			for _, parent := range c.parents {
				id, ok := s.Rewritten[parent]
				if !ok {
					id = s.Onto
				}
				if id != "" && !slices.Contains(s.Parents, id) {
					s.Parents = append(s.Parents, id)
				}
			}
			s.Head = s.Onto
			if len(s.Parents) > 0 {
				s.Head = s.Parents[0]
			}
			current, err = r.files(s.Head)
			if err != nil {
				return err
			}
			if step.Action == "drop" {
				s.Rewritten[step.ID] = s.Head
				continue
			}
		}
		ancestor, err := r.files(firstParent(c))
		if err != nil {
			return err
		}
		patch, err := r.files(step.ID)
		if err != nil {
			return err
		}
		cfg, err := r.mergeSettings(step.ID[:7], options{"-X": s.Strategy})
		if err != nil {
			return err
		}
		var merged snapshot
		var problems map[string][]record
		if len(s.Parents) > 1 {
			merged, problems, err = r.rebuildMerge(s.Parents, c, patch, cfg)
		} else {
			merged, problems, err = r.combine(ancestor, current, patch, cfg)
		}
		if err != nil {
			return err
		}
		if len(problems) > 0 || (s.Empty == "stop" || s.Empty == "ask") && maps.Equal(merged, current) && !maps.Equal(ancestor, patch) {
			s.Paths = affectedPaths(current, merged, problems)
			s.Phase = "conflict"
			conflicts = problems
			current = merged
			break
		}
		if err = r.recordStep(s, merged, maps.Equal(current, merged)); err != nil {
			return err
		}
		if step.Action == "edit" {
			s.Phase = "edit"
			s.Paths = affectedPaths(current, merged, nil)
		}
		current = merged
	}
	if s.Head == "" {
		return errors.New("rebase cannot leave an empty history")
	}
	finish := func() error {
		if s.Phase != "" {
			if err := r.setMeta("HEAD", []byte(s.Head+"\n")); err != nil {
				return err
			}
			return r.saveRebase(s)
		}
		if s.Ref != "HEAD" {
			if err := r.moveRef(s.Ref, s.Original, s.Head, "rebase (finish): "+s.Ref+" onto "+s.Onto, false); err != nil {
				return err
			}
		}
		if err := r.setHead(s.Ref, s.Head, s.Head, "rebase (finish): returning to "+s.Ref); err != nil {
			return err
		}
		return r.saveRebase(nil)
	}
	if action == "--skip" {
		err = r.discardStep(from, current, discard, conflicts, true, finish)
	} else {
		err = r.transition(from, current, conflicts, false, finish)
	}
	if err != nil {
		return err
	}
	switch s.Phase {
	case "exec":
		return nil
	case "conflict":
		if len(conflicts) == 0 {
			return mergeConflict{errors.New("commit became empty, use --skip or --continue")}
		}
		return mergeConflict{fmt.Errorf("could not apply %s. Conflicts in %s. Resolve with add or rm, then run rebase --continue, --skip or --abort", s.Step.ID[:7], strings.Join(keys(conflicts), ", "))}
	case "edit":
		fmt.Fprintf(w, "Stopped at %s. Use commit --amend, then rebase --continue.\n", s.Head[:7])
	case "break":
		fmt.Fprintln(w, "Stopped at break. Run rebase --continue to resume.")
	default:
		fmt.Fprintf(w, "rebase %s -> %s\n", s.Original[:7], s.Head[:7])
	}
	return nil
}
