package vcs

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strconv"
	"strings"
	"time"
)

const fullDepth = 2147483647

// Boundary commits keep their real parents in the immutable object. Only
// history walks see them as roots. This also works if a parent happens to
// be present via a different branch in the same object database.
type boundary map[string]bool

func parseBoundary(raw []byte) (boundary, error) {
	b := boundary{}
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		id := strings.TrimSuffix(line, "\r")
		if len(raw) == 0 {
			break
		}
		if !validOID(id) || id == zeroID {
			return nil, errors.New("invalid shallow boundary")
		}
		b[id] = true
	}
	return b, nil
}

func (r *repo) loadShallow() error {
	r.shallow = nil
	raw, err := os.ReadFile(r.file("shallow"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	r.shallow, err = parseBoundary(raw)
	return err
}

func (r *repo) checkBoundary(b boundary) error {
	for id := range b {
		if _, err := r.getCommit(id); err != nil {
			return fmt.Errorf("invalid shallow commit %s: %w", id, err)
		}
	}
	return nil
}

func (r *repo) saveShallow(b boundary) error {
	if maps.Equal(r.shallow, b) {
		return nil
	}
	if err := r.checkBoundary(b); err != nil {
		return err
	}
	var raw []byte
	if len(b) > 0 {
		raw = []byte(strings.Join(keys(b), "\n") + "\n")
	}
	return r.setMeta("shallow", raw)
}

type depthRequest struct {
	fresh    bool
	filter   string
	depth    int
	relative bool
	since    int64
	exclude  []string
}

func (d depthRequest) requested() bool { return d.depth > 0 || d.since > 0 || len(d.exclude) > 0 }

func validExclude(ref string) bool {
	name, err := qualify(ref, nil)
	return err == nil && len(ref) < maxPacket-32 && pushDestination(name)
}

func parseDepth(raw string) (int, error) {
	n, err := strconv.ParseUint(raw, 10, 31)
	if err != nil || n == 0 {
		return 0, errors.New("depth must be a positive integer up to 2147483647")
	}
	return int(n), nil
}
func (r *repo) depthOptions(opt options) (depthRequest, error) {
	var d depthRequest
	for _, k := range []string{"--depth", "--deepen", "--unshallow"} {
		if !opt.has(k) {
			continue
		}
		if d.depth != 0 {
			return d, errors.New("incompatible depth options")
		}
		if k == "--unshallow" {
			if len(r.shallow) == 0 {
				return d, errors.New("repository is already complete")
			}
			d.depth = fullDepth
		} else {
			n, err := parseDepth(opt[k])
			if err != nil {
				return d, err
			}
			d.depth = n
			d.relative = k == "--deepen"
		}
	}
	if opt.has("--shallow-since") {
		since, err := logTime(opt["--shallow-since"], time.Now())
		if err != nil || since <= 0 {
			return d, errors.New("invalid shallow cutoff date")
		}
		d.since = since
	}
	if opt.has("--shallow-exclude") {
		d.exclude = strings.Split(opt["--shallow-exclude"], "\n")
		for _, name := range d.exclude {
			if !validExclude(name) {
				return d, errors.New("invalid excluded ref")
			}
		}
	}
	if d.depth != 0 && (d.since != 0 || len(d.exclude) != 0) {
		return d, errors.New("cannot combine depth with cutoff or exclusions")
	}
	return d, nil
}

// Resolve exclusions only against public refs. A shallow boundary cuts
// all parent edges of a commit, including at a merge with an excluded side.
func (r *repo) filteredBoundary(queue []string, next boundary, d depthRequest) (boundary, error) {
	excluded := map[string]bool{}
	if len(d.exclude) > 0 {
		refs, _, err := r.publicRefs(false)
		if err != nil {
			return nil, err
		}
		var stack []string
		for _, name := range d.exclude {
			ref, err := qualify(name, refs)
			if err != nil || refs[ref] == "" {
				return nil, fmt.Errorf("unknown excluded ref: %s", name)
			}
			id, err := r.peel(refs[ref], "commit")
			if err != nil {
				return nil, err
			}
			stack = append(stack, id)
		}
		for i := 0; i < len(stack); i++ {
			id := stack[i]
			if excluded[id] {
				continue
			}
			excluded[id] = true
			c, err := r.getCommit(id)
			if err != nil {
				return nil, err
			}
			stack = append(stack, c.parents...)
		}
	}
	checked := map[string]bool{}
	blocked := func(id string) (bool, error) {
		if excluded[id] || checked[id] || d.since == 0 {
			return excluded[id], nil
		}
		o, err := r.read(id)
		if err != nil {
			return false, err
		}
		header, _, _ := strings.Cut(string(o.data), "\n\n")
		for _, row := range strings.Split(header, "\n") {
			if !strings.HasPrefix(row, "committer ") {
				continue
			}
			fields := strings.Fields(row)
			if len(fields) < 4 {
				break
			}
			n, err := strconv.ParseInt(fields[len(fields)-2], 10, 64)
			if err != nil {
				break
			}
			checked[id] = true
			excluded[id] = n < d.since
			return excluded[id], nil
		}
		return false, errors.New("invalid committer timestamp")
	}
	seen := map[string]bool{}
	for i := 0; i < len(queue); i++ {
		id := queue[i]
		if seen[id] {
			continue
		}
		seen[id] = true
		if skip, err := blocked(id); err != nil {
			return nil, err
		} else if skip {
			return nil, errors.New("shallow selection excludes a requested tip")
		}
		c, err := r.getCommit(id)
		if err != nil {
			return nil, err
		}
		cut := r.shallow[id]
		for _, p := range c.parents {
			skip, err := blocked(p)
			if err != nil {
				return nil, err
			}
			if skip {
				cut = true
				break
			}
		}
		if cut {
			next[id] = true
			continue
		}
		delete(next, id)
		queue = append(queue, c.parents...)
	}
	return next, nil
}

// Compute distances only along commit edges, never tree edges or tag
// chains. Relative deepening starts at each *reachable* old boundary.
// Old boundaries on unrelated branches survive a selective fetch.
func (r *repo) boundaries(tips []string, old boundary, d depthRequest) (boundary, error) {
	next := boundary{}
	maps.Copy(next, old)
	if !d.requested() && len(r.shallow) == 0 {
		return next, nil
	}
	var queue []string
	for _, id := range tips {
		peeled, err := r.peeledTag(id)
		if err != nil {
			return nil, err
		}
		if peeled != "" {
			id = peeled
		}
		obj, err := r.read(id)
		if err != nil {
			return nil, err
		}
		if obj.kind == "commit" {
			queue = append(queue, id)
		}
	}
	if d.since != 0 || len(d.exclude) != 0 {
		return r.filteredBoundary(queue, next, d)
	}
	if d.relative {
		seen := map[string]bool{}
		var starts []string
		for i := 0; i < len(queue); i++ {
			id := queue[i]
			if seen[id] {
				continue
			}
			seen[id] = true
			c, err := r.getCommit(id)
			if err != nil {
				return nil, err
			}
			switch {
			case r.shallow[id]:
				next[id] = true
			case old[id]:
				delete(next, id)
				starts = append(starts, c.parents...)
			default:
				queue = append(queue, c.parents...)
			}
		}
		queue = starts
	}
	seen := map[string]bool{}
	for level := 1; len(queue) > 0; level++ {
		var following []string
		for _, id := range queue {
			if seen[id] {
				continue
			}
			seen[id] = true
			c, err := r.getCommit(id)
			if err != nil {
				return nil, err
			}
			if r.shallow[id] || d.depth == 0 && old[id] || level == d.depth && len(c.parents) > 0 {
				next[id] = true
				continue
			}
			delete(next, id)
			following = append(following, c.parents...)
		}
		queue = following
	}
	return next, nil
}

func (r *repo) shallowTransfer(dst *repo, tips []string, d depthRequest) (boundary, error) {
	b, err := r.boundaries(tips, dst.shallow, d)
	if err != nil {
		return nil, err
	}
	src := *r
	src.shallow = b
	// A tip already on disk is not a cut point when adding missing parents.
	var skip *repo
	if len(dst.shallow) == 0 && !d.requested() && !d.fresh {
		skip = dst
	}
	view, err := src.filtered(d.filter)
	if err != nil {
		return nil, err
	}
	ids, err := view.walkObjects(tips, nil, skip, false)
	if err != nil {
		return nil, err
	}
	if skip == nil {
		missing := ids[:0]
		for _, id := range ids {
			found, err := dst.hasObject(id)
			if err != nil {
				return nil, err
			}
			if !found {
				missing = append(missing, id)
			}
		}
		ids = missing
	}
	if d.filter != "" {
		_, err = dst.storePack(&src, ids, standardPack())
		return b, err
	}
	return b, copyObjects(&src, dst, ids)
}

func (b boundary) changes(old boundary) []string {
	var lines []string
	for _, id := range keys(b) {
		if !old[id] {
			lines = append(lines, "shallow "+id)
		}
	}
	for _, id := range keys(old) {
		if !b[id] {
			lines = append(lines, "unshallow "+id)
		}
	}
	return lines
}

// Protocol v0/1 terminate shallow negotiation with a flush. In v2 the
// section is followed by a delimiter and the packfile section.
func (b boundary) readChanges(src io.Reader, old boundary, end int) error {
	lim := io.LimitReader(src, maxControlBytes)
	seen := boundary{}
	for {
		kind, row, err := frame(lim)
		if err != nil {
			return err
		}
		if kind == end {
			return nil
		}
		action, id, ok := strings.Cut(strings.TrimSuffix(string(row), "\n"), " ")
		if !ok || kind != dataPacket || !validOID(id) || id == zeroID || seen[id] {
			return errProtocol
		}
		seen[id] = true
		switch action {
		case "shallow":
			b[id] = true
		case "unshallow":
			if !old[id] {
				return errProtocol
			}
			delete(b, id)
		default:
			return errProtocol
		}
	}
}

type depthNegotiation struct {
	depthRequest
	old  boundary
	next boundary
}

func (d *depthNegotiation) option(line string) (bool, error) {
	cmd, v, _ := strings.Cut(line, " ")
	switch cmd {
	case "filter":
		if _, err := blobLimit(v); err != nil || d.filter != "" {
			return true, errProtocol
		}
		d.filter = v
	case "shallow":
		if !validOID(v) || v == zeroID {
			return true, errProtocol
		}
		if d.old == nil {
			d.old = boundary{}
		}
		d.old[v] = true
	case "deepen":
		n, err := parseDepth(v)
		if err != nil || d.depth != 0 {
			return true, errProtocol
		}
		d.depth = n
	case "deepen-since":
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 || d.since != 0 {
			return true, errProtocol
		}
		d.since = n
	case "deepen-not":
		if !validExclude(v) {
			return true, errProtocol
		}
		d.exclude = append(d.exclude, v)
	case "deepen-relative":
		if line != cmd {
			return true, errProtocol
		}
		d.relative = true
	default:
		return false, nil
	}
	return true, nil
}

func (d *depthNegotiation) negotiate(r *repo, tips []string, dst io.Writer, v2 bool) error {
	if d.relative && d.depth == 0 || d.depth > 0 && (d.since != 0 || len(d.exclude) > 0) {
		return errProtocol
	}
	b, err := r.boundaries(tips, d.old, d.depthRequest)
	if err != nil {
		return err
	}
	d.next = b
	if !v2 && !d.requested() {
		return nil
	}
	lines := b.changes(d.old)
	if v2 && len(lines) == 0 && !d.requested() {
		return nil
	}
	var out strings.Builder
	if v2 {
		out.WriteString(packet("shallow-info\n"))
	}
	for _, s := range lines {
		out.WriteString(packet(s + "\n"))
	}
	if v2 {
		out.WriteString("0001")
	} else {
		out.WriteString("0000")
	}
	_, err = io.WriteString(dst, out.String())
	return err
}

func (d *depthNegotiation) objects(r *repo, wants []string, have map[string]bool) ([]string, error) {
	r, filterErr := r.filtered(d.filter)
	if filterErr != nil {
		return nil, filterErr
	}
	if !d.requested() && len(d.old) == 0 && len(r.shallow) == 0 {
		return r.sendObjects(wants, have)
	}
	view := *r
	view.shallow = maps.Clone(r.shallow)
	if view.shallow == nil {
		view.shallow = boundary{}
	}
	maps.Copy(view.shallow, d.next)
	ids, err := view.walkObjects(wants, nil, nil, false)
	if err != nil || len(have) == 0 {
		return ids, err
	}
	// Walk the peer's *old* graph separately. Excluding a common tip
	// during traversal would also suppress the newly requested ancestors.
	view.shallow = boundary{}
	maps.Copy(view.shallow, r.shallow)
	maps.Copy(view.shallow, d.old)
	common, err := view.walkObjects(keys(have), nil, nil, false)
	if err != nil {
		return nil, err
	}
	sent := map[string]bool{}
	for _, id := range common {
		sent[id] = true
	}
	result := ids[:0]
	for _, id := range ids {
		if !sent[id] {
			result = append(result, id)
		}
	}
	return result, nil
}
