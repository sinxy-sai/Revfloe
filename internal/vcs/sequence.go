package vcs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
)

const sequenceFile = "REVFLOE_SEQUENCE"

type seqItem struct {
	ID   string
	Mail *mailItem
}
type seqState struct {
	Command, Ref, Original, Head, StartTree, CurrentTree string
	Mainline                                             int
	NoCommit, Origin, AllowEmpty, Three, FF              bool
	Strategy                                             string
	Todo                                                 []seqItem
	Paths                                                []string
}

func (s *seqState) marker() string {
	if s.Command == "cherry-pick" {
		return "CHERRY_PICK_HEAD"
	}
	if s.Command == "revert" {
		return "REVERT_HEAD"
	}
	return ""
}
func (r *repo) seqMessage(s *seqState, item seqItem) (string, string, error) {
	if item.Mail != nil {
		return item.Mail.Message, item.Mail.Author, nil
	}
	c, e := r.getCommit(item.ID)
	if e != nil {
		return "", "", e
	}
	if s.Command == "revert" {
		return fmt.Sprintf("Revert %q\n\nThis reverts commit %s.", strings.Split(c.message, "\n")[0], item.ID), "", nil
	}
	if s.Origin {
		c.message = strings.TrimRight(c.message, "\n") + "\n\n(cherry picked from commit " + item.ID + ")\n"
	}
	return c.message, c.author, nil
}
func (r *repo) writeSequence(s *seqState, stop bool) error {
	var data, marker, msg []byte
	if stop {
		raw, e := json.Marshal(s)
		if e != nil {
			return e
		}
		data = append(raw, '\n')
		marker = []byte(s.Todo[0].ID + "\n")
		m, _, e := r.seqMessage(s, s.Todo[0])
		if e != nil {
			return e
		}
		msg = []byte(strings.TrimRight(m, "\n") + "\n")
	}
	if f := s.marker(); f != "" {
		if e := r.setMeta(f, marker); e != nil {
			return e
		}
	}
	if e := r.setMeta("MERGE_MSG", msg); e != nil {
		return e
	}
	return r.setMeta(sequenceFile, data)
}
func (r *repo) readSequence(cmd, ref, tip string) (*seqState, error) {
	c, e := r.watch(sequenceFile, false)
	if e != nil {
		return nil, e
	}
	s := &seqState{}
	bad := errors.New("missing or invalid " + cmd + " sequence")
	if json.Unmarshal(c.Before.data, s) != nil || s.Command != cmd || len(s.Todo) == 0 || !validOID(s.StartTree) || !validOID(s.CurrentTree) || !validOID(s.Original) || s.Mainline < 0 {
		return nil, bad
	}
	if s.Head != tip || s.Ref != ref {
		return nil, errors.New("HEAD changed during sequence")
	}
	for _, p := range s.Paths {
		if r.validatePath(p) != nil {
			return nil, bad
		}
	}
	for _, item := range s.Todo {
		if cmd == "am" {
			if item.Mail == nil || strings.ContainsAny(item.Mail.Author, "\x00\r\n") {
				return nil, bad
			}
		} else if !validOID(item.ID) || item.Mail != nil {
			return nil, bad
		}
	}
	if f := s.marker(); f != "" {
		if e = r.expect(f, []byte(s.Todo[0].ID+"\n")); e != nil {
			return nil, e
		}
	}
	return s, nil
}
func (r *repo) startSequence(s *seqState, args []string, o options) error {
	if exists(r.file(sequenceFile)) || exists(r.file("MERGE_HEAD")) || exists(r.file("REVERT_HEAD")) || exists(r.file("CHERRY_PICK_HEAD")) {
		return errors.New("another history operation in progress")
	}
	if s.Command == "am" {
		list, e := readMailbox(args)
		if e != nil {
			return e
		}
		for i := range list {
			s.Todo = append(s.Todo, seqItem{Mail: &list[i]})
		}
		s.Three = o.has("--3way") || o.has("-3")
		return nil
	}
	if len(args) == 0 {
		return errors.New("specify a commit or revision range")
	}
	s.NoCommit = o.has("-n") || o.has("--no-commit")
	s.Origin = o.has("-x")
	s.AllowEmpty = o.has("--allow-empty")
	s.Strategy = o.get("-X", o["--strategy-option"])
	s.FF = o.has("--ff")
	if s.FF && (s.Origin || s.NoCommit) {
		return errors.New("incompatible --ff options")
	}
	if o.has("-m") || o.has("--mainline") {
		n, e := strconv.Atoi(o.get("-m", o["--mainline"]))
		if e != nil || n < 1 {
			return errors.New("expected positive mainline number")
		}
		s.Mainline = n
	}
	var ids []string
	for _, arg := range args {
		if strings.Contains(arg, "..") || strings.HasPrefix(arg, "^") {
			list, e := r.rangeIDs(args, s.Command != "revert")
			if e != nil {
				return e
			}
			ids = list
			break
		}
		id, e := r.commitID(arg)
		if e != nil {
			return e
		}
		ids = append(ids, id)
	}
	for _, id := range ids {
		if r.shallow[id] {
			return errors.New("deepen before replaying a shallow boundary")
		}
		c, e := r.getCommit(id)
		if e != nil {
			return e
		}
		if len(c.parents) > 1 && s.Mainline == 0 || s.Mainline > len(c.parents) {
			return fmt.Errorf("select a valid mainline with -m for %s", id[:7])
		}
		s.Todo = append(s.Todo, seqItem{ID: id})
	}
	return nil
}
func (r *repo) seqApply(s *seqState, files snapshot, item seqItem) (snapshot, map[string][]record, error) {
	if item.Mail != nil {
		list, e := parsePatch(item.Mail.Patch, nil)
		if e != nil {
			return nil, nil, e
		}
		return r.patchTree(files, nil, list, s.Three, false)
	}
	c, e := r.getCommit(item.ID)
	if e != nil {
		return nil, nil, e
	}
	parent := firstParent(c)
	if s.Mainline > 0 {
		if len(c.parents) < s.Mainline {
			return nil, nil, errors.New("invalid parent")
		}
		parent = c.parents[s.Mainline-1]
	}
	a, e := r.files(parent)
	if e != nil {
		return nil, nil, e
	}
	b, e := r.files(item.ID)
	if e != nil {
		return nil, nil, e
	}
	if s.Command == "revert" {
		a, b = b, a
	}
	cfg, e := r.mergeSettings(item.ID[:7], options{"-X": s.Strategy})
	if e != nil {
		return nil, nil, e
	}
	return r.combine(a, files, b, cfg)
}
func (r *repo) seqCommit(s *seqState, files snapshot) error {
	item := s.Todo[0]
	s.Todo = s.Todo[1:]
	if s.NoCommit {
		return nil
	}
	if s.FF {
		c, e := r.getCommit(item.ID)
		if e != nil {
			return e
		}
		if firstParent(c) == s.Head && len(c.parents) == 1 {
			s.Head = item.ID
			return nil
		}
	}
	msg, author, e := r.seqMessage(s, item)
	if e != nil {
		return e
	}
	next, e := r.commitAs(files, []string{s.Head}, msg, author)
	if e == nil {
		s.Head = next
	}
	return e
}

func (r *repo) sequence(cmd string, args []string, o options, w io.Writer) error {
	ref, tip, e := r.head()
	if e != nil {
		return e
	}
	if tip == "" {
		return errors.New("initial commit required")
	}
	action := ""
	for _, k := range []string{"--abort", "--skip", "--continue", "--quit", "--resolved", "-r", "--show-current-patch"} {
		if o.has(k) {
			if len(args) > 0 || len(o) != 1 {
				return errors.New("invalid sequence options")
			}
			action = k
		}
	}
	s := &seqState{Command: cmd, Ref: ref, Original: tip, Head: tip}
	from, e := r.files(tip)
	if e != nil {
		return e
	}
	current := from
	var discard []string
	if action == "" {
		if e = r.startSequence(s, args, o); e != nil {
			return e
		}
		if s.NoCommit {
			idx, e := r.readIndex()
			if e != nil {
				return e
			}
			from, e = idx.state()
			if e != nil {
				return e
			}
			current = from
		}
		s.StartTree, e = r.writeTree(from)
		if e != nil {
			return e
		}
	} else {
		s, e = r.readSequence(cmd, ref, tip)
		if e != nil {
			return e
		}
		if action == "--show-current-patch" {
			_, e = io.WriteString(w, s.Todo[0].Mail.Patch)
			return e
		}
		if action == "--quit" {
			if e = r.setMeta("MERGE_RR", nil); e != nil {
				return e
			}
			return r.writeSequence(s, false)
		}
		current, e = r.files(s.CurrentTree)
		if e != nil {
			return e
		}
		discard = s.Paths
		switch action {
		case "--abort":
			start, e := r.files(s.StartTree)
			if e != nil {
				return e
			}
			return r.discardStep(current, start, discard, nil, false, func() error {
				if tip != s.Original {
					if e := r.update(ref, tip, s.Original, cmd+" (abort)"); e != nil {
						return e
					}
				}
				return r.writeSequence(s, false)
			})
		case "--skip":
			from = current
			s.Todo = s.Todo[1:]
		default:
			idx, e := r.readIndex()
			if e != nil {
				return e
			}
			resolved, e := idx.state()
			if e != nil {
				return e
			}
			if e = r.recordRR(idx, false); e != nil {
				return e
			}
			if maps.Equal(current, resolved) && !s.AllowEmpty {
				return errors.New("empty resolution, use --skip")
			}
			if e = r.seqCommit(s, resolved); e != nil {
				return e
			}
			from, current = resolved, resolved
		}
	}
	var conflicts map[string][]record
	var stop error
	for len(s.Todo) > 0 {
		next, problems, err := r.seqApply(s, current, s.Todo[0])
		if err != nil {
			if cmd != "am" {
				return err
			}
			stop = err
			next = current
		}
		if len(problems) > 0 {
			stop = fmt.Errorf("conflicts in %s", strings.Join(keys(problems), ", "))
		}
		if stop == nil && maps.Equal(next, current) && !s.AllowEmpty && !s.NoCommit {
			stop = errors.New("patch is empty")
		}
		if stop != nil {
			s.Paths = affectedPaths(current, next, problems)
			s.CurrentTree, e = r.writeTree(current)
			if e != nil {
				return e
			}
			current, conflicts = next, problems
			break
		}
		if e = r.seqCommit(s, next); e != nil {
			return e
		}
		current = next
	}
	finish := func() error {
		if tip != s.Head {
			if e := r.update(ref, tip, s.Head, cmd+": replay"); e != nil {
				return e
			}
		}
		if stop != nil || action != "" {
			return r.writeSequence(s, stop != nil)
		}
		return nil
	}
	if action == "--skip" {
		e = r.discardStep(from, current, discard, conflicts, true, finish)
	} else {
		e = r.transition(from, current, conflicts, false, finish)
	}
	if e != nil {
		return e
	}
	if stop != nil {
		return mergeConflict{fmt.Errorf("%s stopped: %w. Resolve and run %s --continue, --skip or --abort", cmd, stop, cmd)}
	}
	fmt.Fprintf(w, "%s %s -> %s\n", cmd, tip[:7], s.Head[:7])
	return nil
}
