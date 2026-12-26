package vcs

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

func isLogMutation(sub string) bool {
	switch sub {
	case "write", "expire", "delete", "drop":
		return true
	}
	return false
}

func (r *repo) reflog(o options, args []string, w io.Writer) error {
	sub := "show"
	if len(args) > 0 {
		switch args[0] {
		case "show", "list", "exists", "write", "delete", "expire", "drop":
			sub, args = args[0], args[1:]
		}
	}
	flags := map[string]string{
		"show":   "--all -n --max-count --date --format --pretty --oneline --no-abbrev",
		"delete": "-n --dry-run --verbose --rewrite --updateref",
		"expire": "--all --single-worktree -n --dry-run --verbose --rewrite --updateref --stale-fix --expire --expire-unreachable",
		"drop":   "--all --single-worktree",
	}
	for opt := range o {
		if !strings.Contains(" "+flags[sub]+" ", " "+opt+" ") {
			return fmt.Errorf("unexpected option %s for reflog %s", opt, sub)
		}
	}
	invalid := fmt.Errorf("invalid arguments for reflog %s", sub)
	if o.has("--all") && len(args) > 0 {
		return invalid
	}
	switch sub {
	case "list":
		if len(args) != 0 {
			return invalid
		}
		names, err := r.logNames()
		if err != nil {
			return err
		}
		for _, name := range names {
			fmt.Fprintln(w, name)
		}
		return nil
	case "exists":
		if len(args) != 1 {
			return invalid
		}
		_, err := r.logName(args[0])
		return err
	case "write":
		if len(args) != 4 || validRef(args[0]) != nil || strings.TrimSpace(args[3]) == "" {
			return invalid
		}
		for _, id := range args[1:3] {
			if _, err := r.read(id); err != nil {
				return err
			}
		}
		return r.appendLog(args[0], args[1], args[2], args[3], true)
	case "show":
		if len(args) > 1 {
			return invalid
		}
		if len(args) == 0 && !o.has("--all") {
			args = []string{"HEAD"}
		}
	}
	if len(args) == 0 && !o.has("--all") {
		return invalid
	}
	// Resolve all selectors against the original log, before deleting any.
	targets := map[string]map[int]bool{}
	if o.has("--all") {
		names, err := r.logNames()
		if err != nil {
			return err
		}
		for _, ref := range names {
			targets[ref] = nil
		}
	}
	for _, arg := range args {
		name := arg
		index := -1
		if sub == "delete" {
			base, sel, err := splitSelector(arg)
			if err != nil {
				return err
			}
			index, err = strconv.Atoi(sel)
			if err != nil || index < 0 {
				return invalid
			}
			name = base
		}
		ref, err := r.logName(name)
		if err != nil {
			return err
		}
		if targets[ref] == nil {
			targets[ref] = map[int]bool{}
		}
		if index >= 0 {
			targets[ref][index] = true
		}
	}
	if sub == "show" {
		return r.showLogs(keys(targets), o, w)
	}
	for _, ref := range keys(targets) {
		if sub == "drop" {
			if err := r.setMeta("logs/"+ref, nil); err != nil {
				return err
			}
		} else if err := r.pruneLog(ref, targets[ref], sub == "expire", o, w); err != nil {
			return err
		}
	}
	return nil
}

func shortRef(s string) string {
	for _, prefix := range []string{"refs/heads/", "refs/remotes/", "refs/tags/"} {
		if strings.HasPrefix(s, prefix) {
			return strings.TrimPrefix(s, prefix)
		}
	}
	return s
}

func (r *repo) showLogs(refs []string, o options, w io.Writer) error {
	n, err := strconv.Atoi(o.get("-n", o.get("--max-count", "-1")))
	if err != nil || n < -1 {
		return errors.New("invalid reflog count")
	}
	format := o.get("--format", o["--pretty"])
	format = strings.TrimPrefix(format, "format:")
	format = strings.TrimPrefix(format, "tformat:")
	if format == "" || format == "oneline" {
		format = "%h %gd: %gs"
	}
	type row struct {
		logEntry
		ref   string
		index int
	}
	var rows []row
	for _, ref := range refs {
		entries, err := r.readLog(ref)
		if err != nil {
			return err
		}
		for i := len(entries) - 1; i >= 0; i-- {
			rows = append(rows, row{entries[i], ref, len(entries) - 1 - i})
		}
	}
	if len(refs) > 1 {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].stamp > rows[j].stamp })
	}
	for _, e := range rows {
		if n == 0 {
			break
		}
		n--
		selector := strconv.Itoa(e.index)
		t := time.Unix(e.stamp, 0)
		parts := strings.Fields(e.identity)
		if zone, err := time.Parse("-0700", parts[len(parts)-1]); err == nil {
			t = t.In(zone.Location())
		}
		switch o["--date"] {
		case "":
		case "unix":
			selector = strconv.FormatInt(e.stamp, 10)
		case "short":
			selector = t.Format("2006-01-02")
		case "iso", "iso8601":
			selector = t.Format("2006-01-02 15:04:05 -0700")
		case "iso-strict", "iso8601-strict":
			selector = t.Format(time.RFC3339)
		default:
			return errors.New("unsupported reflog date format")
		}
		suffix := "@{" + selector + "}"
		abbr := e.new[:7]
		if o.has("--no-abbrev") {
			abbr = e.new
		}
		person, mail, _ := strings.Cut(e.identity, " <")
		email, _, _ := strings.Cut(mail, ">")
		f := strings.NewReplacer("%%", "%", "%H", e.new, "%h", abbr, "%gD", e.ref+suffix, "%gd", shortRef(e.ref)+suffix, "%gs", e.message, "%gn", person, "%ge", email, "%n", "\n")
		fmt.Fprintln(w, f.Replace(format))
	}
	return nil
}

func (r *repo) pruneLog(ref string, remove map[int]bool, expire bool, o options, w io.Writer) error {
	entries, err := r.readLog(ref)
	if err != nil {
		return err
	}
	for n := range remove {
		if n >= len(entries) {
			return fmt.Errorf("reflog index %d out of range for %s", n, ref)
		}
	}
	var reachable map[string]bool
	var cutoff, unreachable int64
	if expire {
		now := time.Now()
		option := func(flag, config, fallback string) (int64, error) {
			v := r.setting("gc", config)
			if v == "" {
				v = fallback
			}
			return logTime(o.get(flag, v), now)
		}
		cutoff, err = option("--expire", "reflogexpire", "90.days.ago")
		if err != nil {
			return err
		}
		unreachable, err = option("--expire-unreachable", "reflogexpireunreachable", "30.days.ago")
		if err != nil {
			return err
		}
		if unreachable >= 0 {
			reachable = map[string]bool{r.zero(): true}
			var tips []string
			if ref == "HEAD" {
				all, err := r.refs()
				if err != nil {
					return err
				}
				for _, id := range all {
					tips = append(tips, id)
				}
			}
			id, err := r.ref(ref)
			if err != nil {
				return err
			}
			if id != "" {
				tips = append(tips, id)
			}
			ids, err := r.reachable(tips, nil)
			if err != nil {
				return err
			}
			for _, id := range ids {
				reachable[id] = true
			}
		}
	}
	dry := o.has("--dry-run") || o.has("-n")
	var kept []logEntry
	for i, e := range entries {
		drop := remove[len(entries)-1-i]
		if expire {
			drop = e.stamp < cutoff || o["--expire"] == "all" || ((e.stamp < unreachable || o["--expire-unreachable"] == "all") && (!reachable[e.old] || !reachable[e.new]))
			if !drop && o.has("--stale-fix") {
				for _, id := range []string{e.old, e.new} {
					if id == r.zero() {
						continue
					}
					if _, err = r.reachable([]string{id}, nil); err != nil {
						drop = true
						break
					}
				}
			}
		}
		if o.has("--verbose") {
			verb := "keep"
			if drop {
				verb = "prune"
				if dry {
					verb = "would prune"
				}
			}
			fmt.Fprintln(w, verb, e.message)
		}
		if drop {
			continue
		}
		if o.has("--rewrite") {
			e.old = r.zero()
			if len(kept) > 0 {
				e.old = kept[len(kept)-1].new
			}
		}
		kept = append(kept, e)
	}
	if dry {
		return nil
	}
	var buf strings.Builder
	for _, e := range kept {
		buf.WriteString(e.line())
	}
	if err := r.setMeta("logs/"+ref, []byte(buf.String())); err != nil {
		return err
	}
	if o.has("--updateref") && len(kept) > 0 {
		c, err := r.watch(ref, false)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(string(c.Before.data), "ref: ") {
			id := kept[len(kept)-1].new
			if _, err = r.read(id); err != nil {
				return err
			}
			return r.setMeta(ref, []byte(id+"\n"))
		}
	}
	return nil
}
