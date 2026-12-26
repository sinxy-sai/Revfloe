package vcs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

const bisectFile = "REVFLOE_BISECT"

type bisectState struct {
	Orig, Start, Bad, Current string
	Good, Skip                map[string]bool
	Log                       []string
	NoCheckout                bool
}

// Each probe runs outside the transaction. Test only the exact candidate
// selected by the previous step, and leave a failed probe resumable.
func (r *repo) runBisect(args []string, w io.Writer) error {
	for {
		raw, err := os.ReadFile(r.file(bisectFile))
		if err != nil {
			return err
		}
		var s bisectState
		if json.Unmarshal(raw, &s) != nil || s.NoCheckout || !validOID(s.Current) {
			return errors.New("no checked-out bisect candidate")
		}
		_, head, err := r.head()
		if err != nil || head != s.Current {
			return errors.New("bisect candidate changed")
		}
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = r.root
		cmd.Stdout = w
		cmd.Stderr = os.Stderr
		action := "good"
		if err = cmd.Run(); err != nil {
			var e *exec.ExitError
			if !errors.As(err, &e) || e.ExitCode() < 1 || e.ExitCode() > 127 {
				return err
			}
			action = "bad"
			if e.ExitCode() == 125 {
				action = "skip"
			}
		}
		err = r.mutate("bisect", func() error {
			if err := r.expect(bisectFile, raw); err != nil {
				return err
			}
			_, head, err := r.head()
			if err != nil || head != s.Current {
				return errors.New("HEAD moved during bisect run")
			}
			return r.bisectCommand([]string{action, s.Current}, nil, w)
		})
		if err != nil {
			return err
		}
		raw, err = os.ReadFile(r.file(bisectFile))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &s); err != nil {
			return err
		}
		if s.Current == "" {
			return nil
		}
		if s.Current == head {
			return errors.New("bisect made no progress")
		}
	}
}

func (r *repo) bisectCommand(a []string, opt options, w io.Writer) error {
	if len(a) == 0 {
		return errors.New("bisect requires a subcommand")
	}
	ref, head, err := r.head()
	if err != nil {
		return err
	}
	sub, args := a[0], a[1:]
	var s bisectState
	if sub == "start" {
		if exists(r.file(bisectFile)) || exists(r.file("MERGE_HEAD")) || head == "" {
			return errors.New("cannot start bisect now")
		}
		s = bisectState{Orig: ref, Start: head, Good: map[string]bool{}, Skip: map[string]bool{}, NoCheckout: opt.has("--no-checkout")}
		for i, rev := range args {
			id, err := r.commitID(rev)
			if err != nil {
				return err
			}
			if i == 0 {
				s.Bad = id
			} else {
				s.Good[id] = true
			}
		}
	} else {
		b, err := os.ReadFile(r.file(bisectFile))
		if err != nil {
			return errors.New("no bisect in progress")
		}
		if err = json.Unmarshal(b, &s); err != nil || s.Good == nil || s.Skip == nil || !validOID(s.Start) {
			return errors.New("bad bisect state")
		}
		if err = r.expect(bisectFile, b); err != nil {
			return err
		}
		switch sub {
		case "reset":
			if len(args) > 1 {
				return errors.New("expected one revision")
			}
			if !s.NoCheckout {
				target := strings.TrimPrefix(s.Orig, headsPrefix)
				detached := s.Orig == "HEAD"
				if detached {
					target = s.Start
				}
				if len(args) == 1 {
					target = args[0]
					detached = true
				}
				if err = r.switchBranch(target, "", false, detached); err != nil {
					return err
				}
			}
			return r.setMeta(bisectFile, nil)
		case "log":
			for _, line := range s.Log {
				fmt.Fprintln(w, line)
			}
			return nil
		case "visualize", "view":
		case "good", "bad", "skip":
			if len(args) == 0 {
				args = []string{head}
				if s.NoCheckout && s.Current != "" {
					args[0] = s.Current
				}
			}
			if sub == "bad" && len(args) != 1 {
				return errors.New("one bad revision expected")
			}
			for i, rev := range args {
				id, err := r.commitID(rev)
				if err != nil {
					return err
				}
				args[i] = id
				switch sub {
				case "bad":
					s.Bad = id
				case "good":
					s.Good[id] = true
				case "skip":
					s.Skip[id] = true
				}
			}
		default:
			return errors.New("unknown bisect action")
		}
	}
	s.Log = append(s.Log, "git bisect "+sub+" "+strings.Join(args, " "))
	if s.Bad != "" && len(s.Good) > 0 {
		candidates, err := r.ancestors(s.Bad)
		if err != nil {
			return err
		}
		for good := range s.Good {
			ok, err := r.ancestors(good)
			if err != nil {
				return err
			}
			for id := range ok {
				delete(candidates, id)
			}
		}
		if len(candidates) == 0 {
			return errors.New("good and bad revisions are inconsistent")
		}
		// Count each candidate's reachable side exactly, including merge parents.
		counts := map[string]int{}
		var weight func(string) (int, error)
		weight = func(id string) (int, error) {
			if _, ok := candidates[id]; !ok {
				return 0, nil
			}
			if n := counts[id]; n != 0 {
				return n, nil
			}
			c, err := r.getCommit(id)
			if err != nil {
				return 0, err
			}
			n := 1
			if len(c.parents) == 1 {
				a, err := weight(c.parents[0])
				if err != nil {
					return 0, err
				}
				n += a
			} else if len(c.parents) > 1 {
				anc, err := r.ancestors(id)
				if err != nil {
					return 0, err
				}
				n = 0
				for p := range anc {
					if _, ok := candidates[p]; ok {
						n++
					}
				}
			}
			counts[id] = n
			return n, nil
		}
		best := ""
		score := -1
		for _, id := range keys(candidates) {
			if sub == "visualize" || sub == "view" {
				fmt.Fprintln(w, id)
				continue
			}
			if s.Skip[id] || id == s.Bad {
				continue
			}
			n, err := weight(id)
			if err != nil {
				return err
			}
			if v := min(n, len(candidates)-n); v > score {
				best, score = id, v
			}
		}
		if sub == "visualize" || sub == "view" {
			return nil
		}
		s.Current = ""
		if len(candidates) == 1 {
			c, err := r.getCommit(s.Bad)
			if err != nil {
				return err
			}
			fmt.Fprintf(w, "%s is the first bad commit\n%s\n", s.Bad, c.message)
		} else if best == "" {
			fmt.Fprintln(w, "Only skipped commits remain. Possible first bad commits:")
			for _, id := range keys(candidates) {
				fmt.Fprintln(w, id)
			}
		} else {
			s.Current = best
			if !s.NoCheckout {
				if err = r.switchBranch(best, "", false, true); err != nil {
					return err
				}
			}
			fmt.Fprintf(w, "Bisecting: %d candidates\n[%s]\n", len(candidates), best)
		}
	} else {
		fmt.Fprintln(w, "Waiting for both good and bad revisions")
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return r.setMeta(bisectFile, b)
}
